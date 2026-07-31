package agent

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"basic_agent/internal/hitl"
)

var toolNameCN = map[string]string{
	"write":              "写入文件",
	"batch_write":        "批量写入文件",
	"edit":               "编辑文件",
	"notebook_edit":      "编辑 Notebook",
	"bash":               "执行系统命令",
	"task_create":        "创建任务",
	"task_update":        "更新任务",
	"task_stop":          "停止后台任务",
	"cron_create":        "创建定时任务",
	"cron_delete":        "删除定时任务",
	"enter_worktree":     "进入 Worktree",
	"exit_worktree":      "退出 Worktree",
	"save_preference":    "保存偏好",
	"save_memory":        "保存长期记忆",
	"admin_save_memory":  "修改用户记忆",
	"delete_user":        "删除用户",
	"delete_thread":      "删除对话",
	"delete_memory":      "删除记忆",
	"delete_session":     "终止登录会话",
	batchExecuteToolName: "执行操作批次",
	planExecuteToolName:  "并行执行计划",
}

var approvalFieldLabels = map[string]string{
	"file_path":       "文件",
	"work_dir":        "工作目录",
	"command":         "命令",
	"timeout":         "超时",
	"task_id":         "任务",
	"subject":         "标题",
	"description":     "说明",
	"status":          "状态",
	"owner":           "负责人",
	"cron":            "计划",
	"prompt":          "执行内容",
	"recurring":       "重复执行",
	"id":              "标识",
	"username":        "用户",
	"reason":          "原因",
	"thread_id":       "对话",
	"target_user_id":  "目标用户",
	"key":             "键",
	"category":        "类别",
	"value":           "值",
	"name":            "名称",
	"path":            "路径",
	"action":          "操作",
	"discard_changes": "丢弃修改",
	"cell_id":         "单元格",
	"cell_type":       "类型",
	"edit_mode":       "编辑方式",
}

// formatApprovalDesc is retained for persisted/older clients. New clients use
// the structured presentation carried with the exact approval request.
func formatApprovalDesc(toolName, argumentsJSON string) string {
	return formatApprovalPresentation(toolName, argumentsJSON).PlainText()
}

// maxDiffContentBytes limits diff content to prevent oversized approval payloads.
const maxDiffContentBytes = 65536

func formatApprovalPresentation(toolName, argumentsJSON string) hitl.ApprovalPresentation {
	label := toolNameCN[toolName]
	if label == "" {
		label = toolName
	}

	if toolName == batchExecuteToolName {
		return formatBatchApproval(argumentsJSON)
	}
	if toolName == planExecuteToolName {
		return formatPlanApproval(argumentsJSON)
	}

	var args map[string]any
	if err := json.Unmarshal([]byte(argumentsJSON), &args); err != nil {
		return hitl.ApprovalPresentation{
			Title:   "请确认：" + label,
			Summary: "参数无法转换为可读摘要，请拒绝并让 Agent 重新生成操作。",
			Risk:    "无法核对准确目标时不应批准。",
		}
	}

	presentation := hitl.ApprovalPresentation{
		Title: "请确认：" + label,
		Risk:  approvalRisk(toolName),
	}

	switch toolName {
	case "write":
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Target: stringArg(args, "file_path"),
			Detail: contentSizeDetail(args, "content", "新建或覆盖"),
			Diff:   contentToDiffLines(stringArg(args, "content"), hitl.DiffLineAdded),
		}}
	case "batch_write":
		files, _ := args["files"].([]any)
		for _, rawFile := range files {
			file, _ := rawFile.(map[string]any)
			presentation.Items = append(presentation.Items, hitl.ApprovalItem{
				Action: "写入文件",
				Target: stringArg(file, "file_path"),
				Detail: contentSizeDetail(file, "content", "新建或覆盖"),
				Diff:   contentToDiffLines(stringArg(file, "content"), hitl.DiffLineAdded),
			})
		}
		presentation.Summary = fmt.Sprintf("将一次写入 %d 个文件，并自动创建所需目录。", len(presentation.Items))
	case "edit":
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Target: stringArg(args, "file_path"),
			Detail: fmt.Sprintf("精确替换文本（原 %d 字符 → 新 %d 字符）",
				runeLen(stringArg(args, "old_string")),
				runeLen(stringArg(args, "new_string"))),
			Diff: editDiffLines(stringArg(args, "old_string"), stringArg(args, "new_string")),
		}}
	case "notebook_edit":
		detail := fmt.Sprintf("单元格 %s，方式 %s",
			fallback(stringArg(args, "cell_id"), "未指定"),
			fallback(stringArg(args, "edit_mode"), "replace"))
		if source := stringArg(args, "new_source"); source != "" {
			detail += fmt.Sprintf("，新内容 %d 字符", runeLen(source))
		}
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Target: stringArg(args, "file_path"),
			Detail: detail,
			Diff:   contentToDiffLines(stringArg(args, "new_source"), hitl.DiffLineAdded),
		}}
	case "bash":
		presentation.Items = []hitl.ApprovalItem{{
			Action: "执行命令",
			Target: fallback(stringArg(args, "work_dir"), "默认工作目录"),
			Detail: shortText(stringArg(args, "command"), 240),
			Diff:   contentToDiffLines(stringArg(args, "command"), hitl.DiffLineContext),
		}}
	case "task_create":
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Target: stringArg(args, "subject"),
			Detail: shortText(stringArg(args, "description"), 160),
		}}
	case "task_update":
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Target: stringArg(args, "task_id"),
			Detail: joinReadableFields(args, "status", "subject", "owner", "add_blocked_by", "add_blocks"),
		}}
	case "task_stop":
		presentation.Items = []hitl.ApprovalItem{{Action: label, Target: stringArg(args, "task_id")}}
	case "cron_create":
		detail := "执行内容：" + shortText(stringArg(args, "prompt"), 160)
		if recurring, ok := args["recurring"].(bool); ok {
			detail += fmt.Sprintf("；重复执行：%t", recurring)
		}
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Target: stringArg(args, "cron"),
			Detail: detail,
		}}
	case "cron_delete":
		presentation.Items = []hitl.ApprovalItem{{Action: label, Target: stringArg(args, "id")}}
	case "delete_user":
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Target: stringArg(args, "username"),
			Detail: labeledValue("原因", stringArg(args, "reason")),
		}}
	case "delete_thread":
		target := stringArg(args, "thread_id")
		if target == "" {
			target = "用户 " + stringArg(args, "target_user_id") + " 的全部对话"
		}
		presentation.Items = []hitl.ApprovalItem{{Action: label, Target: target}}
	case "delete_memory":
		target := stringArg(args, "key")
		if userID := stringArg(args, "target_user_id"); userID != "" {
			target += "（用户 " + userID + "）"
		}
		presentation.Items = []hitl.ApprovalItem{{Action: label, Target: target}}
	case "delete_session":
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Target: maskIdentifier(stringArg(args, "session_id")),
		}}
	case "save_preference":
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Target: stringArg(args, "category"),
			Detail: shortText(stringArg(args, "value"), 160),
		}}
	case "save_memory", "admin_save_memory":
		target := stringArg(args, "category") + ":" + stringArg(args, "key")
		if userID := stringArg(args, "target_user_id"); userID != "" {
			target += "（用户 " + userID + "）"
		}
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Target: target,
			Detail: shortText(stringArg(args, "value"), 160),
		}}
	case "enter_worktree":
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Target: fallback(stringArg(args, "path"), stringArg(args, "name")),
		}}
	case "exit_worktree":
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Target: stringArg(args, "action"),
			Detail: joinReadableFields(args, "discard_changes"),
		}}
	default:
		presentation.Items = []hitl.ApprovalItem{{
			Action: label,
			Detail: genericReadableArgs(args),
		}}
	}

	if presentation.Summary == "" {
		presentation.Summary = "审批仅授权下方列出的准确操作和目标。"
	}
	return presentation
}

func formatBatchApproval(argumentsJSON string) hitl.ApprovalPresentation {
	var batch BatchExecuteParams
	if err := json.Unmarshal([]byte(argumentsJSON), &batch); err != nil {
		return hitl.ApprovalPresentation{
			Title:   "请确认：执行操作批次",
			Summary: "批次参数无法转换为可读摘要，请拒绝并让 Agent 重新生成。",
			Risk:    "无法核对完整操作列表时不应批准。",
		}
	}

	items := make([]hitl.ApprovalItem, 0, len(batch.Operations))
	for _, operation := range batch.Operations {
		raw, err := json.Marshal(operation.Arguments)
		if err != nil {
			continue
		}
		nested := formatApprovalPresentation(operation.ToolName, string(raw))
		if len(nested.Items) == 0 {
			items = append(items, hitl.ApprovalItem{Action: fallback(toolNameCN[operation.ToolName], operation.ToolName)})
			continue
		}
		items = append(items, nested.Items...)
	}

	return hitl.ApprovalPresentation{
		Title:   fmt.Sprintf("请确认：一次执行 %d 项操作", len(batch.Operations)),
		Summary: fmt.Sprintf("这是一份完整操作清单，共 %d 个工具调用、%d 个影响项。批准后不再逐项弹窗。", len(batch.Operations), len(items)),
		Items:   items,
		Risk:    "操作将按顺序执行；如果中途失败，之前已完成的操作不会自动回滚。",
	}
}

func approvalRisk(toolName string) string {
	switch {
	case toolName == "bash":
		return "系统命令可能修改文件、启动进程或影响系统状态。"
	case strings.HasPrefix(toolName, "delete_") || toolName == "cron_delete":
		return "删除操作可能无法恢复，请确认目标无误。"
	case toolName == "write" || toolName == "batch_write":
		return "已存在的同名文件会被覆盖。"
	case toolName == "edit" || toolName == "notebook_edit":
		return "将直接修改现有文件内容。"
	default:
		return "请核对操作目标和影响范围。"
	}
}

func genericReadableArgs(args map[string]any) string {
	keys := make([]string, 0, len(args))
	for key := range args {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		value := args[key]
		switch key {
		case "content", "old_string", "new_string", "new_source":
			parts = append(parts, fmt.Sprintf("%s：%d 字符", fallback(approvalFieldLabels[key], "内容"), runeLen(fmt.Sprint(value))))
		case "password", "token", "api_key", "session_id":
			parts = append(parts, fallback(approvalFieldLabels[key], key)+"：已隐藏")
		default:
			label := fallback(approvalFieldLabels[key], key)
			parts = append(parts, label+"："+shortText(fmt.Sprint(value), 120))
		}
	}
	return strings.Join(parts, "；")
}

func joinReadableFields(args map[string]any, keys ...string) string {
	var parts []string
	for _, key := range keys {
		value, ok := args[key]
		if !ok || fmt.Sprint(value) == "" {
			continue
		}
		parts = append(parts, fallback(approvalFieldLabels[key], key)+"："+shortText(fmt.Sprint(value), 100))
	}
	return strings.Join(parts, "；")
}

func stringArg(args map[string]any, key string) string {
	value, ok := args[key]
	if !ok || value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

func contentSizeDetail(args map[string]any, key, prefix string) string {
	return fmt.Sprintf("%s，内容 %d 字符", prefix, runeLen(stringArg(args, key)))
}

func labeledValue(label, value string) string {
	if value == "" {
		return ""
	}
	return label + "：" + shortText(value, 160)
}

func fallback(value, fallbackValue string) string {
	if strings.TrimSpace(value) == "" {
		return fallbackValue
	}
	return value
}

func runeLen(value string) int {
	return utf8.RuneCountInString(value)
}

func shortText(value string, maximum int) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\r\n", "\n"))
	value = strings.ReplaceAll(value, "\n", " ↵ ")
	runes := []rune(value)
	if len(runes) <= maximum {
		return value
	}
	return string(runes[:maximum]) + "…"
}

func maskIdentifier(value string) string {
	runes := []rune(value)
	if len(runes) <= 8 {
		return "已隐藏"
	}
	return string(runes[:4]) + "…" + string(runes[len(runes)-4:])
}

func formatPlanApproval(argumentsJSON string) hitl.ApprovalPresentation {
	var plan PlanExecuteParams
	if err := json.Unmarshal([]byte(argumentsJSON), &plan); err != nil {
		return hitl.ApprovalPresentation{
			Title:   "请确认：并行执行计划",
			Summary: "计划参数无法转换为可读摘要，请拒绝并让 Agent 重新生成。",
			Risk:    "无法核对完整操作列表时不应批准。",
		}
	}

	items := make([]hitl.ApprovalItem, 0, len(plan.Steps))
	for _, step := range plan.Steps {
		raw, err := json.Marshal(step.Arguments)
		if err != nil {
			continue
		}
		nested := formatApprovalPresentation(step.ToolName, string(raw))
		depDesc := ""
		if len(step.DependsOn) > 0 {
			depDesc = fmt.Sprintf("（依赖：%s）", strings.Join(step.DependsOn, "、"))
		}
		if len(nested.Items) == 0 {
			items = append(items, hitl.ApprovalItem{
				Action: fallback(toolNameCN[step.ToolName], step.ToolName),
				Detail: depDesc,
			})
			continue
		}
		for _, item := range nested.Items {
			if depDesc != "" {
				item.Detail += depDesc
			}
			items = append(items, item)
		}
	}

	return hitl.ApprovalPresentation{
		Title:   fmt.Sprintf("请确认：并行执行计划（%d 步骤）", len(plan.Steps)),
		Summary: fmt.Sprintf("共 %d 个步骤，无依赖步骤将并行执行，有依赖步骤按顺序执行。批准后不再逐项弹窗。", len(plan.Steps)),
		Items:   items,
		Risk:    "并行操作可能同时修改多个目标；如果中途失败，之前已完成的操作不会自动回滚。",
	}
}

// contentToDiffLines splits content into DiffLine entries of the given type.
// Returns nil if content is empty or exceeds maxDiffContentBytes.
func contentToDiffLines(content string, lineType hitl.DiffLineType) []hitl.DiffLine {
	if content == "" || len(content) > maxDiffContentBytes {
		return nil
	}
	lines := strings.Split(strings.TrimRight(content, "\n"), "\n")
	diff := make([]hitl.DiffLine, 0, len(lines))
	lineNum := 0
	for _, line := range lines {
		lineNum++
		switch lineType {
		case hitl.DiffLineAdded:
			diff = append(diff, hitl.DiffLine{Type: lineType, Content: line, NewLine: lineNum})
		case hitl.DiffLineRemoved:
			diff = append(diff, hitl.DiffLine{Type: lineType, Content: line, OldLine: lineNum})
		case hitl.DiffLineContext:
			diff = append(diff, hitl.DiffLine{Type: lineType, Content: line})
		}
	}
	return diff
}

// editDiffLines produces removed lines from oldStr followed by added lines from newStr.
func editDiffLines(oldStr, newStr string) []hitl.DiffLine {
	if len(oldStr) > maxDiffContentBytes || len(newStr) > maxDiffContentBytes {
		return nil
	}
	var diff []hitl.DiffLine
	if oldStr != "" {
		lines := strings.Split(strings.TrimRight(oldStr, "\n"), "\n")
		for i, line := range lines {
			diff = append(diff, hitl.DiffLine{Type: hitl.DiffLineRemoved, Content: line, OldLine: i + 1})
		}
	}
	if newStr != "" {
		lines := strings.Split(strings.TrimRight(newStr, "\n"), "\n")
		for i, line := range lines {
			diff = append(diff, hitl.DiffLine{Type: hitl.DiffLineAdded, Content: line, NewLine: i + 1})
		}
	}
	if len(diff) == 0 {
		return nil
	}
	return diff
}
