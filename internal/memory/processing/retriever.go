package processing

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"basic_agent/internal/memory/domain"
	"basic_agent/internal/memory/repository"
)

type EmbeddingScorer interface {
	Similarity(ctx context.Context, query, document string) (float64, error)
}

type RetrievedMemory struct {
	Memory domain.Memory
	Score  float64
}

type MemoryRetriever interface {
	Retrieve(ctx context.Context, scope domain.Scope, query string, limit int) ([]RetrievedMemory, error)
}

type HybridRetriever struct {
	repository repository.MemoryRepository
	embedding  EmbeddingScorer
	now        func() time.Time
}

func NewHybridRetriever(repo repository.MemoryRepository, embedding EmbeddingScorer) *HybridRetriever {
	return &HybridRetriever{repository: repo, embedding: embedding, now: time.Now}
}

func (r *HybridRetriever) Retrieve(
	ctx context.Context,
	scope domain.Scope,
	query string,
	limit int,
) ([]RetrievedMemory, error) {
	if limit <= 0 {
		limit = 12
	}
	now := r.now().UTC()
	pool, err := r.repository.ListRetrievalPool(ctx, scope, now, 2000)
	if err != nil {
		return nil, err
	}
	ranked := make([]RetrievedMemory, 0, len(pool))
	for _, memory := range pool {
		if memory.Scope != domain.ScopeUser || memory.Type != domain.TypeUserPreference {
			continue
		}
		similarity := lexicalSimilarity(query, memory.Content+" "+memory.Summary)
		if r.embedding != nil {
			semantic, scoreErr := r.embedding.Similarity(ctx, query, memory.Content)
			if scoreErr == nil {
				similarity = max(similarity, domain.Clamp01(semantic))
			}
		}
		if strings.TrimSpace(query) != "" && similarity <= 0 {
			similarity = 0.20
		}
		recency := recencyScore(now, memory.UpdatedAt)
		usage := math.Log1p(float64(memory.UseCount)) / math.Log(101)
		if usage > 1 {
			usage = 1
		}
		score := similarity*0.45 +
			memory.Importance*0.20 +
			memory.Confidence*0.15 +
			recency*0.10 +
			usage*0.10
		ranked = append(ranked, RetrievedMemory{Memory: memory, Score: score})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].Score == ranked[j].Score {
			return ranked[i].Memory.UpdatedAt.After(ranked[j].Memory.UpdatedAt)
		}
		return ranked[i].Score > ranked[j].Score
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	return ranked, nil
}

func recencyScore(now, updated time.Time) float64 {
	if updated.IsZero() || updated.After(now) {
		return 1
	}
	days := now.Sub(updated).Hours() / 24
	return math.Exp(-days / 180)
}

func lexicalSimilarity(left, right string) float64 {
	leftTerms := keywordTerms(left)
	rightTerms := keywordTerms(right)
	if len(leftTerms) == 0 || len(rightTerms) == 0 {
		return 0
	}
	intersection := 0
	for term := range leftTerms {
		if _, ok := rightTerms[term]; ok {
			intersection++
		}
	}
	union := len(leftTerms) + len(rightTerms) - intersection
	if union == 0 {
		return 0
	}
	score := float64(intersection) / float64(union)
	normalizedLeft := domain.NormalizeContent(left)
	normalizedRight := domain.NormalizeContent(right)
	if normalizedLeft != "" &&
		(strings.Contains(normalizedRight, normalizedLeft) || strings.Contains(normalizedLeft, normalizedRight)) {
		score = max(score, 0.85)
	}
	return domain.Clamp01(score)
}

func keywordTerms(content string) map[string]struct{} {
	terms := map[string]struct{}{}
	var latin strings.Builder
	var cjk []rune
	flushLatin := func() {
		if latin.Len() >= 2 {
			terms[latin.String()] = struct{}{}
		}
		latin.Reset()
	}
	flushCJK := func() {
		for index, character := range cjk {
			terms[string(character)] = struct{}{}
			if index+1 < len(cjk) {
				terms[string(cjk[index:index+2])] = struct{}{}
			}
		}
		cjk = nil
	}
	for _, character := range strings.ToLower(content) {
		switch {
		case unicode.Is(unicode.Han, character), unicode.Is(unicode.Hiragana, character),
			unicode.Is(unicode.Katakana, character), unicode.Is(unicode.Hangul, character):
			flushLatin()
			cjk = append(cjk, character)
		case unicode.IsLetter(character), unicode.IsDigit(character):
			flushCJK()
			latin.WriteRune(character)
		default:
			flushLatin()
			flushCJK()
		}
	}
	flushLatin()
	flushCJK()
	return terms
}
