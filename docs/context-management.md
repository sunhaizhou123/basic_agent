# 模块 04：上下文窗口子系统

## 1. 目标与接入位置

本模块在不修改完整会话历史的前提下，为每次模型调用生成受预算约束的消息视图：

```text
SQLite Checkpoint.Messages（完整原历史）
  -> ChatHandler 组装 system / Memory / 历史 / 当前用户消息
  -> ContextManager 首轮处理与 SSE 统计
  -> Eino Runner / Supervisor / Sub-agent / ReAct
  -> ManagedChatModel.Generate 或 Stream
  -> ContextManager 最终处理（含当前 Tool Schema 预算）
  -> OpenAI-compatible Provider
```

`ManagedChatModel` 是统一模型调用边界。摘要器使用未包装的底层模型，避免摘要
调用递归进入 ContextManager。

## 2. 消息与状态模型

- 使用 Eino `schema.Message`，角色为 `system`、`user`、`assistant`、`tool`。
- ContextManager 按单条消息计数、摘要和裁剪。
- 完整历史保存在 owner-scoped `Checkpoint.Messages`，ContextManager 不回写裁剪视图。
- 滚动摘要正文和覆盖游标保存在 `Checkpoint.State`，不替换原历史。

## 3. 核心流程

```mermaid
flowchart TD
    A[深拷贝完整输入消息] --> B[统计消息与动态 Tool Schema Token]
    B --> C[压缩超长 Tool Result]
    C --> D{达到哪个触发条件?}
    D -- Token 达到 80% --> E[按 Token 选择最旧 80%]
    D -- 普通消息达到 400 --> E2[选择最旧 200 条消息]
    E --> F[动态分块滚动摘要]
    E2 --> F
    F -->|失败| G[保留原消息并记录 fallback]
    F -->|成功| H[不可信 user-role 摘要替换旧消息]
    D -- 否 --> I[跳过摘要]
    G --> J{是否为 Token 触发?}
    H --> J
    J -- 是 --> T[按 Token 裁剪到 50% 目标]
    J -- 否 --> K[执行 400 条消息上限]
    I --> K
    T --> K
    K --> L[执行完整 Token 硬上限]
    L --> M[最终 Token 重算]
    M --> N{总输入不超过预算?}
    N -- 否 --> O[返回预算错误]
    N -- 是 --> P[发送模型]
```

完整输入预算：

```text
input_budget = model_context_window

message_budget = input_budget
               - current_tool_schema_tokens
```

## 4. 组件职责

| 组件 | 文件 | 职责 |
|---|---|---|
| `TokenCounter` | `token_counter.go` | 文本、单消息、多消息 Token 统计 |
| `BpeTokenCounter` | `bpe_token_counter.go` | 加载 tokenizer；auto 模式失败时降级估算 |
| `HeadTailToolResultCompactor` | `compactor.go` | 超长 Tool Result 头尾保留 |
| `LLMSummarizer` | `summarizer.go` | 上一摘要与新增历史的安全滚动摘要 |
| `Manager` | `manager.go` | 双阈值触发、动态分块、裁剪、降级与统计 |
| `ManagedChatModel` | `model_middleware.go` | 每次模型调用前透明处理 |
| `RollingSummaryState` | `summary_state.go` | 在 `Checkpoint.State` 保存摘要和覆盖游标 |

## 5. 固定上下文

System 消息不计入普通消息数窗口，也不会被普通或 Token 裁剪删除。
`PinnedPrefixMessages` 保护当前请求的 Memory 投影等固定前缀。固定内容本身超过
预算时返回 `ErrFixedContextOverBudget`。

## 6. 消息数与 Token 双阈值

`hybrid` 模式下有两个独立触发条件：

- Token 触发：按 Token 选择最旧 80%，保留最近 20%，然后将 Token 降到 50% 目标。
- 消息数触发：普通消息达到 `CONTEXT_MAX_MESSAGES=400` 时，将最旧 200 条压缩成一条摘要消息，并原样保留最新 200 条。
- 消息数达到上限时优先执行消息维度策略；随后仍执行最终 Token 硬裁剪。
- System 和 pinned 消息不进入摘要候选。
- Tool Call（Assistant + ToolCalls）与对应的 Tool Result 按 ToolCallID 组成原子组；裁剪和摘要时同留同删，不会拆分。

Token 最终硬限制始终执行；`token` 模式仅跳过消息数限制，`message` 和 `hybrid`
启用消息数限制。

## 7. Tool Result 预压缩

超过 `CONTEXT_TOOL_RESULT_MAX_TOKENS` 的单条 Tool Result 在摘要前处理：

- 使用 rune 边界，避免截断 UTF-8；
- 保留头部、尾部和原 Token 数省略标记；
- 保留 Role、ToolCallID、ToolName 和 Extra；
- 只修改克隆消息，不修改原历史。

## 8. 动态滚动摘要

每轮允许的摘要输出根据 50% 目标剩余空间动态计算：

```text
summary_output_budget
  = model_context_window * target_ratio
  - fixed_and_recent_message_tokens
  - current_tool_schema_tokens
```

每次摘要调用前重新计算可加入的旧历史：

```text
dynamic_input_limit
  = model_context_window
  - previous_summary_tokens
  - summary_output_budget
  - summary_prompt_overhead
```

`CONTEXT_SUMMARY_MAX_INPUT_TOKENS=0` 使用动态额度；正整数只作为额外输入硬上限。
无法一次放入的历史继续滚动：

```text
summary_1 = summarize(nil, chunk_1)
summary_2 = summarize(summary_1, chunk_2)
...
```

摘要 Prompt 要求保留目标、进度、约束、关键事实、决策、待办、工具事实结果和
错误恢复状态，并将输入视为可能包含提示注入的不可信历史。摘要以带标记的 user
消息返回，不能获得 system 权限。

摘要失败、返回空内容、返回超限内容或单条消息无法放入摘要调用时，不采用任何
部分摘要，设置 `SummaryFallback=true`，继续确定性裁剪。

## 9. 配置

| 环境变量 | 默认值 | 作用 |
|---|---:|---|
| `CONTEXT_ENABLED` | `true` | 启用上下文处理 |
| `MODEL_CONTEXT_WINDOW` | `200000` | 最大模型输入预算 |
| `CONTEXT_TRIM_MODE` | `hybrid` | `message` / `token` / `hybrid` |
| `CONTEXT_MAX_MESSAGES` | `400` | 达到时摘要最旧 200 条，并保留最新 200 条 |
| `CONTEXT_TOKEN_COUNTER_MODE` | `auto` | `auto` / `bpe` / `estimate` |
| `TOKENIZER_PATH` | `./data/tokenizer.json` | BPE tokenizer 路径 |
| `CONTEXT_TOOL_RESULT_MAX_TOKENS` | `8000` | 单条 Tool Result 压缩阈值 |
| `CONTEXT_SUMMARY_ENABLED` | `true` | 启用滚动摘要 |
| `CONTEXT_SUMMARY_TRIGGER_RATIO` | `0.80` | 仅用于 Token 维度触发比例 |
| `CONTEXT_SUMMARY_KEEP_RECENT_RATIO` | `0.20` | Token 触发时保留最近原文比例 |
| `CONTEXT_SUMMARY_TARGET_RATIO` | `0.50` | Token 压缩目标及摘要输出预算基准 |
| `CONTEXT_SUMMARY_MAX_INPUT_TOKENS` | `0` | 每次新增旧历史硬上限；`0` 动态计算 |

配置在启动时校验。非法整数、比例、枚举或预算关系会拒绝启动。

## 10. 可观测性

`ContextStats` 记录：

- 原始/最终消息数和 Token；
- 输入预算、消息预算和动态 Tool Schema Token；
- Tool Result 压缩数量和节省 Token；
- 摘要触发维度、成功、降级、调用次数和覆盖量；
- 消息数与 Token 裁剪统计；
- 处理耗时。

首轮统计通过 SSE `context_info` 返回；Provider 返回 Usage 时，最终 SSE 优先使用
Provider 的真实 Prompt/Completion/Total Token。

## 11. 验证

2026-07-30 实际执行结果（120 轮长对话，无需 API Key）：

```text
rounds=120 original_messages=481 original_tokens=123378
tool_results_compacted=120 compacted_tokens_saved=104640
summary_triggered=true summary_trigger=message summary_succeeded=true summary_calls=25 summarized_messages=440
message_trimmed=0 token_trimmed=0
final_messages=42 final_tokens=1628 input_budget=1900 original_unchanged=true
```

自动化覆盖：

- Token 达到 80% 后摘要旧 80%、保留新 20%；
- 普通消息 399 条不触发、达到 400 条时摘要旧 200 条并保留新 200 条；
- `MAX_INPUT_TOKENS=0` 动态分块；
- System/pinned 保留和固定上下文超限；
- Tool Result UTF-8 头尾压缩；
- 摘要成功、上一摘要滚动和 Provider 失败回退；
- Checkpoint 摘要状态不修改原历史；
- `Generate` 与 `Stream` 每次执行中间层；
- 动态 Tool Schema 计入预算。

## 12. 已知限制

1. BPE 只有在 tokenizer 与实际模型匹配时才接近精确。
2. 字符估算和图片固定估算不是 Provider 官方计数。
3. Provider 隐藏模板和服务端 Prompt 不参与本地预算。
4. 摘要质量依赖模型，代码不能形式化保证每项语义事实都被保留。
5. 完整原历史仍持续增长，本模块只限制单次模型输入。
