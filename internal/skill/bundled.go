package skill

import (
	"embed"
	"fmt"
	"log"
)

//go:embed bundled
var bundledFS embed.FS

// RegisterBundledSkills 从嵌入的 bundled/ 目录加载所有内置技能并注册到 Registry。
// 内置技能的 Source 字段为 "bundled"。
func RegisterBundledSkills(r *Registry) error {
	sub, err := bundledFS.ReadDir("bundled")
	if err != nil {
		return fmt.Errorf("读取嵌入技能目录失败: %w", err)
	}

	// 使用子目录结构：bundled/skill-name/SKILL.md
	var count int
	for _, entry := range sub {
		if !entry.IsDir() {
			continue
		}

		skillFilePath := "bundled/" + entry.Name() + "/SKILL.md"
		data, err := bundledFS.ReadFile(skillFilePath)
		if err != nil {
			// 没有 SKILL.md 的子目录，跳过
			continue
		}

		spec, err := parseSKILLMD(entry.Name(), string(data))
		if err != nil {
			log.Printf("[skill] 解析嵌入技能 %s 失败: %v", skillFilePath, err)
			continue
		}

		spec.Source = SourceBundled
		if err := r.Register(spec); err != nil {
			log.Printf("[skill] 注册内置技能 %s 失败: %v", spec.Name, err)
			continue
		}
		count++
	}

	log.Printf("[skill] 加载了 %d 个内置技能", count)
	return nil
}
