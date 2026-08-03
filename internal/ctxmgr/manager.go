package ctxmgr

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"basic_agent/internal/logger"

	"github.com/cloudwego/eino/schema"
)

type ContextManager interface {
	Process(ctx context.Context, messages []*schema.Message) (*ContextResult, error)
}

type ProcessOptions struct {
	// AdditionalTokens accounts for per-call data outside messages, especially
	// bound tool definitions.
	AdditionalTokens int
	// PinnedPrefixMessages protects request-scoped fixed context such as the
	// current memory projection.
	PinnedPrefixMessages int
}

type ContextResult struct {
	Messages      []*schema.Message `json:"-"`
	Stats         ContextStats      `json:"stats"`
	SummaryUpdate *SummaryUpdate    `json:"-"`
}

type SummaryUpdate struct {
	Message         *schema.Message
	CoveredMessages int
}

type SummaryTriggerDimension string

const (
	SummaryTriggerNone    SummaryTriggerDimension = ""
	SummaryTriggerToken   SummaryTriggerDimension = "token"
	SummaryTriggerMessage SummaryTriggerDimension = "message"
)

type ContextStats struct {
	OriginalMessages   int                     `json:"original_messages"`
	FinalMessages      int                     `json:"final_messages"`
	OriginalTokens     int                     `json:"original_tokens"`
	FinalTokens        int                     `json:"final_tokens"`
	InputBudget        int                     `json:"input_budget"`
	MessageBudget      int                     `json:"message_budget"`
	AdditionalTokens   int                     `json:"additional_tokens"`
	DroppedMessages    int                     `json:"dropped_messages"`
	CompactedResults   int                     `json:"compacted_tool_results"`
	CompactedTokens    int                     `json:"compacted_tokens_saved"`
	SummaryTriggered   bool                    `json:"summary_triggered"`
	SummaryTrigger     SummaryTriggerDimension `json:"summary_trigger"`
	SummarySucceeded   bool                    `json:"summary_succeeded"`
	SummaryFallback    bool                    `json:"summary_fallback"`
	SummaryCalls       int                     `json:"summary_calls"`
	SummarizedMessages int                     `json:"summarized_messages"`
	SummarizedTokens   int                     `json:"summarized_tokens"`
	MessageTrim        TrimStats               `json:"message_trim"`
	TokenTrim          TrimStats               `json:"token_trim"`
	Duration           time.Duration           `json:"duration"`
}

type ContextObserver interface {
	ObserveContext(ctx context.Context, stats ContextStats)
}

type Manager struct {
	config     ContextConfig
	counter    TokenCounter
	summarizer Summarizer
	compactor  ToolResultCompactor
	observer   ContextObserver
}

func NewContextManager(config ContextConfig, counter TokenCounter, summarizer Summarizer) (*Manager, error) {
	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConfigInvalid, err)
	}
	if counter == nil {
		return nil, fmt.Errorf("%w: token counter is required", ErrConfigInvalid)
	}
	if config.Summary.Enabled && summarizer == nil {
		return nil, fmt.Errorf("%w: summarizer is required when summaries are enabled", ErrConfigInvalid)
	}
	return &Manager{
		config:     config,
		counter:    counter,
		summarizer: summarizer,
		compactor:  NewToolResultCompactor(counter),
	}, nil
}

func (m *Manager) Config() ContextConfig { return m.config }

func (m *Manager) SetObserver(observer ContextObserver) { m.observer = observer }

func (m *Manager) Process(ctx context.Context, messages []*schema.Message) (*ContextResult, error) {
	return m.ProcessWithOptions(ctx, messages, ProcessOptions{})
}

func (m *Manager) ProcessWithOptions(ctx context.Context, messages []*schema.Message, options ProcessOptions) (_ *ContextResult, returnedErr error) {
	started := time.Now()
	if m == nil || m.counter == nil {
		return nil, fmt.Errorf("context manager is not initialized")
	}
	if options.AdditionalTokens < 0 {
		return nil, ErrInvalidTokenBudget
	}
	if options.PinnedPrefixMessages < 0 || options.PinnedPrefixMessages > len(messages) {
		return nil, fmt.Errorf("pinned prefix messages must be in [0, %d], got %d", len(messages), options.PinnedPrefixMessages)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	stats := ContextStats{
		OriginalMessages: len(messages),
		InputBudget:      m.config.InputBudget(),
		MessageBudget:    m.config.MessageBudget(options.AdditionalTokens),
		AdditionalTokens: options.AdditionalTokens,
	}
	defer func() {
		stats.Duration = time.Since(started)
		if m.observer != nil {
			m.observer.ObserveContext(ctx, stats)
		}
	}()

	rawTokens, err := countNonNilMessages(m.counter, messages)
	if err != nil {
		return nil, err
	}
	stats.OriginalTokens = rawTokens + options.AdditionalTokens

	items, dropped := prepareContextMessages(messages, options.PinnedPrefixMessages)
	stats.DroppedMessages = dropped
	if err := countContextMessageTokens(items, m.counter); err != nil {
		return nil, err
	}

	if !m.config.Enabled {
		finalMessages := flattenContextMessages(items)
		stats.FinalMessages = len(finalMessages)
		stats.FinalTokens = sumContextMessageTokens(items) + options.AdditionalTokens
		return &ContextResult{Messages: finalMessages, Stats: stats}, nil
	}
	if stats.MessageBudget <= 0 {
		return nil, fmt.Errorf("%w: additional=%d input_budget=%d", ErrFixedContextOverBudget, options.AdditionalTokens, stats.InputBudget)
	}

	m.compactToolResults(ctx, items, &stats)
	currentTokens := sumContextMessageTokens(items) + options.AdditionalTokens
	summaryTrigger := SummaryTriggerNone
	if m.config.Summary.Enabled {
		summaryTrigger = m.summaryTrigger(items, currentTokens, stats.InputBudget)
	}

	var summaryUpdate *SummaryUpdate
	if summaryTrigger != SummaryTriggerNone {
		stats.SummaryTriggered = true
		stats.SummaryTrigger = summaryTrigger
		compressed, summaryStats, summaryErr := m.summarizeMessages(ctx, items, options.AdditionalTokens, summaryTrigger)
		stats.SummaryCalls = summaryStats.Calls
		stats.SummarizedMessages = summaryStats.Messages
		stats.SummarizedTokens = summaryStats.Tokens
		if summaryErr != nil {
			stats.SummaryFallback = true
			logger.Warnf("context summary failed; deterministic trimming will be used: %v", summaryErr)
		} else if summaryStats.Calls > 0 {
			items = compressed
			stats.SummarySucceeded = true
			summaryUpdate = &SummaryUpdate{Message: cloneMessage(summaryStats.Summary), CoveredMessages: summaryStats.Messages}
		}
	}

	if summaryTrigger == SummaryTriggerToken {
		targetTokens := ratioBudget(stats.InputBudget, m.config.Summary.TargetRatio) - options.AdditionalTokens
		targetTokens = max(targetTokens, minimumRequiredTokenBudget(items))
		var targetTrim TrimStats
		items, targetTrim, err = trimMessagesByTokenLimit(items, targetTokens)
		if err != nil {
			return nil, err
		}
		stats.TokenTrim = addTrimStats(stats.TokenTrim, targetTrim)
	}

	if m.messageLimitEnabled() {
		var limitTrim TrimStats
		items, limitTrim = trimMessagesByMessageLimit(items, m.config.MaxMessages)
		stats.MessageTrim = addTrimStats(stats.MessageTrim, limitTrim)
	}
	var limitTrim TrimStats
	items, limitTrim, err = trimMessagesByTokenLimit(items, stats.MessageBudget)
	if err != nil {
		return nil, err
	}
	stats.TokenTrim = addTrimStats(stats.TokenTrim, limitTrim)

	finalMessages := flattenContextMessages(items)
	finalMessageTokens, err := m.counter.CountMessages(finalMessages)
	if err != nil {
		return nil, fmt.Errorf("final token recount: %w", err)
	}
	stats.FinalMessages = len(finalMessages)
	stats.FinalTokens = finalMessageTokens + options.AdditionalTokens
	stats.Duration = time.Since(started)
	if stats.FinalTokens > stats.InputBudget {
		return nil, fmt.Errorf("%w: final=%d budget=%d", ErrFinalContextOverBudget, stats.FinalTokens, stats.InputBudget)
	}
	if summaryUpdate != nil && !containsSummary(finalMessages, summaryUpdate.Message) {
		summaryUpdate = nil
	}
	if stats.DroppedMessages > 0 || stats.CompactedResults > 0 || stats.SummaryTriggered || stats.MessageTrim.RemovedMessages > 0 || stats.TokenTrim.RemovedMessages > 0 {
		logger.Infof("context processed: messages=%d->%d tokens=%d->%d dropped=%d compacted=%d summary=%t trigger=%s fallback=%t message_trim=%d token_trim=%d",
			stats.OriginalMessages, stats.FinalMessages, stats.OriginalTokens, stats.FinalTokens,
			stats.DroppedMessages, stats.CompactedResults, stats.SummarySucceeded, stats.SummaryTrigger, stats.SummaryFallback,
			stats.MessageTrim.RemovedMessages, stats.TokenTrim.RemovedMessages)
	}
	return &ContextResult{Messages: finalMessages, Stats: stats, SummaryUpdate: summaryUpdate}, nil
}

func (m *Manager) compactToolResults(ctx context.Context, items []contextMessage, stats *ContextStats) {
	if m.config.ToolResult.MaxTokens <= 0 {
		return
	}
	for index := range items {
		message := items[index].Message
		if message.Role != schema.Tool || items[index].Tokens <= m.config.ToolResult.MaxTokens {
			continue
		}
		compacted, err := m.compactor.Compact(ctx, message, m.config.ToolResult.MaxTokens)
		if err != nil {
			logger.Warnf("tool result compaction failed for tool_call_id=%q: %v", message.ToolCallID, err)
			continue
		}
		after, err := m.counter.CountMessage(compacted)
		if err != nil {
			continue
		}
		stats.CompactedResults++
		stats.CompactedTokens += items[index].Tokens - after
		items[index].Message = compacted
		items[index].Tokens = after
	}
}

func (m *Manager) summaryTrigger(items []contextMessage, currentTokens, inputBudget int) SummaryTriggerDimension {
	if inputBudget <= 0 {
		return SummaryTriggerNone
	}
	tokenRatio := float64(currentTokens) / float64(inputBudget)
	tokenTriggered := tokenRatio >= m.config.Summary.TriggerRatio

	messageTriggered := false
	if m.messageLimitEnabled() {
		messageTriggered = countOrdinaryMessages(items) >= m.config.MaxMessages
	}

	switch {
	case messageTriggered:
		return SummaryTriggerMessage
	case tokenTriggered:
		return SummaryTriggerToken
	default:
		return SummaryTriggerNone
	}
}

func (m *Manager) messageLimitEnabled() bool {
	return m.config.MaxMessages > 0 &&
		(m.config.TrimMode == TrimModeMessage || m.config.TrimMode == TrimModeHybrid)
}

type summaryRunStats struct {
	Calls    int
	Messages int
	Tokens   int
	Summary  *schema.Message
}

func (m *Manager) summarizeMessages(ctx context.Context, items []contextMessage, additionalTokens int, trigger SummaryTriggerDimension) ([]contextMessage, summaryRunStats, error) {
	candidate := m.summaryCandidateIndexes(items, trigger)
	if len(candidate) == 0 {
		return items, summaryRunStats{}, nil
	}

	candidateSet := make(map[int]struct{}, len(candidate))
	var previous *schema.Message
	toSummarize := make([]contextMessage, 0, len(candidate))
	stats := summaryRunStats{}
	for _, index := range candidate {
		candidateSet[index] = struct{}{}
		stats.Tokens += items[index].Tokens
		if isSummaryMessage(items[index].Message) {
			previous = items[index].Message
			continue
		}
		stats.Messages++
		toSummarize = append(toSummarize, items[index])
	}
	if len(toSummarize) == 0 {
		return items, summaryRunStats{}, nil
	}

	maxSummaryTokens, err := m.summaryOutputTokenBudget(items, candidateSet, additionalTokens)
	if err != nil {
		return items, stats, err
	}

	for offset := 0; offset < len(toSummarize); {
		chunk, callMaxTokens, chunkErr := m.nextSummaryChunk(toSummarize[offset:], previous, maxSummaryTokens)
		if chunkErr != nil {
			return items, stats, chunkErr
		}
		generated, summaryErr := m.summarizer.Summarize(ctx, previous, flattenContextMessages(chunk), callMaxTokens)
		if summaryErr != nil {
			return items, stats, summaryErr
		}
		if generated == nil || generated.Content == "" {
			return items, stats, fmt.Errorf("%w: %w", ErrSummaryFailed, ErrSummaryContentEmpty)
		}

		previous = SummaryMessage(generated.Content)
		summaryTokens, countErr := m.counter.CountMessage(previous)
		if countErr != nil {
			return items, stats, countErr
		}
		if summaryTokens > callMaxTokens || summaryTokens > maxSummaryTokens {
			return items, stats, fmt.Errorf("%w: got=%d call_limit=%d target_limit=%d", ErrSummaryOverLimit, summaryTokens, callMaxTokens, maxSummaryTokens)
		}
		offset += len(chunk)
		stats.Calls++
	}
	if previous == nil {
		return items, stats, fmt.Errorf("%w: no summary was produced", ErrSummaryFailed)
	}

	stats.Summary = previous
	summaryTokens, err := m.counter.CountMessage(previous)
	if err != nil {
		return items, stats, err
	}

	result := make([]contextMessage, 0, len(items)-len(candidate)+1)
	inserted := false
	for index, item := range items {
		if _, remove := candidateSet[index]; remove {
			if !inserted {
				result = append(result, contextMessage{Message: previous, Tokens: summaryTokens})
				inserted = true
			}
			continue
		}
		result = append(result, item)
	}
	return result, stats, nil
}

func (m *Manager) nextSummaryChunk(remaining []contextMessage, previous *schema.Message, maxSummaryTokens int) ([]contextMessage, int, error) {
	if len(remaining) == 0 {
		return nil, 0, fmt.Errorf("%w: no history remains", ErrSummaryFailed)
	}

	previousTokens := 0
	if previous != nil {
		var err error
		previousTokens, err = m.counter.CountMessage(previous)
		if err != nil {
			return nil, 0, err
		}
	}
	minimumSummaryTokens, err := m.counter.CountMessage(newSummaryMessage(""))
	if err != nil {
		return nil, 0, err
	}
	available := m.config.MaxContextTokens - previousTokens - summaryPromptOverhead(m.config.MaxContextTokens)
	if available <= minimumSummaryTokens {
		return nil, 0, fmt.Errorf("%w: previous summary leaves no call budget", ErrSummaryFailed)
	}

	callMaxTokens := min(maxSummaryTokens, available-remaining[0].Tokens)
	if callMaxTokens < minimumSummaryTokens {
		return nil, 0, fmt.Errorf("%w: one message uses %d summary-input tokens", ErrSummaryFailed, remaining[0].Tokens)
	}
	inputLimit := available - callMaxTokens
	if m.config.Summary.MaxInputTokens > 0 {
		inputLimit = min(inputLimit, m.config.Summary.MaxInputTokens)
	}
	if remaining[0].Tokens > inputLimit {
		return nil, 0, fmt.Errorf("%w: one message uses %d summary-input tokens (budget %d)", ErrSummaryFailed, remaining[0].Tokens, inputLimit)
	}

	chunkTokens := 0
	end := 0
	for end < len(remaining) && chunkTokens+remaining[end].Tokens <= inputLimit {
		chunkTokens += remaining[end].Tokens
		end++
	}
	return remaining[:end], callMaxTokens, nil
}

// expandToAtomicGroups ensures that atomic groups are not split across the
// summary candidate boundary. If a group is partially included in the candidate
// set, all members of that group are added so the entire group is summarized
// together (rather than leaving a partial group in the "recent" portion).
func expandToAtomicGroups(items []contextMessage, candidateIndexes []int) []int {
	candidateSet := make(map[int]struct{}, len(candidateIndexes))
	for _, idx := range candidateIndexes {
		candidateSet[idx] = struct{}{}
	}

	groups := groupMembersMap(items)
	expanded := false
	for _, members := range groups {
		hasCandidate := false
		hasNonCandidate := false
		for _, idx := range members {
			if _, ok := candidateSet[idx]; ok {
				hasCandidate = true
			} else {
				hasNonCandidate = true
			}
			if hasCandidate && hasNonCandidate {
				break
			}
		}
		if hasCandidate && hasNonCandidate {
			for _, idx := range members {
				if _, ok := candidateSet[idx]; !ok {
					candidateSet[idx] = struct{}{}
					expanded = true
				}
			}
		}
	}

	if !expanded {
		return candidateIndexes
	}

	result := make([]int, 0, len(candidateSet))
	for idx := range candidateSet {
		result = append(result, idx)
	}
	slices.Sort(result)
	return result
}

func (m *Manager) summaryCandidateIndexes(items []contextMessage, trigger SummaryTriggerDimension) []int {
	ordinary := make([]int, 0, len(items))
	total := 0
	for index, item := range items {
		if isFixedContextMessage(item) {
			continue
		}
		ordinary = append(ordinary, index)
		total += summaryDimensionSize(item, trigger)
	}
	if len(ordinary) <= 1 {
		return nil
	}

	recentTarget := 0
	if trigger == SummaryTriggerMessage {
		recentTarget = m.config.MaxMessages / 2
	} else {
		recentTarget = int(math.Ceil(float64(total) * m.config.Summary.KeepRecentRatio))
	}
	if recentTarget < 1 {
		recentTarget = 1
	}
	recent := 0
	cut := len(ordinary)
	for position := len(ordinary) - 1; position >= 0; position-- {
		recent += summaryDimensionSize(items[ordinary[position]], trigger)
		cut = position
		if position > 0 && recent >= recentTarget {
			break
		}
	}
	if cut <= 0 {
		return nil
	}
	candidates := ordinary[:cut]
	candidates = expandToAtomicGroups(items, candidates)
	if len(candidates) == 0 {
		return nil
	}
	return candidates
}

func (m *Manager) summaryOutputTokenBudget(items []contextMessage, candidateSet map[int]struct{}, additionalTokens int) (int, error) {
	target := ratioBudget(m.config.InputBudget(), m.config.Summary.TargetRatio)
	preserved := additionalTokens
	for index, item := range items {
		if _, summarized := candidateSet[index]; !summarized {
			preserved += item.Tokens
		}
	}
	minimumSummaryTokens, err := m.counter.CountMessage(newSummaryMessage(""))
	if err != nil {
		return 0, err
	}
	budget := target - preserved
	if budget < minimumSummaryTokens {
		// A request can overshoot far beyond the trigger between manager calls.
		// In that case the configured recent share alone may exceed the target.
		// Reserve the largest dynamic summary that still fits beside fixed
		// context and the mandatory newest message; target trimming runs later.
		budget = target - additionalTokens - minimumRequiredTokenBudget(items)
	}
	return max(budget, minimumSummaryTokens), nil
}

func summaryDimensionSize(item contextMessage, trigger SummaryTriggerDimension) int {
	if trigger == SummaryTriggerMessage {
		return 1
	}
	return item.Tokens
}

func summaryPromptOverhead(maxContextTokens int) int {
	return min(512, max(8, maxContextTokens/10))
}

func countNonNilMessages(counter TokenCounter, messages []*schema.Message) (int, error) {
	total := 0
	for _, message := range messages {
		if message == nil {
			continue
		}
		tokens, err := counter.CountMessage(message)
		if err != nil {
			return 0, err
		}
		total += tokens
	}
	return total, nil
}

func sumContextMessageTokens(items []contextMessage) int {
	total := 0
	for _, item := range items {
		total += item.Tokens
	}
	return total
}

func countOrdinaryMessages(items []contextMessage) int {
	total := 0
	for _, item := range items {
		if !isFixedContextMessage(item) {
			total++
		}
	}
	return total
}

func containsSummary(messages []*schema.Message, expected *schema.Message) bool {
	if expected == nil {
		return false
	}
	for _, message := range messages {
		if message != nil && isSummaryMessage(message) && message.Content == expected.Content {
			return true
		}
	}
	return false
}

func minimumRequiredTokenBudget(items []contextMessage) int {
	required := 0
	latest := latestOrdinaryMessageIndex(items)
	for index, item := range items {
		if isFixedContextMessage(item) {
			required += item.Tokens
		}
		if index == latest {
			required += item.Tokens
		}
	}
	return required
}

func ratioBudget(limit int, ratio float64) int {
	if limit <= 0 || ratio <= 0 {
		return 0
	}
	budget := int(float64(limit) * ratio)
	if budget < 1 {
		return 1
	}
	return budget
}

func addTrimStats(left, right TrimStats) TrimStats {
	return TrimStats{
		RemovedMessages: left.RemovedMessages + right.RemovedMessages,
		RemovedTokens:   left.RemovedTokens + right.RemovedTokens,
	}
}

func IsBudgetError(err error) bool {
	return errors.Is(err, ErrFixedContextOverBudget) || errors.Is(err, ErrLatestMessageOverBudget) || errors.Is(err, ErrFinalContextOverBudget)
}
