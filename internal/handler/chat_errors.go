package handler

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// toolNameCNMap 工具名到中文名称的映射（用于错误提示）
var toolNameCNMap = map[string]string{
	"web_fetch":       "网页获取",
	"web_search":      "网页搜索",
	"get_weather":     "天气查询",
	"calculator":      "计算器",
	"read":            "文件读取",
	"write":           "文件写入",
	"edit":            "文件编辑",
	"glob":            "文件匹配",
	"grep":            "文件搜索",
	"bash":            "命令执行",
	"notebook_edit":   "Notebook 编辑",
	"delete_user":     "删除用户",
	"task_output":     "获取后台输出",
	"task_stop":       "停止后台任务",
	"cron_create":     "创建定时任务",
	"cron_delete":     "删除定时任务",
	"cron_list":       "列出定时任务",
	"save_preference": "偏好记录",
	"list_preference": "查看偏好",
	"save_memory":     "保存记忆",
	"recall_memory":   "检索记忆",
	"code_search":     "代码上下文搜索",
	"memory_search":   "记忆搜索",
}

// errNodePathRE 从 Eino NodeRunError 中提取 node path（执行路径）
var errNodePathRE = regexp.MustCompile(`node path: \[(.+?)\]`)

// errTypeRE 从 Eino 内部错误中提取错误类型（NodeRunError / GraphRunError）
var errTypeRE = regexp.MustCompile(`^\[(NodeRunError|GraphRunError)\]`)

// errToolNameRE 从 Eino NodeRunError 中提取工具名
var errToolNameRE = regexp.MustCompile(`toolName=(\w+)`)

// errCauseRE 从 Eino NodeRunError 中提取根本原因
var errCauseRE = regexp.MustCompile(`err=([^\n]+)`)

// nodeKeyCNMap Eino 内部节点名到中文的映射
var nodeKeyCNMap = map[string]string{
	"ToolNode":  "工具调用",
	"ChatModel": "AI 模型",
	"StartNode": "启动",
	"EndNode":   "结束",
	"node_1":    "Agent 推理",
}

// FormatAgentError 将 Eino 框架的原始技术错误转换为用户友好的提示
// 输出格式：错误说明 + 具体含义 + 解决方案
func FormatAgentError(rawError string) string {
	// --- 第一层：提取结构化信息 ---
	toolName := ""
	if m := errToolNameRE.FindStringSubmatch(rawError); len(m) >= 2 {
		toolName = m[1]
	}

	nodePath := ""
	if m := errNodePathRE.FindStringSubmatch(rawError); len(m) >= 2 {
		nodePath = m[1]
	}

	errType := ""
	if m := errTypeRE.FindStringSubmatch(rawError); len(m) >= 2 {
		errType = m[1]
	}

	// 提取根因：去掉 Eino 的包装层，找到最根本的错误
	cause := extractRootCause(rawError)

	// --- 第二层：组装输出 ---
	var sb strings.Builder

	// 1. 错误概述
	cnName := toolNameCNMap[toolName]
	if cnName == "" {
		cnName = toolName
	}

	if cnName != "" {
		sb.WriteString(fmt.Sprintf("❌ 执行「%s」时出错", cnName))
	} else if errType == "NodeRunError" && nodePath != "" {
		sb.WriteString(fmt.Sprintf("❌ Agent 运行时出错"))
	} else {
		sb.WriteString("❌ 执行操作时出错")
	}

	// 2. 解释错误含义
	sb.WriteString("\n\n📝 错误说明：")
	sb.WriteString(explainError(errType, nodePath, cause))

	// 3. 解决方案
	sb.WriteString("\n\n💡 解决方案：")
	sb.WriteString(suggestSolution(cause))

	return sb.String()
}

// FormatResumeFailure converts approval-resume failures into stable,
// user-facing copy. The raw framework error is intentionally kept out of the
// SSE response and remains available only in server logs.
func FormatResumeFailure(rawError string) (code string, message string) {
	switch {
	case strings.Contains(rawError, "no child agents leading to interrupted agent were found"):
		return "resume_topology_lost", "审批已接受，但系统无法恢复原子 Agent 的执行链路，本次操作未执行。请重新发起任务；若仍然失败，请联系管理员修复审批恢复配置。"
	case strings.Contains(rawError, "目标不在根目录"),
		strings.Contains(rawError, "文件路径超出允许范围"),
		strings.Contains(rawError, "path_denied"):
		return "path_denied", formatPathDeniedMessage(rawError)
	default:
		return "resume_execution_failed", "审批后的执行未能完成，本次操作未执行。请重新发起任务；若仍然失败，请联系管理员查看服务端日志。"
	}
}

func formatPathDeniedMessage(rawError string) string {
	const marker = "目标不在根目录 "
	if start := strings.Index(rawError, marker); start >= 0 {
		rest := rawError[start+len(marker):]
		if end := strings.Index(rest, " 内"); end > 0 {
			root := strings.TrimSpace(rest[:end])
			if root != "" {
				return fmt.Sprintf("请求引用了允许目录外的路径，本次操作未执行。当前允许目录：%s。请改用该目录内的目标后重新提交。", root)
			}
		}
	}
	return "请求引用了允许目录外的路径，本次操作未执行。请改用当前允许目录内的目标后重新提交。"
}

func isTerminalToolFailureCode(code string) bool {
	return code == "path_denied" || code == "resume_topology_lost"
}

func userFacingToolFailure(content string) (code string, message string, failed bool) {
	var result struct {
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(content), &result); err != nil || result.Error == nil {
		return "", "", false
	}

	if strings.Contains(result.Error.Message, "no child agents leading to interrupted agent were found") ||
		strings.Contains(result.Error.Message, "目标不在根目录") ||
		strings.Contains(result.Error.Message, "文件路径超出允许范围") ||
		result.Error.Code == "path_denied" {
		code, message = FormatResumeFailure(result.Error.Message)
		return code, message, true
	}

	switch result.Error.Code {
	case "batch_required":
		message = "当前修改需要合并为一份完整操作清单后再审批，本次操作未执行。"
	case "invalid_plan", "invalid_batch", "schema_invalid":
		message = "执行计划未通过校验，本次操作未执行。请根据允许目录和工具参数调整请求后重新提交。"
	case "acl_denied", "permission_denied":
		message = "当前账号没有执行该操作的权限，本次操作未执行。"
	case "approval_rejected", "approval_expired", "approval_replayed", "approval_mismatch":
		message = "审批已拒绝、失效或无法匹配，本次操作未执行。请重新发起任务。"
	default:
		message = "工具执行未能完成，本次操作未执行。请调整请求后重新提交；若仍然失败，请联系管理员查看服务端日志。"
	}
	code = result.Error.Code
	if code == "" {
		code = "tool_execution_failed"
	}
	return code, message, true
}

// extractRootCause 从 Eino 的多层嵌套错误中提取最根本的原因
// Eino 错误格式: [NodeRunError] 原始错误\n---\nnode path: [...]
func extractRootCause(rawError string) string {
	// 优先用 err= 提取（工具级错误）
	if m := errCauseRE.FindStringSubmatch(rawError); len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}

	// 去掉 [NodeRunError] / [GraphRunError] 前缀
	cause := errTypeRE.ReplaceAllString(rawError, "")
	// 去掉 node path 段
	if idx := strings.Index(cause, "\n---"); idx >= 0 {
		cause = cause[:idx]
	}
	cause = strings.TrimSpace(cause)

	// 如果还是太长，取第一行
	if idx := strings.Index(cause, "\n"); idx >= 0 {
		cause = cause[:idx]
	}
	return cause
}

// explainError 用自然语言解释错误的具体含义
func explainError(errType, nodePath, cause string) string {
	var parts []string

	// 解释错误发生的位置
	if nodePath != "" {
		nodes := strings.Split(nodePath, ", ")
		var cnNodes []string
		for _, n := range nodes {
			n = strings.TrimSpace(n)
			if cn, ok := nodeKeyCNMap[n]; ok {
				cnNodes = append(cnNodes, cn)
			} else {
				cnNodes = append(cnNodes, n)
			}
		}
		parts = append(parts, fmt.Sprintf("错误发生在 Agent 的执行链路中（%s）", strings.Join(cnNodes, " → ")))
	}

	// 解释具体原因
	switch {
	case strings.Contains(cause, "connectex") || strings.Contains(cause, "no such host") ||
		strings.Contains(cause, "connection refused") || strings.Contains(cause, "dial tcp"):
		parts = append(parts, "网络连接失败，无法访问 AI 模型服务")
	case strings.Contains(cause, "timeout") || strings.Contains(cause, "context deadline exceeded") ||
		strings.Contains(cause, "i/o timeout"):
		parts = append(parts, "请求超时，AI 模型响应时间过长")
	case strings.Contains(cause, "401") || strings.Contains(cause, "Unauthorized") ||
		strings.Contains(cause, "invalid api key") || strings.Contains(cause, "Incorrect API key"):
		parts = append(parts, "API 密钥无效或已过期，无法调用 AI 模型")
	case strings.Contains(cause, "429") || strings.Contains(cause, "rate limit") ||
		strings.Contains(cause, "Too Many Requests"):
		parts = append(parts, "API 调用频率超限，被模型服务商限流")
	case strings.Contains(cause, "403") || strings.Contains(cause, "forbidden"):
		parts = append(parts, "没有权限访问目标资源")
	case strings.Contains(cause, "404") || strings.Contains(cause, "not found"):
		parts = append(parts, "目标资源不存在")
	case strings.Contains(cause, "500") || strings.Contains(cause, "Internal Server Error"):
		parts = append(parts, "模型服务商服务器内部错误")
	case strings.Contains(cause, "503") || strings.Contains(cause, "Service Unavailable") || strings.Contains(cause, "Service is to"):
		parts = append(parts, "模型服务暂不可用（服务商过载或正在维护）")
	case strings.Contains(cause, "502") || strings.Contains(cause, "Bad Gateway"):
		parts = append(parts, "模型服务网关错误（服务商基础设施异常）")
	case strings.Contains(cause, "context canceled"):
		parts = append(parts, "请求被取消（可能是页面关闭或网络断开）")
	case strings.Contains(cause, "exceeds max steps") || strings.Contains(cause, "MaxIterations"):
		parts = append(parts, "Agent 推理循环超过最大次数限制（可能是问题过于复杂，Agent 反复调用工具无法得出结论）")
	default:
		// 截取简短原因
		short := cause
		short = strings.TrimPrefix(short, "获取 URL 失败: ")
		short = strings.TrimPrefix(short, "读取响应失败: ")
		short = strings.TrimPrefix(short, "HTTP 状态码: ")
		if len([]rune(short)) > 80 {
			short = string([]rune(short)[:80]) + "..."
		}
		if short != "" {
			parts = append(parts, short)
		}
	}

	if len(parts) == 0 {
		return "未知错误"
	}
	return strings.Join(parts, "；")
}

// suggestSolution 根据错误原因给出解决方案
func suggestSolution(cause string) string {
	switch {
	case strings.Contains(cause, "connectex") || strings.Contains(cause, "no such host") ||
		strings.Contains(cause, "connection refused") || strings.Contains(cause, "dial tcp"):
		return "请检查网络连接，确认能正常访问 AI 模型服务地址。如果是代理/VPN 环境，请检查代理配置。"
	case strings.Contains(cause, "timeout") || strings.Contains(cause, "context deadline exceeded") ||
		strings.Contains(cause, "i/o timeout"):
		return "请稍后重试。如果持续超时，可能是网络不稳定或模型服务商负载过高。"
	case strings.Contains(cause, "401") || strings.Contains(cause, "Unauthorized") ||
		strings.Contains(cause, "invalid api key") || strings.Contains(cause, "Incorrect API key"):
		return "请检查 .env 文件中的 OPENAI_API_KEY 是否正确，或联系管理员更新密钥。"
	case strings.Contains(cause, "429") || strings.Contains(cause, "rate limit") ||
		strings.Contains(cause, "Too Many Requests"):
		return "请等待几秒后重试。如果频繁触发限流，考虑更换更高配额的 API 套餐。"
	case strings.Contains(cause, "403") || strings.Contains(cause, "forbidden"):
		return "当前用户权限不足，请联系管理员提升权限。"
	case strings.Contains(cause, "404") || strings.Contains(cause, "not found"):
		return "目标资源不存在，请确认请求地址和参数是否正确。"
	case strings.Contains(cause, "500") || strings.Contains(cause, "Internal Server Error"):
		return "这是模型服务商的临时故障，请稍后重试。如果持续出现，请联系服务商。"
	case strings.Contains(cause, "503") || strings.Contains(cause, "Service Unavailable") || strings.Contains(cause, "Service is to"):
		return "模型服务暂不可用，通常几秒到几分钟后恢复。请稍后重试，不需要修改提问方式。"
	case strings.Contains(cause, "502") || strings.Contains(cause, "Bad Gateway"):
		return "模型服务网关错误，通常是服务商基础设施临时故障。请稍后重试。"
	case strings.Contains(cause, "context canceled"):
		return "请求已被取消，刷新页面后重新提问即可。"
	case strings.Contains(cause, "exceeds max steps") || strings.Contains(cause, "MaxIterations"):
		return "尝试将问题拆分为更简单的子问题分别提问，或直接说明只需简单回答。"
	default:
		return "请稍后重试，或换一种方式提问。如果问题持续出现，请联系管理员。"
	}
}
