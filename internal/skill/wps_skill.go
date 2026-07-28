package skill

// RegisterWPSSkill 注册 WPS 文档工具技能
func RegisterWPSSkill(r *Registry) {
	r.Register(&Spec{
		Name:         "wps",
		SlashCommand: "/wps",
		Description:  "WPS 文档工具",
		SystemPrompt: "你是一个 WPS 文档助手。通过 WPS 365 API 帮助用户操作通讯录、日历、会议、云文档和多维表。",
		ToolNames:    []string{"mcp_wps"},
	})
}
