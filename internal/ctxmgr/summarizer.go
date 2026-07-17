package ctxmgr

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// Summarizer LLM 驱动摘要压缩
type Summarizer struct {
	chatModel model.BaseChatModel
	threshold float64 // 触发阈值，默认 0.8
}

// NewSummarizer 创建摘要压缩器
func NewSummarizer(chatModel model.BaseChatModel, threshold float64) *Summarizer {
	if threshold <= 0 {
		threshold = 0.8
	}
	return &Summarizer{chatModel: chatModel, threshold: threshold}
}

// CompressIfNeeded 超阈值时将旧消息压缩为摘要
func (s *Summarizer) CompressIfNeeded(ctx context.Context, messages []*schema.Message, maxTokens int, counter TokenCounter) ([]*schema.Message, error) {
	total, err := counter.CountMessages(messages)
	if err != nil {
		return nil, err
	}

	if float64(total) < s.threshold*float64(maxTokens) {
		return messages, nil
	}

	// 分离 system 消息
	var systemMsgs, otherMsgs []*schema.Message
	for _, m := range messages {
		if m.Role == schema.System {
			systemMsgs = append(systemMsgs, m)
		} else {
			otherMsgs = append(otherMsgs, m)
		}
	}

	if len(otherMsgs) <= 2 {
		return messages, nil
	}

	// 保留最近 20% 的消息
	recentCount := max(1, len(otherMsgs)*20/100)
	oldMsgs := otherMsgs[:len(otherMsgs)-recentCount]
	recentMsgs := otherMsgs[len(otherMsgs)-recentCount:]

	// 生成摘要
	summary, err := s.generateSummary(ctx, oldMsgs)
	if err != nil {
		return nil, fmt.Errorf("生成摘要失败: %w", err)
	}

	result := make([]*schema.Message, 0, len(systemMsgs)+2+len(recentMsgs))
	result = append(result, systemMsgs...)
	result = append(result, schema.SystemMessage("[对话摘要] "+summary))
	result = append(result, recentMsgs...)

	return result, nil
}

func (s *Summarizer) generateSummary(ctx context.Context, messages []*schema.Message) (string, error) {
	prompt := "请将以下对话历史压缩为简洁的摘要，保留关键信息和要点：\n\n"
	for _, m := range messages {
		prompt += fmt.Sprintf("[%s]: %s\n", m.Role, m.Content)
	}

	resp, err := s.chatModel.Generate(ctx, []*schema.Message{schema.UserMessage(prompt)})
	if err != nil {
		return "", err
	}
	return resp.Content, nil
}
