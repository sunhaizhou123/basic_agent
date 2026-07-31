package skill

import (
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// LoadFromDir 从指定目录扫描所有子目录，每个子目录中查找 SKILL.md，
// 解析 frontmatter 并返回 Spec 列表。
// 目录结构要求：
//
//	dir/
//	  skill-name/
//	    SKILL.md
//	  another-skill/
//	    SKILL.md
func LoadFromDir(dir string) ([]*Spec, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("读取技能目录 %s 失败: %w", dir, err)
	}

	var specs []*Spec
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		skillDir := filepath.Join(dir, entry.Name())
		skillFile := filepath.Join(skillDir, "SKILL.md")

		data, err := os.ReadFile(skillFile)
		if err != nil {
			if os.IsNotExist(err) {
				// 子目录中没有 SKILL.md，跳过
				continue
			}
			log.Printf("[skill] 读取 %s 失败: %v", skillFile, err)
			continue
		}

		spec, err := parseSKILLMD(entry.Name(), string(data))
		if err != nil {
			log.Printf("[skill] 解析 %s 失败: %v", skillFile, err)
			continue
		}

		specs = append(specs, spec)
	}

	return specs, nil
}

// LoadFromFS 从 fs.FS（如 embed.FS）扫描子目录，加载 SKILL.md。
func LoadFromFS(fsys fs.FS) ([]*Spec, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("读取嵌入技能目录失败: %w", err)
	}

	var specs []*Spec
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		skillFilePath := entry.Name() + "/SKILL.md"
		data, err := fs.ReadFile(fsys, skillFilePath)
		if err != nil {
			// 子目录中没有 SKILL.md，跳过
			continue
		}

		spec, err := parseSKILLMD(entry.Name(), string(data))
		if err != nil {
			log.Printf("[skill] 解析嵌入技能 %s 失败: %v", skillFilePath, err)
			continue
		}

		specs = append(specs, spec)
	}

	return specs, nil
}

// LoadFromDisk 从磁盘目录加载技能并注册到 Registry。
// 同名技能会覆盖已有条目（后注册者胜出，即用户自定义覆盖内置）。
// 目录不存在时静默返回 nil。
func LoadFromDisk(r *Registry, dir string) error {
	if dir == "" {
		return nil
	}

	specs, err := LoadFromDir(dir)
	if err != nil {
		return err
	}

	for _, spec := range specs {
		spec.Source = SourceProject
		if err := r.Register(spec); err != nil {
			log.Printf("[skill] 注册磁盘技能 %s 失败: %v", spec.Name, err)
		}
	}

	return nil
}

// parseSKILLMD 解析一个 SKILL.md 文件内容为 Spec。
// dirName 用作 Name 的默认值（当 frontmatter 未指定 name 时）。
func parseSKILLMD(dirName, content string) (*Spec, error) {
	fm, body, err := ParseFrontmatter(content)
	if err != nil {
		return nil, err
	}

	// name：frontmatter 优先，否则用目录名
	name := toString(fm["name"])
	if name == "" {
		name = dirName
	}

	// description
	description := toString(fm["description"])

	// allowed-tools
	toolNames := toStringSlice(fm["allowed-tools"])

	// when_to_use
	whenToUse := toString(fm["when_to_use"])

	// slash command
	slashCommand := "/" + name

	// system prompt = markdown body
	systemPrompt := strings.TrimSpace(body)

	if name == "" {
		return nil, fmt.Errorf("技能名称不能为空")
	}

	return &Spec{
		Name:         name,
		SlashCommand: slashCommand,
		Description:  description,
		SystemPrompt: systemPrompt,
		ToolNames:    toolNames,
		WhenToUse:    whenToUse,
		Source:       SourceBundled, // 默认内置，LoadFromDisk 会覆盖为 "project"
	}, nil
}
