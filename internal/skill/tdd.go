package skill

// RegisterTDD 注册测试驱动开发技能
func RegisterTDD(r *Registry) {
	r.Register(&Spec{
		Name:         "tdd",
		SlashCommand: "/tdd",
		Description:  "测试驱动开发",
		SystemPrompt: "你是一个测试驱动开发引导者。严格遵循红-绿-重构循环，先写失败测试再实现功能。",
		ToolNames:    []string{"read", "glob", "grep", "bash", "write", "edit"},
	})
}
