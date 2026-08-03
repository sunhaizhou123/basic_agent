package handler

import "strings"

// --- Agent 状态追踪（子 Agent 执行状态前端显示）---

// agentTracker 追踪当前活跃的子 Agent
type agentTracker struct {
	active map[string]bool // 当前运行的 agent 名称集合
}

func newAgentTracker() *agentTracker {
	return &agentTracker{active: make(map[string]bool)}
}

// agentDisplayNames Agent 名称到中文显示名的映射
var agentDisplayNames = map[string]string{
	"supervisor":           "Supervisor",
	"explorer_agent":       "Explorer",
	"research_agent":       "Research",
	"planner_agent":        "Planner",
	"implementation_agent": "Implementation",
	"reviewer_agent":       "Reviewer",
}

// agentDisplayName 获取 Agent 的中文显示名
// 实例名格式 "type#N"（如 "explorer_agent#1"）→ "Explorer #1"
func agentDisplayName(name string) string {
	// 处理实例名：提取类型名和实例号
	if idx := strings.Index(name, "#"); idx >= 0 {
		typeName := name[:idx]
		instanceNum := name[idx+1:]
		baseName := agentDisplayName(typeName)
		return baseName + " #" + instanceNum
	}
	if dn := agentDisplayNames[name]; dn != "" {
		return dn
	}
	return name
}
