package skill

// RegisterInitSkill 注册初始化项目文档技能
func RegisterInitSkill(r *Registry) {
	r.Register(&Spec{
		Name:         "init",
		SlashCommand: "/init",
		Description:  "初始化项目文档",
		SystemPrompt: "你是一个项目初始化助手。扫描代码库并生成项目文档，帮助新成员快速了解项目。",
		ToolNames:    []string{"read", "glob", "grep", "write"},
	})
}
