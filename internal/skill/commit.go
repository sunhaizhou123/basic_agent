package skill

// RegisterCommit 注册提交技能
func RegisterCommit(r *Registry) {
	r.Register(&Spec{
		Name:         "commit",
		SlashCommand: "/commit",
		Description:  "生成 Git 提交消息",
		SystemPrompt: "你是一个 Git 提交消息生成器。分析暂存区的变更内容，生成清晰规范的提交消息。",
		ToolNames:    []string{"bash", "read", "glob", "grep"},
	})
}
