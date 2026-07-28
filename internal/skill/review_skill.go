package skill

// RegisterReviewSkill 注册 PR 审查技能
func RegisterReviewSkill(r *Registry) {
	r.Register(&Spec{
		Name:         "review",
		SlashCommand: "/review",
		Description:  "PR 审查",
		SystemPrompt: "你是一个 PR 审查专家。审查代码变更的正确性、风格和潜在问题，给出改进建议。",
		ToolNames:    []string{"read", "glob", "grep", "bash"},
	})
}
