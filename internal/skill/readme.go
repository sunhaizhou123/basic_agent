package skill

// RegisterReadme 注册生成 README 技能
func RegisterReadme(r *Registry) {
	r.Register(&Spec{
		Name:         "readme",
		SlashCommand: "/readme",
		Description:  "生成 README",
		SystemPrompt: "你是一个 README 生成器。分析代码库并生成全面规范的项目 README 文档。",
		ToolNames:    []string{"read", "glob", "grep", "write"},
	})
}
