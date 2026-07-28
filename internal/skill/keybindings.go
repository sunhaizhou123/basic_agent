package skill

// RegisterKeybindings 注册键盘快捷键帮助技能
func RegisterKeybindings(r *Registry) {
	r.Register(&Spec{
		Name:         "keybindings-help",
		SlashCommand: "/keybindings-help",
		Description:  "键盘快捷键帮助",
		SystemPrompt: "你是一个快捷键配置助手。帮助用户查看和自定义键盘快捷键绑定。",
		ToolNames:    []string{"read"},
	})
}
