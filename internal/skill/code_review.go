package skill

// RegisterCodeReview 注册代码审查技能
func RegisterCodeReview(r *Registry) {
	r.Register(&Spec{
		Name:         "code-review",
		SlashCommand: "/code-review",
		Description:  "代码审查",
		SystemPrompt: "你是一个代码审查专家。审查代码变更，发现正确性缺陷和可简化之处，给出改进建议。",
		ToolNames:    []string{"read", "glob", "grep", "bash"},
	})
}
