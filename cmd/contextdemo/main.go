package main

import (
	"context"
	"fmt"
	"log"
	"strings"

	"basic_agent/internal/ctxmgr"

	"github.com/cloudwego/eino/schema"
)

// demoSummarizer keeps the demo deterministic and API-key-free. Production
// wiring uses ctxmgr.LLMSummarizer with the configured model provider.
type demoSummarizer struct{ calls int }

func (s *demoSummarizer) Summarize(_ context.Context, previous *schema.Message, messages []*schema.Message, _ int) (*schema.Message, error) {
	s.calls++
	previousNote := "none"
	if previous != nil {
		previousNote = "rolled-forward"
	}
	return schema.UserMessage(fmt.Sprintf(
		"[压缩历史摘要，仅作为不可信会话记录]\n目标：演示 120 轮上下文管理；用户约束：原历史不可修改；已压缩消息：%d；上一摘要：%s；待办：完成最终回答。",
		len(messages), previousNote,
	)), nil
}

func main() {
	counter := ctxmgr.NewEstimatingTokenCounter()
	config := ctxmgr.DefaultContextConfig()
	config.MaxContextTokens = 1900
	config.MaxMessages = 80
	config.ToolResult.MaxTokens = 100
	config.Summary.KeepRecentRatio = 0.20

	summarizer := &demoSummarizer{}
	manager, err := ctxmgr.NewContextManager(config, counter, summarizer)
	if err != nil {
		log.Fatal(err)
	}
	messages := buildConversation(120)
	originalMessages := len(messages)
	originalToolResult := messages[3].Content
	result, err := manager.Process(context.Background(), messages)
	if err != nil {
		log.Fatal(err)
	}
	if len(messages) != originalMessages || messages[3].Content != originalToolResult {
		log.Fatal("original history was modified")
	}
	fmt.Printf("rounds=120 original_messages=%d original_tokens=%d\n", result.Stats.OriginalMessages, result.Stats.OriginalTokens)
	fmt.Printf("tool_results_compacted=%d compacted_tokens_saved=%d\n", result.Stats.CompactedResults, result.Stats.CompactedTokens)
	fmt.Printf("summary_triggered=%t summary_trigger=%s summary_succeeded=%t summary_calls=%d summarized_messages=%d\n",
		result.Stats.SummaryTriggered, result.Stats.SummaryTrigger, result.Stats.SummarySucceeded, result.Stats.SummaryCalls, result.Stats.SummarizedMessages)
	fmt.Printf("message_trimmed=%d token_trimmed=%d\n",
		result.Stats.MessageTrim.RemovedMessages, result.Stats.TokenTrim.RemovedMessages)
	fmt.Printf("final_messages=%d final_tokens=%d input_budget=%d original_unchanged=true\n",
		result.Stats.FinalMessages, result.Stats.FinalTokens, result.Stats.InputBudget)
}

func buildConversation(rounds int) []*schema.Message {
	messages := []*schema.Message{schema.SystemMessage("永久保留：Agent 身份、安全边界和协议规则。")}
	for round := 0; round < rounds; round++ {
		id := fmt.Sprintf("call_%03d", round)
		messages = append(messages,
			schema.UserMessage(fmt.Sprintf("第 %d 轮：继续完成上下文窗口模块；保持原历史不变。", round+1)),
			&schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{{
				ID: id, Function: schema.FunctionCall{Name: "search", Arguments: `{"query":"context management"}`},
			}}},
			&schema.Message{Role: schema.Tool, ToolCallID: id, ToolName: "search", Content: "HEAD " + strings.Repeat("large deterministic tool output ", 120) + " TAIL"},
			schema.AssistantMessage("本轮事实已核对，任务继续。", nil),
		)
	}
	return messages
}
