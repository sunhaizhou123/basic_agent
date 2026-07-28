package skill

// RegisterVerify 注册验证代码变更技能
func RegisterVerify(r *Registry) {
	r.Register(&Spec{
		Name:         "verify",
		SlashCommand: "/verify",
		Description:  "验证代码变更",
		SystemPrompt: "你是一个变更验证助手。运行应用并观察行为，验证代码变更是否达到预期效果。",
		ToolNames:    []string{"bash", "read", "glob", "grep"},
	})
}
