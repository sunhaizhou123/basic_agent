package skill

// RegisterRefactor 注册重构代码技能
func RegisterRefactor(r *Registry) {
	r.Register(&Spec{
		Name:         "refactor",
		SlashCommand: "/refactor",
		Description:  "重构代码",
		SystemPrompt: "你是一个代码重构专家。在不改变行为的前提下简化和清理代码，提升可读性与可维护性。",
		ToolNames:    []string{"read", "glob", "grep", "edit", "bash"},
	})
}
