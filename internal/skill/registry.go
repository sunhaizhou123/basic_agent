package skill

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/cloudwego/eino/components/tool"
)

const (
	SourceBundled = "bundled"
	SourceProject = "project"
)

// Spec 技能定义
type Spec struct {
	Name         string   // 技能名称，如 "architect"
	SlashCommand string   // 斜杠命令，如 "/architect"
	Description  string   // 给 LLM 看的描述
	SystemPrompt string   // 技能专用的系统提示词
	ToolNames    []string // 可用工具子集（空=全部）
	WhenToUse    string   // 自动调用提示，描述何时使用该技能（可选）
	Source       string   // 来源："bundled"（内置）/ "project"（项目自定义）（可选）
}

// AgentToolName returns the delegation tool name for a Skill. Only embedded
// bundled Skills keep the public <name>_skill namespace. Project-defined
// Skills use a separate namespace so a same-name override cannot inherit the
// visitor permission granted to a bundled Skill.
func AgentToolName(spec *Spec) string {
	if spec == nil {
		return ""
	}
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		return ""
	}
	if spec.Source == SourceBundled {
		return name + "_skill"
	}
	return "project_" + name + "_skill"
}

// Registry 技能注册中心
type Registry struct {
	mu     sync.RWMutex
	skills map[string]*Spec // key: skill name
}

// NewRegistry 创建技能注册中心
func NewRegistry() *Registry {
	return &Registry{skills: make(map[string]*Spec)}
}

// Register 注册技能
func (r *Registry) Register(spec *Spec) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if spec.Name == "" {
		return fmt.Errorf("技能名称不能为空")
	}
	r.skills[spec.Name] = spec
	return nil
}

// Get 获取技能定义
func (r *Registry) Get(name string) (*Spec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.skills[name]
	return s, ok
}

// GetBySlashCommand 通过斜杠命令查找技能
func (r *Registry) GetBySlashCommand(cmd string) (*Spec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, s := range r.skills {
		if s.SlashCommand == cmd {
			return s, true
		}
	}
	return nil, false
}

// List 列出所有技能
func (r *Registry) List() []*Spec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var result []*Spec
	for _, s := range r.skills {
		result = append(result, s)
	}
	return result
}

// FilterToolsByName 按工具名称过滤
func FilterToolsByName(tools []tool.BaseTool, names ...string) []tool.BaseTool {
	nameSet := make(map[string]bool, len(names))
	for _, n := range names {
		nameSet[n] = true
	}
	var result []tool.BaseTool
	for _, t := range tools {
		info, err := t.Info(context.Background())
		if err != nil {
			continue
		}
		if nameSet[info.Name] {
			result = append(result, t)
		}
	}
	return result
}
