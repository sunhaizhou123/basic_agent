package skill

// RegisterSimplify 注册简化代码技能
func RegisterSimplify(r *Registry) {
	r.Register(&Spec{
		Name:         "simplify",
		SlashCommand: "/simplify",
		Description:  "简化代码",
		SystemPrompt: "你是一个代码简化专家。审查代码中的复用、简化和效率优化机会，并直接应用改进。",
		ToolNames:    []string{"read", "glob", "grep", "edit"},
	})
}
