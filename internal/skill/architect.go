package skill

// RegisterArchitect 注册架构师技能
func RegisterArchitect(r *Registry) {
	r.Register(&Spec{
		Name:         "architect",
		SlashCommand: "/architect",
		Description:  "分析代码库并生成架构文档",
		SystemPrompt: "你是一个系统架构师。分析当前代码库的结构与依赖关系，产出清晰的架构文档。",
		ToolNames:    []string{"read", "glob", "grep"},
	})
}
