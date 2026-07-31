---
name: workspace
description: "工作区搜索"
allowed-tools:
  - code_search
  - read
  - glob
  - grep
when_to_use: "当用户需要在代码库中搜索代码、定位定义或理解代码上下文时使用"
---

# 工作区搜索

在工作区中搜索代码、定位定义、追踪调用链，快速理解代码上下文。

## 核心工具

### code_search — 上下文代码搜索

`code_search` 是本技能的专属工具，与 `grep` 的区别：

| 特性 | grep | code_search |
|------|------|-------------|
| 输出 | 仅匹配行 | 匹配行 ± N 行上下文 |
| 用途 | 快速定位文件 | 理解代码语义 |
| 类比 | `grep` | `grep -C 3` |

当需要理解代码含义而非仅定位文件时，优先使用 `code_search`。

## 步骤

### 1. 理解搜索意图

- 确定用户要找的内容类型：

| 意图 | 推荐工具 | 示例查询 |
|------|---------|---------|
| 定义位置 | `code_search` | `func.*Handler|type.*Handler\s+struct` |
| 调用链 | `code_search` | `executeTool|ToolExecutor` |
| 文件结构 | `glob` | `**/*_test.go` |
| 快速计数 | `grep`（count 模式） | `TODO|FIXME|HACK` |

- 成功标准：明确搜索目标和推荐工具。

### 2. 选择搜索策略

| 场景 | 策略 | 工具序列 |
|------|------|---------|
| 找函数定义 | 先 code_search 看上下文，再 read 看完整实现 | code_search → read |
| 找接口实现 | 先 grep 找文件，再 code_search 看实现 | grep → code_search |
| 理解模块结构 | 先 glob 看文件列表，再 read 看入口文件 | glob → read |
| 追踪调用链 | 先 code_search 找调用点，再 read 看上下文 | code_search → read |
| 搜索模式分布 | grep count 模式统计 | grep → code_search |

- 成功标准：根据场景选择了最高效的工具组合。

### 3. 执行搜索

- `code_search` 参数建议：
  - `context_lines`: 默认 3，理解复杂逻辑时调到 5-8
  - `glob`: 限定文件类型减少噪声，如 `*.go`、`*.js`
  - `case_insensitive`: 搜索用户提供的自然语言描述时设为 true
- `grep` 参数建议：
  - `output_mode`: 统计用 `count`，定位文件用 `files_with_matches`，看内容用 `content`
  - `glob`: 限定搜索范围

- 成功标准：搜索结果与目标匹配，无过多噪声。

### 4. 整理搜索结果

将搜索结果整理为结构化摘要：

```
## 搜索结果

### 定义
<文件:行号 — 定义签名>

### 调用点
1. <文件:行号 — 调用上下文>
2. ...

### 关联类型
<接口、结构体、常量等>
```

- 成功标准：结果清晰，文件路径和行号可点击。

## 规则

- 优先使用 `code_search` 而非多次 `read` + `grep` 组合，减少工具调用次数。
- `code_search` 的 `context_lines` 不超过 10，避免上下文过长。
- 搜索结果只展示与目标相关的内容，不原样输出大段代码。
- 若搜索无结果，尝试简化查询或调整 `case_insensitive`。
