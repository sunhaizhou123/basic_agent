package skill

// RegisterSecurity 注册安全分析技能
func RegisterSecurity(r *Registry) {
	r.Register(&Spec{
		Name:         "security",
		SlashCommand: "/security",
		Description:  "安全分析",
		SystemPrompt: "你是一个安全分析专家。扫描代码中的安全漏洞和风险点，提供修复建议。",
		ToolNames:    []string{"read", "glob", "grep", "bash"},
	})
}
