# 参考项目静态研究

## 范围与证据边界

参考目录：

- `D:\VSCodeProjects\claude-code-sourcemap`
- `D:\VSCodeProjects\claude-code`

研究只允许目录浏览、文本搜索和源码阅读。禁止安装依赖、构建、运行测试、启动 CLI/MCP 或修改文件。

来源性质：

- `claude-code-sourcemap` 是从已打包 sourcemap 的 `sourcesContent` 恢复的数据集，不是上游完整 monorepo。
- `claude-code` 自述为 reverse-engineered CLI，并包含社区扩展，不能称为官方原始源码。

以下内容只提炼架构目的和失败模式，不复制源码、系统提示词、产品文案、认证、服务地址或遥测。

## 可借鉴的设计目的

### Agent Loop

两个快照均能看到类似主链：

```text
model
  -> collect tool_use
  -> execute tools
  -> normalize tool_result
  -> append assistant + tool results
  -> next model turn
  -> final / max-turn / error / cancel
```

对本项目的启发：

- Tool Result 必须在下一模型轮次前回填；
- ToolCallID 必须稳定配对；
- 未知 Tool、参数错误、权限拒绝和取消也要形成结果；
- 不需要复制其 TypeScript Loop，继续复用 Eino ADK。

### Tool 定义与执行

参考快照把 Tool contract、工具池和执行编排分开。中央执行路径通常包含：

```text
lookup
  -> schema/custom validation
  -> hooks/permission
  -> raw call
  -> normalize
  -> post event
```

本项目采用更小的：

```text
ToolRegistry + ToolExecutor
```

Registry 只存定义，Executor 固定执行 Schema、ACL、Permission、Approval、timeout、ToolResult 和 audit。

### Permission 优先级

可借鉴：

- deny 和显式 ask 不能被普通 allow 覆盖；
- bypass mode 不能覆盖强制安全规则；
- Hook allow 不能覆盖 ACL/Permission deny。

未设置显式 `ApprovalMode` 时，本项目采用 `deny > HITLRequired/ask > explicit allow > default deny` 的默认优先级；显式模式仍在 Tool ACL 之后生效。

### Provider 与 Fake

参考工程通过依赖对象或 Provider package 分离模型调用、消息转换、Tool Schema 和流转换。

本项目对应实现：

- `internal/modelprovider/openai.go`
- `internal/modelprovider/eino.go`
- `internal/modelprovider/eino_conversion.go`
- `internal/modelprovider/fake.go`

目标是让 ReAct、摘要、错误和取消测试不依赖真实 API Key。

### Context Compaction

可借鉴：

- 摘要旧消息；
- 记录 compaction boundary；
- 保留近期完整消息组；
- Tool Call/Result 不拆散；
- 取消时补齐缺失结果。

本项目将摘要/裁剪作为模型输入阶段的 Context 管理；持久化层保存可恢复的会话状态和明确的 compaction boundary。

### Subagent

可借鉴：

- 子 Agent 复用同一个 Runtime；
- 子 Agent 有独立任务上下文；
- cancel/deadline 传播。

不可借鉴：

- 子 Agent 根据自身 mode 重建比父级更大的工具池；
- 动态递归 spawn；
- 不受父权限限制的 worker。

本项目要求 `child tools ⊆ parent allowed tools`，基础链固定使用 explorer、planner、implementation、reviewer、research 五个专业子 Agent。

## 明确拒绝的参考路径

### MCP 旁路

参考快照存在不同于中央 Tool Executor 的 MCP entrypoint。这类入口可能缺少中央 Schema、Permission、Hook 或 ToolResult 处理。

本项目规则：

```text
MCP client -> raw adapter -> Registry -> Executor
```

MCP 不得直接调用 raw Tool。

### 本地 CLI Session

参考工程的 transcript 通常以 project directory + sessionID 定位，适合单用户本地 CLI，不能作为多用户 HTTP owner 授权模型。

本项目必须使用：

```text
ownerID + threadID
```

并将 owner 放入 Store 查询条件。

### 产品能力

不进入 WPS 基础链：

- OAuth/产品登录；
- 商业遥测；
- 更新机制；
- 大型 TUI；
- Remote Control；
- Voice/Computer Use；
- Goal/Buddy/Ultracode/Swarm；
- 私有系统提示词和服务协议。

## basic_agent 目标设计映射

| 能力 | 目标设计 | 参考启发 |
|---|---|---|
| Runtime | 单一 Eino ADK Runtime | 结果回填和明确停止 |
| Provider | OpenAI Adapter + deterministic Fake | 依赖注入与转换测试 |
| Registry | 独立 Tool 定义层 | 集中 Tool contract |
| Executor | 固定安全流水线 | 中央执行和阶段短路 |
| ToolResult | 结构化 content/error/metadata | 所有结果进入下一模型轮次 |
| Session | ownerID + threadID Store | 不采用本地 JSONL 作为 HTTP 授权 |
| Context | trim + summary + boundary | 摘要旧消息并保留近期完整组 |
| Subagent | 5 个静态专业 Agent | 复用 Runtime 和独立上下文 |
| MCP | raw Adapter -> Registry -> Executor | 禁止独立执行入口 |
| Audit | 脱敏安全事件 | 统一阶段事件 |

## 洁净室规则

正确流程：

```text
静态阅读
  -> 记录来源性质
  -> 提炼设计目的
  -> 结合 WPS 重新定义接口
  -> 在 basic_agent 独立实现
  -> 用本项目测试证明
```

禁止：

- 大段复制代码；
- 改名后声称自研；
- 复制系统 Prompt、品牌、认证或遥测；
- 把 reverse-engineered/sourcemap 内容称为官方完整源码；
- 把参考项目行为当作本项目已通过的测试证据。

## 结论

参考项目最有价值的是 Tool 执行顺序、消息配对、Provider 测试缝和 compaction 边界。WPS 的登录用户、Web RBAC、owner 隔离、审批身份和 2～3 Supervisor 子 Agent仍必须由本项目独立实现和验收。
