package skill

// RegisterFewerPerm 注册优化权限配置技能
func RegisterFewerPerm(r *Registry) {
	r.Register(&Spec{
		Name:         "fewer-permission-prompts",
		SlashCommand: "/fewer-permission-prompts",
		Description:  "优化权限配置",
		SystemPrompt: "你是一个权限配置优化助手。扫描常用只读工具调用，生成权限白名单以减少权限提示。",
		ToolNames:    []string{"read", "glob", "grep"},
	})
}
