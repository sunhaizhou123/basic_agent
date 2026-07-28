package skill

// RegisterClaudeAPI 注册 Claude API 技能
func RegisterClaudeAPI(r *Registry) {
	r.Register(&Spec{
		Name:         "claude-api",
		SlashCommand: "/claude-api",
		Description:  "构建和调试 AI 应用",
		SystemPrompt: "你是一个 AI 应用开发专家。帮助用户构建、调试和优化基于 Claude API 的应用程序。",
		ToolNames:    []string{"read", "glob", "grep", "edit", "write"},
	})
}
