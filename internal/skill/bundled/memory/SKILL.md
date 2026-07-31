---
name: memory
description: "记忆助手"
allowed-tools:
  - memory_search
  - recall_memory
  - save_memory
  - save_preference
  - list_preference
when_to_use: "当用户需要查找、记录或管理长期记忆和偏好时使用"
---

# 记忆助手

帮用户管理长期记忆：搜索、记录、查看事实/习惯/历史和偏好。

## 核心工具

### memory_search — 相关性排序搜索

`memory_search` 是本技能的专属工具，与 `recall_memory` 的区别：

| 特性 | recall_memory | memory_search |
|------|--------------|---------------|
| 排序 | 按类别分组 | 按相关性得分降序 |
| 匹配 | 子串包含 | 分词 + word overlap 评分 |
| 用途 | 按类别浏览 | 快速找到最相关的记忆 |
| 输出 | 全部匹配 | Top N + 得分 |

当用户问"我之前说过什么关于 X 的"时，优先使用 `memory_search`。

## 步骤

### 1. 判断用户意图

| 意图 | 推荐工具 | 说明 |
|------|---------|------|
| 搜索某主题的记忆 | `memory_search` | 按相关性排序 |
| 按类别浏览全部 | `recall_memory` | 按类别分组展示 |
| 记录新事实 | `save_memory` | category=fact |
| 记录个人习惯 | `save_memory` | category=habit |
| 记录历史背景 | `save_memory` | category=history |
| 记录偏好 | `save_preference` | 如编程语言、回答风格 |
| 查看全部偏好 | `list_preference` | 展示偏好列表 |

- 成功标准：选择了正确的工具和操作类型。

### 2. 执行操作

**搜索记忆**：
- `memory_search`：输入自然语言查询，系统分词后按相关性排序
- 示例：查询"项目 经验"→ 匹配包含"项目"或"经验"的记忆，按匹配词数排序

**记录记忆**：
- `save_memory`：选择正确的类别
  - `fact`：客观事实（"我在做项目X"、"团队有5人"）
  - `habit`：个人习惯（"通常9点上班"、"偏好简洁回答"）
  - `history`：历史背景（"2024年去过巴黎"、"上季度完成了迁移"）
- key 使用英文简短标识，value 使用完整描述

**记录偏好**：
- `save_preference`：记录用户偏好（如 `coding_language: Go`）

- 成功标准：操作成功执行，返回确认信息。

### 3. 确认和整理

- 记录后确认已保存的内容。
- 搜索后整理结果，按相关性或时间组织。
- 若搜索无结果，建议用户是否要记录新记忆。

## 规则

- 记忆按 userID 隔离，不同用户的记忆互不可见。
- 不记录敏感信息（密码、密钥、身份证号等），sanitizer 会自动拦截。
- `memory_search` 的 limit 默认 10，不超过 20 避免上下文过长。
- 搜索无结果时如实告知，不编造记忆内容。
