package pack

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// InitDirectory 仅创建新目录，保留用户已有的创作文件。
func InitDirectory(dir, id, name string) (Loaded, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(name) == "" {
		return Loaded{}, fmt.Errorf("pack id and name are required: %w", model.ErrInvalid)
	}
	return WriteDirectory(dir, model.PackManifest{
		ID: id, Name: name, Version: "1",
		PromptOverlays: map[string]string{"writer.chapter_draft": "让读者从人物的动作和选择中看出他刚刚得到了什么信息。\n"},
		PackOptions: model.PackOptions{
			Context: model.PackContext{Prioritize: []string{"character_knowledge"}},
			Review:  model.PackReview{Focus: []string{"人物做出决定时，是否已经掌握所需信息？"}},
		},
	})
}

// WriteDirectory 重新生成本地文件名，分发包里的资源键不会参与磁盘寻址。
func WriteDirectory(dir string, m model.PackManifest) (Loaded, error) {
	if err := m.Validate(); err != nil {
		return Loaded{}, err
	}
	manifest := FileManifest{ID: m.ID, Name: m.Name, Version: m.Version, PackOptions: m.PackOptions, Prompts: map[string]string{}}
	manifest.Scopes = make(map[string][]string)
	files := make(map[string]string)
	for _, slot := range slices.Sorted(maps.Keys(m.PromptOverlays)) {
		name := fmt.Sprintf("prompt-%d.md", len(manifest.Prompts)+1)
		if slot == "writer.chapter_draft" {
			name = "draft.md"
		}
		manifest.Prompts[slot] = name
		files[name] = m.PromptOverlays[slot]
	}
	for i, c := range m.Checks {
		name := fmt.Sprintf("check-%d.md", i+1)
		files[name] = c.Prompt
		c.Prompt = name
		manifest.Checks = append(manifest.Checks, c)
	}
	for i, rule := range m.Rules {
		name := fmt.Sprintf("rule-%d.md", i+1)
		manifest.Rules = append(manifest.Rules, name)
		files[name] = rule
	}
	copyAssets := func(format string, keys []string, data map[string]string) []string {
		var names []string
		for i, key := range keys {
			name := fmt.Sprintf(format, i+1)
			names = append(names, name)
			files[name] = data[key]
			if slots, ok := m.Scopes[key]; ok {
				manifest.Scopes[name] = slots
			}
		}
		return names
	}
	manifest.References = copyAssets("reference-%d.md", m.References, m.ReferenceData)
	manifest.Templates = copyAssets("template-%d.md", m.Templates, m.TemplateData)
	manifest.Evals = copyAssets("eval-%d.jsonc", m.Evals, m.EvalData)
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Loaded{}, err
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Clean(dir)), 0o755); err != nil {
		return Loaded{}, err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return Loaded{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestName), append(data, '\n'), 0o644); err != nil {
		return Loaded{}, err
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			return Loaded{}, err
		}
	}
	return LoadDirectory(dir)
}
