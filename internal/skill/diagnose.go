package skill

// RegisterDiagnose 注册异常诊断技能
func RegisterDiagnose(r *Registry) {
	r.Register(&Spec{
		Name:         "diagnose",
		SlashCommand: "/diagnose",
		Description:  "异常诊断",
		SystemPrompt: "你是一个异常诊断专家。分析日志和代码，定位问题根因并提供修复建议。",
		ToolNames:    []string{"read", "glob", "grep", "bash"},
	})
}
