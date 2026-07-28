# 参考项目静态研究

## 研究范围与证据边界

- 研究日期：2026-07-26。
- 参考项目一：`D:\VSCodeProjects\claude-code-sourcemap`。
- 参考项目二：`D:\VSCodeProjects\claude-code`。
- 本轮对两个目录仅做目录浏览、文本搜索和源码阅读；没有安装依赖、构建、运行测试、启动 CLI/MCP 或修改文件。
- 下文行号对应本轮检出的本地快照，后续参考仓库变化可能导致行号漂移。
- 本项目采用洁净室方式：只提炼设计目的、边界和失败模式，不复制源码、系统提示词、产品名称、服务地址、登录或遥测实现。

### 来源性质

`claude-code-sourcemap` 不是上游完整源码仓库。`extract-sources.js:4-43` 从 `package/cli.js.map` 的 `sources/sourcesContent` 写出 `restored-src`；因此它反映的是某个已打包版本的 sourcemap 输入，不能证明原始目录、构建配置、测试、Git 历史或未打包服务端代码。

`claude-code` 的 `package.json:4` 自述为 reverse-engineered CLI；`README.md:13` 同时说明在复原基础上加入扩展。因此本报告把它当作“可阅读的社区工程化复原与扩展项目”，不称为官方原始源码，也不把 README 的“完整复原”宣传语当作独立验证结论。

## claude-code-sourcemap

### Agent Loop

已确认的主链：

```text
QueryEngine
  -> query()
  -> queryLoop while(true)
  -> callModel
  -> collect tool_use
  -> runTools/runToolUse
  -> collect tool_result
  -> append assistant + tool results
  -> next model turn
  -> final/max-turn/error/cancel
```

证据：

- `restored-src/src/QueryEngine.ts:675` 调用 `query(...)`。
- `restored-src/src/query.ts:219-238` 暴露 `query`，`query.ts:241-307` 建立可变循环状态并进入 `while (true)`。
- `restored-src/src/query.ts:650-690` 通过可替换的 `deps.callModel` 调模型，并传递 messages、system prompt、tools 和 abort signal。
- `restored-src/src/query.ts:1380-1408` 执行 `runTools` 并把标准化后的用户侧 Tool Result 收入 `toolResults`。
- `restored-src/src/query.ts:1705-1728` 检查 `maxTurns`，随后把 `messagesForQuery + assistantMessages + toolResults` 作为下一轮状态。
- `restored-src/src/query.ts:980-1028` 在模型异常或取消后合成缺失 Tool Result，避免留下孤立 Tool Call。

可借鉴的是“每轮状态显式推进、Tool Result 必须先回填再调模型、取消时也保持消息配对”。`basic_agent` 继续复用 Eino ADK 的唯一 ReAct Runtime，不照搬该 TypeScript 循环。

### Tool 定义、工具池与执行入口

- `restored-src/src/Tool.ts:362-503` 的 `Tool` contract 集中声明名称、输入 Schema、`call`、只读/破坏性元数据、校验和权限检查。
- `restored-src/src/tools.ts:330-354` 的 `assembleToolPool` 组装内置与 MCP 工具，并做 deny 过滤。
- `restored-src/src/services/tools/toolExecution.ts:337-410` 的 `runToolUse` 先在模型可见工具中查找；未知 Tool 被转换为带原 `tool_use_id` 的错误 Tool Result。
- `toolExecution.ts:599-733` 先做 Zod Schema 和 Tool 自定义输入校验，失败时不调用 raw Tool。
- `toolExecution.ts:800-860` 运行 PreToolUse hooks。
- `toolExecution.ts:916-1045` 解析 permission 决策；非 allow 被转换成错误 Tool Result。
- `toolExecution.ts:1206-1222` 只有前置阶段通过后才调用 `tool.call`。
- `toolExecution.ts:1397-1410` 和 `toolExecution.ts:1696-1727` 分别处理成功后置阶段与失败标准化。

这里的核心价值不是具体类型，而是固定执行顺序：

```text
lookup -> schema -> tool validation -> pre hook -> permission
       -> raw call -> normalize -> post hook/audit -> tool_result
```

`basic_agent` 采用更小的 `ToolRegistry + ToolExecutor`：Registry 只管理定义，Executor 才是唯一执行边界。

### Permission 与 Hook 优先级

- `restored-src/src/utils/permissions/permissions.ts:1071-1141` 的规则检查先处理全 Tool deny，再处理 ask，再询问 Tool 自身。
- `permissions.ts:1158-1259` 的完整检查仍让 deny、显式 ask 和安全检查先于 bypass mode。
- `restored-src/src/services/tools/toolExecution.ts:995-1036` 对所有非 allow 决策停止执行并生成拒绝观察结果。

设计目的值得保留：deny 不能被普通 allow、Hook allow 或“工具看起来只读”覆盖。具体 permission mode、产品设置文件和交互 UI 不适合本作业。

### Message 与 Tool Result

- `restored-src/src/query.ts:1384-1400` 将 Executor 输出标准化为 API 可见的 user/tool-result message。
- `query.ts:1437-1456` 使用 `tool_use_id` 匹配 Tool Call 与 Tool Result。
- `query.ts:1714-1727` 明确在下一模型轮次前追加匹配结果。
- `restored-src/src/services/tools/toolExecution.ts:396-409,664-679,1029-1036,1715-1727` 表明未知 Tool、参数错误、拒绝、执行错误都走 Tool Result，而不是静默吞错。

本项目不复制其消息类型；只保留稳定 call ID、结构化错误和下一轮回填语义。

### Session、Context 与 Compaction

- `restored-src/src/utils/sessionStorage.ts:198-224` 以项目目录与 `sessionId.jsonl` 定位 transcript。
- `sessionStorage.ts:401-404` 的存在检查也只使用当前项目目录和 sessionId；该本地 CLI 存储模型没有本作业要求的应用用户 owner 参数。
- `restored-src/src/utils/queryContext.ts:44-73` 并行构建 default system prompt、user context 和 system context。
- `restored-src/src/services/compact/compact.ts:326-360` 固定 post-compact 顺序并记录保留段边界。
- `compact.ts:384-387` 将压缩定义为“摘要旧消息并保留近期历史”，`compact.ts:596-639` 生成 boundary marker 和 summary messages。

可以借鉴完整消息组、压缩边界、摘要加近期尾部；不能照搬无应用 owner 的 JSONL Session，也不能复制产品 system prompt。

### Subagent

- `restored-src/src/tools/AgentTool/runAgent.ts:292-300` 明确接收预组装的 worker 工具池。
- `runAgent.ts:465-478` 会重建子 Agent 的 session allow rules，但仍保留 SDK/CLI 级规则。
- `restored-src/src/tools/AgentTool/AgentTool.tsx:568-577` 按 worker 自身 permission mode 独立调用 `assembleToolPool`，注释明确其不受父工具限制。
- `runAgent.ts:748-757` 子 Agent 复用同一个 `query` 循环。

“复用 Runtime、独立上下文”可借鉴；“worker 独立重建完整工具池”不满足本作业的 `child_tools ⊆ parent_allowed_tools`，因此明确拒绝。

### MCP 旁路

`restored-src/src/entrypoints/mcp.ts:136-157` 没有进入 `runToolUse/checkPermissionsAndCallTool`，而是自行调用 `validateInput` 后直接 `tool.call`，仅把 `hasPermissionsToUseTool` 作为回调传入。它没有中央路径的 Schema `safeParse`、Pre/Post hook 编排和统一结果处理。

这证明存在不同于主 Executor 的执行入口，是需要单独审计的信任边界；静态证据本身不等同于已证明的远程漏洞。`basic_agent` 的 MCP adapter 必须先注册，再由同一 Executor 调用 raw Tool。

### 与特定产品环境耦合的部分

- `restored-src/src/utils/model/providers.ts:4-13` 只定义 `firstParty/bedrock/vertex/foundry` 选择。
- `restored-src/src/constants/prompts.ts:452,758` 包含产品身份和 Agent prompt。
- Auth、OAuth、遥测、Statsig、产品服务 URL、TUI 和更新机制都不属于 WPS 基础作业。

这些部分既不需要，也不得移植到 `basic_agent`。

## claude-code

### 工程性质与启动组织

- `package.json:4` 明确标注 reverse-engineered，`package.json:32-35` 使用 workspace。
- `build.ts:19-31` 使用 Bun 构建 `src/entrypoints/cli.tsx`。
- `src/entrypoints/cli.tsx:355-359` 动态加载并调用 `src/main.tsx`。
- `src/main.tsx:743` 是主入口；`main.tsx:1066-1097` 组装 Commander 并在 `preAction` 执行初始化。
- `src/main.tsx:2377-2417` 在进入交互链前完成 setup、命令和 Agent 定义加载。

这对 composition root、workspace、构建/测试脚本和 adapter 分包有参考价值，但 `basic_agent` 是小型 Go 服务，不需要复制大型 CLI/TUI 启动面。

### 与恢复快照一致的核心

以下结构与 sourcemap 恢复项目高度对应，可能属于其复原核心；本轮只确认本地结构相似，不声称逐字符同源：

- `src/query.ts:276-415,460`：`query/queryLoop` 和循环状态。
- `src/query.ts:899-904`：模型调用及 abort signal。
- `src/query.ts:1669-1689`：Tool 执行结果归一并收集。
- `src/query.ts:2032-2056`：max turns 与下一轮消息状态。
- `src/Tool.ts:372-510`：Tool contract。
- `src/tools.ts:295-385`：deny 过滤和工具池组装。
- `src/services/tools/toolExecution.ts:366-429,657-764,842,963-1074,1257`：lookup、Schema、Hook、Permission、call、Tool Result。
- `src/utils/permissions/permissions.ts:1092-1293`：deny/ask/Tool permission/bypass 的优先级。
- `src/services/compact/compact.ts:334-411,625-769`：compaction boundary、summary、保留尾部。

### 工程化补充与可测试性

- `src/query/deps.ts:8-39` 把 `callModel`、auto-compact 等依赖放入 `QueryDeps`，`productionDeps()` 提供生产默认值。这是确定性 Fake/依赖注入测试的直接设计启发。
- `packages/@ant/model-provider/src/index.ts:1-6` 自述为 Provider abstraction；`shared/openaiConvertMessages.ts`、`shared/openaiConvertTools.ts`、`shared/openaiStreamAdapter.ts` 分离消息、Tool Schema 和流转换。
- `packages/@ant/model-provider/src/shared/__tests__/` 对消息、Tool、流和 usage adapter 做独立测试。
- `package.json:40-58` 提供 build、lint、format、test、bundle integrity、unused 和 health 脚本。
- `src/services/tools/toolHooks.ts:332-396` 明确 Hook allow 不能覆盖配置 deny/ask。

本项目采用这些目的的最小版本：Go `ModelProvider` adapter、deterministic Fake、独立 adapter tests、Hook 只能缩权。不会引入对多供应商格式的庞大兼容层。

### 不能直接采用的 Session 与扩展

`src/utils/sessionStorage.ts:208-224,402-404` 仍以 project directory + sessionId 定位本地 transcript，没有本作业需要的应用 `ownerID + threadID` 查询边界。它适合单用户本地 CLI，不可用来证明多用户 HTTP Session 安全。

README 明确列出社区扩展：

- Goal：`README.md:21`；
- Ultracode/Workflow：`README.md:23`；
- Remote Control：`README.md:26`；
- Langfuse：`README.md:27`；
- 自定义多 Provider：`README.md:31`；
- Voice/Computer Use：`README.md:32-33`。

这些功能显著扩大范围和攻击面，不属于五个 WPS 基础模块。大型 TUI、浏览器/计算机控制、远程桥接、商业遥测、自动更新、Goal/Buddy/Ultracode 都不进入基础运行链。

## 能力对比与最终选择

| 能力 | basic_agent 审计时实现 | claude-code-sourcemap | claude-code | WPS/本次要求 | 最终采用方案 |
|---|---|---|---|---|---|
| Agent Runtime | Eino ADK 单 Runner，可保留 | `queryLoop` 显式循环 | 同类循环并增加工程扩展 | ReAct、自然停止、MaxIterations | 保留单一 Eino Runtime |
| Message | Eino Message，缺 Fake 回填断言 | call ID 配对并把结果放入下一轮 | 同类协议与 adapter tests | Tool Result 必须回填 | 保留 Eino 类型，补结构化 envelope 与行为测试 |
| Model Provider | 入口构造具体 OpenAI-compatible SDK | 核心绑定产品 Provider | 社区增加多 Provider 转换包 | 本次要求统一接口和 Fake | 小型 Go adapter + deterministic Fake |
| Tool Definition | Eino ToolInfo/InferTool + 可选 Meta | 集中 Tool contract | 同类 contract | name/description/schema/result | 保留 Eino定义，风险元数据必填 |
| Tool Registry | 注册时同时包装执行，重名覆盖 | 工具数组/组装池 | workspace 工具池 | 注册、查询、模型取描述 | Registry 只定义，重名失败、稳定排序 |
| Tool Executor | wrapper 链分散且与 Registry 混合 | 主链有集中 `runToolUse` | 更完整的 Executor/Hook | 本次要求统一强制入口 | 固定流水线的唯一 Executor |
| Tool ACL | 有 `ACLInterceptor`，统一性未证实 | permission rules，不是本作业 RBAC | 同类规则系统 | 按登录角色到 Tool | 显式 Role→Tool ACL，先于 Permission |
| Permission | 没有独立 evaluator | allow/ask/deny，多层规则 | deny/ask 优先与安全检查 | 本次附加要求 | 独立三态 evaluator，未知结果 deny |
| Approval | 布尔 bypass，reject/提权缺陷 | 交互 permission，不是本作业 capability | 多 UI/Hook 路径 | 危险操作批准/拒绝并恢复 | 绑定 run/owner/tool/canonical args 的一次性 capability |
| Session | 登录 Session 较好；对话 owner 缺失 | 项目目录 + sessionId JSONL | 同类本地 transcript | user/thread 隔离 | owner-scoped Store，查询同时含 owner+thread |
| Context Builder | Handler 中混合组装 | system/user/system context 分层 | 同类并有更多附件 | system、历史、Tool、Memory | 小型 Context Builder，外部内容标为数据 |
| Context Compaction | 裁剪/摘要已有，预算边界有错 | boundary + summary + recent tail | 完整 compaction 服务与测试 | 消息/Token 裁剪 + LLM 摘要 | 保留现有 ctxmgr，修正总预算和完整组 |
| Short-term Memory | CheckpointStore 有两后端，owner/State 不完整 | transcript/sidechain | JSONL + compaction state | thread checkpoint 可续接 | 完整 `Checkpoint` + owner + State |
| Long-term Memory | userID KV Store 已分离 | 产品级 memory/attachments | 多种 Session Memory 扩展 | 跨会话偏好按用户 | 保留独立 MemoryStore，继续用户命名空间 |
| Subagent | 6 个域 Agent + 动态 Skill，权限集合不严 | 子 Agent 复用 loop，但重建工具池 | 更多 worker/workflow/swarm | supervisor 路由 2～3 个 Agent | 3 个静态 Agent，深度 1，工具为父集合子集 |
| Workflow | 有超出基础范围的动态 Skill/Agent | coordinator 等复杂路径 | Ultracode/Workflow 等社区扩展 | WPS 只要求 supervisor | 不引入通用 Workflow 引擎 |
| MCP | 经当前 Registry wrapper，仍缺统一 Executor 证明 | `mcp serve` 有独立 call 路径 | MCP client/workspace 更复杂 | 非 WPS 必做；本次要求不得旁路 | adapter 注册后只走 Executor |
| Hooks | 无通用生命周期 | Pre/Post/Permission hooks | Hook allow 不覆盖 deny | 非 WPS 必做 | 基础版不实现；未来只允许记录/缩权 |
| Storage | InMemory + SQLite，缺 migration/owner 字段 | 本地 JSONL | 本地/远程/sidechain 多存储 | Store 后端可替换 | 保留接口与两后端，SQLite owner 查询 |
| Observability | 普通日志，无统一 Tool audit | 事件/遥测丰富且产品耦合 | OTel/Langfuse 等扩展 | 本次要求安全审计 | 最小、脱敏的 AuditSink |
| Testing | 单测不少，但关键负向/E2E 缺失 | 恢复快照缺原始测试依据 | 工程含多级单测和 adapter tests | 五模块可演示；本次要求关键负向测试 | Fake Provider + fake tools + in-memory stores + SQLite 行为测试 |

## 归纳

### 应该借鉴

- 明确的 Model → Tool → Tool Result → 下一模型轮次。
- 未知 Tool、Schema 错误、权限拒绝、执行异常都生成可回填的结果。
- deny/安全检查优先于普通 allow。
- Tool contract、工具发现与执行编排分离。
- compaction boundary、摘要和近期完整消息组。
- Provider/adapter 的依赖注入与确定性测试缝。
- 子 Agent 复用 Runtime、使用独立上下文和取消信号。

### 需要简化

- 只保留 3 个静态专业子 Agent。
- Provider 只实现项目当前需要的 OpenAI-compatible adapter 与 Fake。
- Audit 只记录脱敏安全事件，不复制产品遥测。
- Context 只组合作业必需的身份边界、历史、Memory 和 Tool，不引入大量附件系统。

### 不适合本作业

- 产品提示词、品牌、OAuth、内部服务地址、商业遥测。
- 大型 TUI、Remote Control、语音、Computer Use、浏览器桥接。
- Goal、Buddy、Ultracode、Swarm、动态 Workflow。
- MCP entrypoint 直接调用 raw Tool。
- 子 Agent 根据自身 mode 重建比父级更大的工具池。
- 无应用 owner 的 JSONL Session 作为 HTTP 多用户存储。

### basic_agent 已经更贴合作业的部分

- Go + Eino 与作业选型一致，不需要复刻 TypeScript CLI。
- 已有显式 `AuthContext`、bcrypt、角色/Tool ACL 和登录 Session。
- 已把短期 CheckpointStore 与长期 MemoryStore 分成两套接口。
- 长期 Memory 已按 userID 命名空间，InMemory/SQLite adapter 已有骨架。
- Gin/SSE/Web 更适合作业现场演示。

这些是可保留的方向，不表示 owner 校验、HITL 或统一 Executor 已经通过验收。

### 文档要求但参考项目不能直接提供

- WPS 的登录用户、角色管理和前后端动态页面。
- HTTP 多用户下的 owner-scoped Session/Memory 隔离。
- 复用模块 01 身份的一次性 HITL approval capability。
- `content/error/metadata` 的作业型结构化 ToolResult。
- LangGraph、LangGraph4j、Eino 三框架对比。
- 五模块现场演示和本项目自己的验收矩阵。
