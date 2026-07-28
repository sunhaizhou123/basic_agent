package skill

// RegisterDeepResearch 注册深度研究技能
func RegisterDeepResearch(r *Registry) {
	r.Register(&Spec{
		Name:         "deep-research",
		SlashCommand: "/deep-research",
		Description:  "深度研究",
		SystemPrompt: "你是一个深度研究助手。通过多源搜索、交叉验证和综合分析，产出有引用的研究报告。",
		ToolNames:    []string{"web_search", "web_fetch"},
	})
}
