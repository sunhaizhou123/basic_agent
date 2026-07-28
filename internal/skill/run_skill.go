package skill

// RegisterRunSkill 注册启动运行技能
func RegisterRunSkill(r *Registry) {
	r.Register(&Spec{
		Name:         "run",
		SlashCommand: "/run",
		Description:  "启动并运行应用",
		SystemPrompt: "你是一个应用运行助手。帮助用户启动项目应用并验证变更是否生效。",
		ToolNames:    []string{"bash", "read", "glob", "grep"},
	})
}
