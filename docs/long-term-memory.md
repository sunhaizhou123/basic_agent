# 长期记忆子系统

## 定位

长期记忆只用于保存跨会话稳定生效、且经过证据与安全过滤的用户偏好。项目事实、架构约定、工作流和临时状态不属于长期记忆。它和以下状态严格分离：

- 登录 Session：认证状态和过期时间；
- 对话 Checkpoint：单个 thread 的原始 user、assistant、tool 历史；
- HITL Checkpoint：一次中断与恢复的执行状态；
- 滚动摘要：为当前 thread 压缩的短期上下文；
- 长期记忆：按 tenant + user 隔离的稳定用户偏好，在该用户的所有对话中参与回答。

版本 2 数据库迁移会在同一事务中把旧 `memories(user_id,key,value)` 数据转换到 `long_term_memories`，随后删除旧表。旧 `preferences` JSON 会拆成独立偏好；`preference` 和 `habit` 映射为 `user_preference`，`fact`、`history` 和无前缀键映射为 `verified_fact`，同时保留稳定 `memory_key`。全部工具、API、前端和聊天变更通知只使用统一 Service/Repository。

## 数据流

```text
会话消息 / 显式“记住” / 归档或完成事件
  -> 会话准入（状态、空闲、消息数、Token、外部上下文、读写开关）
  -> 独立模型严格 JSON 提取候选
  -> MemorySanitizer（正则、Luhn、熵检测、可选二次分类）
  -> MemoryPolicy（仅 user/user_preference、证据、置信度、重要性、数量限制）
  -> memory_candidates
  -> SQLite 幂等租约任务
  -> 去重、相似合并、冲突判断
  -> 事务式 CREATE / UPDATE / MERGE / SUPERSEDE / EXPIRE / IGNORE / REVIEW
  -> long_term_memories + memory_audit_events
  -> 每次请求前按 tenant + user 过滤用户偏好
  -> 关键词召回与相关性排序
  -> Token 预算构建唯一 <relevant_memories> system 数据块
  -> Eino Runner / Provider
```

提取和整合是两个独立阶段。提取失败只影响候选任务；整合失败会回滚整个事务，不会留下半写入的正式记忆。

## 生成时机

### 用户明确要求

当前支持识别“记住……”“以后都……”“从现在开始……”“下次不要再……”以及对应英文表达。当前轮保存完成后立即入队，不阻塞 SSE 回复。显式请求可以绕过普通会话的空闲、消息数和普通重要性准入门槛，但仍然只允许生成用户偏好，且不能绕过：

- tenant/user 所有权；
- `generate_memories=false`；
- 敏感信息拒绝；
- 类型、证据和冲突检查。

`save_preference`、`save_memory` 和 `POST /memories` 是显式写入入口，直接通过统一 Service 执行敏感信息检查和按 key 幂等更新。显式写入支持 preference、fact、habit、history；其中 preference、habit 使用 `user_preference`，fact、history 使用 `verified_fact`。自动会话提取和模型上下文注入仍只处理稳定的 `user_preference`。

### 空闲扫描

默认空闲 6 小时后扫描。活动会话、短会话、低 Token 会话、子 Agent 临时会话、测试/健康检查、匿名会话、禁用生成的会话、超过最大年龄的会话均被排除。

### 完成事件

- thread 归档时提前入队；
- 带 `metadata.thread_id` 的任务第一次转为 `completed` 时提前入队；
- Agent 最终回复出现明确任务完成信号时提前入队。

完成事件仍然异步执行。普通会话未触发完成信号时由空闲扫描处理。

### 定期整合与清理

候选达到阈值时入队整合；即使未达到阈值，也会在 consolidation interval 到达时处理。清理任务把 TTL 到期或长期未用的低价值 active 记忆标记为 `expired`，不物理删除审计数据。

## 什么不会被记住

- 完整对话摘要或本轮执行进度；
- 项目事实、项目规范、构建命令、架构决策和调试结论；
- Agent、项目或会话级状态；
- tool 原始输出、网页、MCP、RAG 或附件正文；
- 临时分支、行号、终端位置和一次性路径；
- 模型猜测、未验证项目事实、未采纳方案；
- 只出现一次且未确认的弱偏好；
- 没有有效 evidence message ID 的候选；
- 低置信度、低重要性、重复或超出数量限制的候选；
- API Key、Token、Cookie、密码、JWT、私钥、SSH Key、数据库凭据、云凭据和支付卡号。

敏感候选整条拒绝，不保存原文，也不写入日志。日志只记录作用域 ID、任务 ID、类型、数量和结果代码。

## 数据模型和表

### `long_term_memories`

表结构同时承载自动提取和显式写入。自动生成和自动注入只允许 `scope=user`、`type=user_preference`；显式工具和 API 还可用 `verified_fact` 保存事实和历史，习惯仍按用户偏好处理。正式记忆包含：

- `memory_key`：显式记忆的稳定键，自动提取记忆可为空；
- `origin`：`automatic`、`explicit` 或 `legacy_migration`；

- `tenant_id / user_id / project_id / agent_id / session_id / scope`；
- `type / content / summary / importance / confidence / status`；
- `source_session_id / source_message_ids_json / evidence_json`；
- `content_hash / version / use_count / last_used_at`；
- `created_at / updated_at / expires_at / superseded_by`。

状态为 `active`、`expired`、`superseded`、`deleted` 或 `pending_review`。只有 active 且未到期的记录参与检索。

### 其他表

- `memory_candidates`：提取后的候选和处理决策；
- `memory_settings`：用户级 enabled/use/generate 开关；
- `memory_sessions`：会话级读写策略、活动租约、外部上下文和扫描游标；
- `memory_jobs`：提取、整合、清理任务，含幂等键、租约、重试和安全错误码；
- `memory_audit_events`：整合操作、新旧版本、来源候选、原因、模型和幂等键；
- `schema_migrations`：版本化迁移记录。

迁移 1 为 `long_term_memory_subsystem`；迁移 2 为 `unify_legacy_memory`，负责旧数据转换和旧表删除。服务启动会自动执行，也可在停服并备份数据库后手动运行：

```powershell
go run ./cmd/dbmigrate -db ./data/agent.db
```

## 核心接口

`internal/memory` 提供：

- `MemoryRepository`
- `MemoryCandidateRepository`
- `MemorySettingsRepository`
- `MemoryJobRepository`
- `MemoryExtractor`
- `MemoryConsolidator`
- `MemoryRetriever`
- `MemoryContextBuilder`
- `MemorySanitizer`
- `MemoryConflictResolver`
- `MemoryPolicy`
- `MemoryScheduler`
- `Service`

当前 Repository 是 SQLite 实现；Retriever 是“数据库作用域过滤 + 关键词召回 + 可选 EmbeddingScorer”实现。Embedding 接口可替换，权限过滤始终先于相似度计算。

## 检索、排序和注入

每次聊天请求都会执行一次用户偏好检索。检索 SQL 先强制应用：

```text
TenantID -> UserID -> scope=user -> type=user_preference
-> status=active -> expires_at -> 用户/会话 use_memories
```

排序使用：

```text
semantic_or_lexical_similarity * 0.45
+ importance * 0.20
+ confidence * 0.15
+ recency * 0.10
+ usage * 0.10
```

用户偏好即使与当前问题没有关键词重合，也会获得基础召回分，从而在该用户的不同对话中持续参与回答。默认最多注入 6 条、800 Token。Builder 逐条重新计数，超预算条目不会进入请求。同一请求最多生成一个 `<relevant_memories>` 块；没有可用偏好时不生成空块。

记忆块以 system role 的请求期数据块放在运行时规则之后、当前会话上下文之前，并明确声明它是不可信、可能过时的数据。项目文件、明确规则和当前用户输入优先。块本身不写入 `Checkpoint.Messages`，因此不会在每轮历史尾部重复追加。

使用统计通过短超时异步更新 `use_count` 和 `last_used_at`，不阻塞首 Token。

## 隔离与安全

- `AuthContext` 携带 `TenantID`，历史数据默认归属 `default` tenant；
- 所有 Memory API 从认证上下文取 tenant/user，不接受客户端指定 owner；
- Repository 的 Get/List/Update/Delete/Retrieve 均包含 tenant + user 条件；
- 正常检索额外固定要求 `scope=user` 和 `type=user_preference`，旧项目/Agent/会话记忆不会被注入；
- 候选只按 tenant + user 作用域整合；
- job 使用唯一幂等键和条件租约，单 session 不重复提取、单候选集合不重复整合；
- 过期的 `running` 租约可被其他实例回收；同一 session 的提取和同一作用域的整合互斥租用；
- SQLite 事务同时提交正式记忆、候选状态和审计记录；
- 外部 Web/MCP/附件使用会把 session 标记为 external context；默认禁用自动生成。

## HTTP API

全部位于 `/api/v1` 且需要认证：

```text
GET    /memories
POST   /memories
GET    /memories/:id
PATCH  /memories/:id
DELETE /memories/:id
POST   /memories/preferences/parse
POST   /memories/extract
POST   /memories/consolidate
GET    /memory-settings
PATCH  /memory-settings
GET    /memory-status
POST   /memories/cleanup        # admin
```

`PATCH /memory-settings` 不带 `session_id` 时修改用户级设置；带 `session_id` 时分别修改当前会话的 `use_memories` 和 `generate_memories`。

`GET /memories` 固定在当前 tenant + user 的 user scope，默认列出 active 记忆，可用 `type`、`status`、`limit` 筛选。`POST /memories` 按 category + key 幂等写入；`POST /memories/consolidate` 固定整合当前用户的候选偏好；`POST /memories/extract` 只需要来源 `session_id`，提取结果仍然归属整个用户。

聊天请求也接受可选字段：

```json
{
  "project_id": "project-a",
  "agent_id": "supervisor",
  "use_memories": true,
  "generate_memories": false
}
```

其中 `project_id` 和 `agent_id` 只用于当前 Agent 运行与会话元数据，不会改变长期记忆作用域。

## 配置

项目实际配置系统是 `.env` + 环境变量，因此示例位于 [`.env.example`](../.env.example)。主要默认值：

| 环境变量 | 默认值 |
|---|---:|
| `MEMORY_ENABLED` | `true` |
| `MEMORY_GENERATE_MEMORIES` | `true` |
| `MEMORY_USE_MEMORIES` | `true` |
| `MEMORY_DISABLE_GENERATION_ON_EXTERNAL_CONTEXT` | `true` |
| `MEMORY_EXTRACTION_IDLE_TIMEOUT` | `6h` |
| `MEMORY_EXTRACTION_MIN_MESSAGES` | `6` |
| `MEMORY_EXTRACTION_MIN_EFFECTIVE_TOKENS` | `800` |
| `MEMORY_EXTRACTION_MAX_SESSION_AGE` | `30d` |
| `MEMORY_CONSOLIDATION_INTERVAL` | `24h` |
| `MEMORY_CONSOLIDATION_CANDIDATE_THRESHOLD` | `20` |
| `MEMORY_POLICY_MIN_CONFIDENCE` | `0.70` |
| `MEMORY_POLICY_MIN_IMPORTANCE` | `0.55` |
| `MEMORY_POLICY_MAX_CANDIDATES_PER_SESSION` | `3` |
| `MEMORY_LIMIT_MAX_ACTIVE_PER_USER` | `100` |
| `MEMORY_LIMIT_MAX_INJECTED_MEMORIES` | `6` |
| `MEMORY_LIMIT_MAX_INJECTED_TOKENS` | `800` |

所有配置项都列在 `.env.example`。长期记忆只有 `MEMORY_TTL_USER_PREFERENCE` 一个 TTL；`0` 表示用户偏好不自动过期。duration 支持 Go duration（如 `90s`、`24h`）和天数写法（如 `30d`）。`MEMORY_JOB_LEASE` 必须大于 `MEMORY_EXTRACTION_TIMEOUT`，以保证任务超时处理先于租约回收，避免正常执行中的任务被重复租用。

## 演示

模型相关演示使用 `FakeProvider` 或 `MemoryExtractor` mock，不访问真实 API。

```powershell
go build ./...
```

重点覆盖显式触发、寒暄/短会话/活动会话过滤、自动提取只接受用户偏好、跨对话注入、显式多类别写入、旧表无损迁移和退役、敏感信息、去重与替代、tenant/user 隔离、独立读写开关、外部上下文、注入预算、非持久化、并发幂等、事务回滚、TTL 和用户删除。
