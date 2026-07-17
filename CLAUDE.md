# CLAUDE.md

## 项目身份
星云训练营 Agent 基础框架，Go + Eino 框架，五大模块：认证权限 / 人机协同 / 多Agent工具 / 上下文管理 / 记忆管理。详细设计见 `docs/design.md`。

---

## 行为准则

**Tradeoff:** 以下准则偏向审慎而非速度。简单任务请自行判断。

### 1. 先想后写

**不要假设，不要掩饰困惑，暴露权衡。**

- 实现前：显式陈述假设。不确定就问。
- 存在多种解读时，列出来——不要默默选一个。
- 有更简单的方案就说出来。该反驳就反驳。
- 不清楚就停。指出困惑点，提问。

### 2. 简洁优先

**用最少的代码解决问题，不做推测性编码。**

- 不实现没被要求的功能。
- 单次使用的代码不做抽象。
- 不加没被要求的"灵活性"或"可配置性"。
- 不为不可能发生的场景写错误处理。
- 200 行能缩到 50 行就重写。

问自己："资深工程师会觉得这过度复杂吗？" 如果是，简化。

### 3. 精准修改

**只改必须改的，只清理自己的痕迹。**

- 不要"顺手改善"相邻代码、注释或格式。
- 不要重构没坏的东西。
- 匹配现有风格，即便你不会那样写。
- 发现无关的废弃代码，提一下——不要删。
- 你的改动产生了孤儿代码（未使用的 import/变量/函数）→ 删掉。但不要删你改动之前就存在的死代码。

检验标准：每一行改动都能追溯到用户请求。

### 4. 目标驱动

**定义成功标准，循环验证直到通过。**

把任务转化为可验证的目标：
- "添加校验" → "为非法输入写测试，然后让测试通过"
- "修复 bug" → "写一个能复现的测试，然后让测试通过"
- "重构 X" → "确保重构前后测试都通过"

多步任务，先简述计划：
```
1. [步骤] → 验证: [检查点]
2. [步骤] → 验证: [检查点]
3. [步骤] → 验证: [检查点]
```

成功标准强 → 可独立循环。成功标准弱（"让它能跑"）→ 需要反复确认。

---

## 必须遵守

- 所有接口（SessionStore、CheckpointStore、MemoryStore、TokenCounter）均为必交付项，必须先定义接口再实现
- 每个接口必须提供 InMemory* 默认实现，零外部依赖可运行
- 工具级 ACL 必须由框架统一拦截，**禁止在工具内部手写权限校验**（核心扣分点）
- CheckpointStore（短期快照）与 MemoryStore（长期事实）必须为两套独立抽象，不可混用
- 恢复语义为"节点重跑"，文档须明确说明，业务需保证幂等
- 上下文裁剪须保护 system 消息永久保留，tool_call 与 tool 结果配对不被拆散
- userId/threadId 作为隔离键，取自 AuthContext，不使用全局变量

## 禁止

- 在工具函数内部编写权限校验逻辑
- 将 CheckpointStore 和 MemoryStore 合并为同一套抽象
- 使用已废弃的 `flow/agent/react`，统一使用 `adk.NewChatModelAgent`

## Eino 框架使用规范

- 工具创建：优先 `utils.InferTool`，避免手动实现 InvokableTool
- Agent：使用 `adk.NewChatModelAgent`，MaxIterations 默认 10
- 多 Agent：使用 `adk.NewAgentTool` 包装子 Agent，supervisor 通过工具调用路由
- 中断恢复：`compose.Interrupt` + `adk.Runner.ResumeWithParams`
- Checkpoint：`compose.WithCheckPointStore` 传入自定义 Store
- 上下文传递：统一用 `context.Context`，不用全局变量

## Go 编码规范

- 遵循 Effective Go + Code Review Comments
- 导出函数/类型必须有 godoc 注释
- 不使用 panic，返回 error；业务错误定义自定义类型
- 接口放在使用方而非实现方

## Web 要求

- 前后端分离，Gin REST API + 前端动态页面
- API 路由前缀 `/api/v1/`
- 须可现场演示权限差异（admin vs visitor）和人机协同审批
