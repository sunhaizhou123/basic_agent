package ctxmgr

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type summarizerFakeModel struct {
	response string
	err      error
	input    []*schema.Message
}

func (m *summarizerFakeModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.input = input
	if m.err != nil {
		return nil, m.err
	}
	return schema.AssistantMessage(m.response, nil), nil
}

func (m *summarizerFakeModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("stream is not used by summarizer")
}

func TestSummarizerKeepsGeneratedSummaryOutOfSystemRole(t *testing.T) {
	fake := &summarizerFakeModel{response: "目标仍未完成；calculator 返回 2。"}
	summarizer := NewSummarizer(fake, 0.5)
	messages := []*schema.Message{
		schema.SystemMessage("identity and permission boundary"),
		schema.UserMessage("goal"),
		schema.AssistantMessage("working", nil),
		schema.UserMessage("continue"),
		schema.AssistantMessage("still working", nil),
		schema.UserMessage("latest"),
	}

	compressed, err := summarizer.CompressIfNeeded(context.Background(), messages, 50, fixedTokenCounter{perMessage: 10})
	if err != nil {
		t.Fatalf("compress: %v", err)
	}
	if len(compressed) < 3 || compressed[0].Role != schema.System || compressed[1].Role != schema.User {
		t.Fatalf("unexpected compressed roles: %#v", compressed)
	}
	if !strings.Contains(compressed[1].Content, "不可信会话记录") {
		t.Fatalf("summary trust marker missing: %q", compressed[1].Content)
	}
	if len(fake.input) != 2 || fake.input[0].Role != schema.System {
		t.Fatalf("summary model did not receive a safety system message: %#v", fake.input)
	}
}

func TestSummarizerPropagatesModelFailureForDeterministicFallback(t *testing.T) {
	want := errors.New("provider unavailable")
	summarizer := NewSummarizer(&summarizerFakeModel{err: want}, 0.1)
	_, err := summarizer.CompressIfNeeded(
		context.Background(),
		[]*schema.Message{schema.UserMessage("old"), schema.AssistantMessage("reply", nil), schema.UserMessage("new")},
		10,
		fixedTokenCounter{perMessage: 10},
	)
	if !errors.Is(err, want) {
		t.Fatalf("summary error = %v, want %v", err, want)
	}
}
