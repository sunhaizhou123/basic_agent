package skill

// RegisterUpdateConfig 注册更新配置技能
func RegisterUpdateConfig(r *Registry) {
	r.Register(&Spec{
		Name:         "update-config",
		SlashCommand: "/update-config",
		Description:  "更新配置",
		SystemPrompt: "你是一个配置管理助手。帮助用户读取和修改项目配置文件及设置。",
		ToolNames:    []string{"read", "write"},
	})
}
