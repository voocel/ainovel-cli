package model

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// PackOptions 在目录、分发包与已安装版本之间原样传递。
type PackOptions struct {
	Category    string              `json:"category,omitempty"`
	Description string              `json:"description,omitempty"`
	Replace     []string            `json:"replace,omitempty"`
	Scopes      map[string][]string `json:"scopes,omitempty"`
	Context     PackContext         `json:"context,omitzero"`
	Review      PackReview          `json:"review,omitzero"`
}

type PackReview struct {
	Focus []string `json:"focus,omitempty"`
}

type PackContext struct {
	Prioritize []string `json:"prioritize,omitempty"`
}

var contextGroups = map[CanonFactKind]string{
	CanonState: "character_state", CanonRelationship: "relationships",
	CanonEvent: "historical_events", CanonForeshadow: "foreshadowing", CanonWorldRule: "world_rules",
}

var contextGroupNames = slices.Collect(maps.Values(contextGroups))

// Preference 数字越大越优先，未命中为零。
func (c PackContext) Preference(f CanonFact) int {
	group := contextGroups[f.Kind]
	if f.IsKnowledge() {
		group = "character_knowledge"
	}
	for i, key := range c.Prioritize {
		if key == group || key == f.Predicate {
			return len(c.Prioritize) - i
		}
	}
	return 0
}

type PackManifest struct {
	PackOptions
	ID             string            `json:"id"`
	Version        string            `json:"version"`
	Name           string            `json:"name"`
	Checks         []PackCheck       `json:"checks,omitempty"`
	PromptOverlays map[string]string `json:"prompt_overlays,omitempty"`
	Rules          []string          `json:"rules,omitempty"`
	References     []string          `json:"references,omitempty"`
	ReferenceData  map[string]string `json:"reference_data,omitempty"`
	Templates      []string          `json:"templates,omitempty"`
	TemplateData   map[string]string `json:"template_data,omitempty"`
	Evals          []string          `json:"evals,omitempty"`
	EvalData       map[string]string `json:"eval_data,omitempty"`
}

func (v PackManifest) Validate() error {
	if strings.TrimSpace(v.ID) == "" || strings.TrimSpace(v.Version) == "" || strings.TrimSpace(v.Name) == "" {
		return fmt.Errorf("pack id, version and name are required: %w", ErrInvalid)
	}
	if err := ValidatePackChecks(v.Checks); err != nil {
		return fmt.Errorf("pack %q: %w", v.ID, err)
	}
	for slot := range v.PromptOverlays {
		if strings.TrimSpace(slot) == "" {
			return fmt.Errorf("prompt overlay slot is required: %w", ErrInvalid)
		}
	}
	for _, list := range []struct {
		name   string
		values []string
	}{
		{"rules", v.Rules}, {"replace", v.Replace}, {"context.prioritize", v.Context.Prioritize}, {"review.focus", v.Review.Focus},
	} {
		if err := validateDistinctStrings("pack "+list.name, list.values); err != nil {
			return err
		}
	}
	for _, slot := range v.Replace {
		if strings.TrimSpace(v.PromptOverlays[slot]) == "" {
			return fmt.Errorf("pack replace requires a prompt for %q: %w", slot, ErrInvalid)
		}
	}
	for path, slots := range v.Scopes {
		_, ref := v.ReferenceData[path]
		_, template := v.TemplateData[path]
		if (!ref && !template) || len(slots) == 0 {
			return fmt.Errorf("pack scope %q requires an indexed reference or template and slots: %w", path, ErrInvalid)
		}
		if err := validateDistinctStrings("pack scope "+path, slots); err != nil {
			return err
		}
	}
	for _, key := range v.Context.Prioritize {
		if _, ok := CanonKindOf(key); ok && validCanonKey(key) {
			continue
		}
		if key != "character_knowledge" && !slices.Contains(contextGroupNames, key) {
			return fmt.Errorf("unknown pack context priority %q: %w", key, ErrInvalid)
		}
	}
	for _, assets := range []struct {
		name string
		keys []string
		data map[string]string
	}{
		{"references", v.References, v.ReferenceData},
		{"templates", v.Templates, v.TemplateData},
		{"evals", v.Evals, v.EvalData},
	} {
		if err := validateDistinctStrings("pack "+assets.name, assets.keys); err != nil {
			return err
		}
		if len(assets.keys) != len(assets.data) {
			return fmt.Errorf("pack %s index and data differ: %w", assets.name, ErrInvalid)
		}
		for _, key := range assets.keys {
			if _, ok := assets.data[key]; !ok {
				return fmt.Errorf("pack %s data %q is missing: %w", assets.name, key, ErrInvalid)
			}
		}
	}
	return v.validateEvalIsolation()
}

// 分发包和已安装版本保留资源名，但提示和规则只剩正文。
func (v PackManifest) validateEvalIsolation() error {
	if len(v.EvalData) == 0 {
		return nil
	}
	assetKey := func(name string) string { return path.Clean(strings.ReplaceAll(name, "\\", "/")) }
	paths := make(map[string]string, len(v.Evals))
	contents := make(map[string]string, len(v.Evals))
	for _, name := range v.Evals {
		paths[assetKey(name)] = name
		contents[strings.TrimSpace(packLines(v.EvalData[name]))] = name
	}
	check := func(label, content string) error {
		if name, ok := contents[strings.TrimSpace(packLines(content))]; ok {
			return fmt.Errorf("创作包 %q 的 %q 包含完整评测文件 %q: %w", v.ID, label, name, ErrInvalid)
		}
		return nil
	}
	for _, assets := range []map[string]string{v.ReferenceData, v.TemplateData} {
		for name, content := range assets {
			if eval, ok := paths[assetKey(name)]; ok {
				return fmt.Errorf("创作包 %q 的资源 %q 与评测文件 %q 重名: %w", v.ID, name, eval, ErrInvalid)
			}
			if err := check(name, content); err != nil {
				return err
			}
		}
	}
	for slot, content := range v.PromptOverlays {
		if err := check(slot, content); err != nil {
			return err
		}
	}
	for _, c := range v.Checks {
		if err := check(c.ID, c.Prompt); err != nil {
			return err
		}
	}
	for _, rule := range v.Rules {
		if err := check("rules", rule); err != nil {
			return err
		}
	}
	return nil
}

// NormalizePackText 统一处理文件和模型返回的文本，保留正文中的空白。
func NormalizePackText(text string) (string, error) {
	if !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return "", fmt.Errorf("需要 UTF-8 文本: %w", ErrInvalid)
	}
	return packLines(text), nil
}

func packLines(text string) string {
	text = strings.TrimPrefix(text, "\ufeff")
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}
