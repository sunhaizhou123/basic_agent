package skill

// RegisterLoopSkill 注册循环执行任务技能
func RegisterLoopSkill(r *Registry) {
	r.Register(&Spec{
		Name:         "loop",
		SlashCommand: "/loop",
		Description:  "循环执行任务",
		SystemPrompt: "你是一个定时任务管理助手。帮助用户创建、管理和删除循环执行的定时任务。",
		ToolNames:    []string{"cron_create", "cron_delete", "cron_list"},
	})
}
