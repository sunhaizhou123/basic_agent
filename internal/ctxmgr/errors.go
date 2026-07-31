package ctxmgr

import "errors"

// 上下文管理错误定义
var (
	// ErrInvalidTokenBudget token 预算必须非负
	ErrInvalidTokenBudget = errors.New("token budget must not be negative")
	// ErrFixedContextOverBudget 固定（system/pinned）消息超出上下文预算
	ErrFixedContextOverBudget = errors.New("pinned/system messages exceed context budget")
	// ErrLatestMessageOverBudget 最新消息超出上下文预算
	ErrLatestMessageOverBudget = errors.New("latest message exceeds context budget")
	// ErrSummaryFailed LLM 摘要失败（调用方可降级为硬裁剪）
	ErrSummaryFailed = errors.New("LLM summary generation failed")
	// ErrSummaryContentEmpty 摘要模型返回空内容
	ErrSummaryContentEmpty = errors.New("summary model returned empty content")
	// ErrSummaryOverLimit 摘要内容超过最大 Token 限制
	ErrSummaryOverLimit = errors.New("summary content exceeds max token limit")
	// ErrConfigInvalid 配置校验失败
	ErrConfigInvalid = errors.New("context config validation failed")
	// ErrToolResultCompactionFailed Tool 结果压缩失败
	ErrToolResultCompactionFailed = errors.New("tool result compaction failed")
	// ErrFinalContextOverBudget means the mandatory final recount did not fit.
	ErrFinalContextOverBudget = errors.New("final context exceeds input budget")
)
