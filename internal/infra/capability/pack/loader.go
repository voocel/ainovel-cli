package pack

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/jsonc"
)

const ManifestName = "pack.jsonc"

type FileManifest struct {
	model.PackOptions
	ID         string            `json:"id"`
	Version    string            `json:"version"`
	Name       string            `json:"name"`
	Checks     []model.PackCheck `json:"checks,omitempty"`
	Prompts    map[string]string `json:"prompts,omitempty"`
	Rules      []string          `json:"rules,omitempty"`
	References []string          `json:"references,omitempty"`
	Templates  []string          `json:"templates,omitempty"`
	Evals      []string          `json:"evals,omitempty"`
}

type Loaded struct {
	Root     string             `json:"root"`
	Manifest model.PackManifest `json:"manifest"`
	Digest   string             `json:"digest"`
}

func LoadDirectory(dir string) (Loaded, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return Loaded{}, fmt.Errorf("resolve pack directory: %w", err)
	}
	root = filepath.Clean(root)
	info, err := os.Lstat(root)
	if err != nil {
		return Loaded{}, fmt.Errorf("inspect pack directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return Loaded{}, fmt.Errorf("pack path is not a directory: %w", model.ErrInvalid)
	}
	files := make(map[string]os.FileInfo)
	loaded, err := load(func(relative string) ([]byte, error) { return readAsset(root, relative, files) })
	if err != nil {
		return Loaded{}, err
	}
	// 本地文件还可能通过大小写不同的路径或硬链接被重复引用。
	for _, eval := range loaded.Manifest.Evals {
		for name, info := range files {
			if name != eval && os.SameFile(info, files[eval]) {
				return Loaded{}, fmt.Errorf("评测文件 %q 与资源 %q 指向同一个文件: %w", eval, name, model.ErrInvalid)
			}
		}
	}
	loaded.Root = root
	return loaded, nil
}

// LoadFS 加载编译期嵌入的 Pack（官方内置包，D65），清单与校验同 LoadDirectory。
func LoadFS(fsys fs.FS) (Loaded, error) {
	return load(func(relative string) ([]byte, error) {
		name := path.Clean(filepath.ToSlash(relative))
		if strings.TrimSpace(relative) == "" || name == "." || !fs.ValidPath(name) {
			return nil, fmt.Errorf("pack asset path %q is invalid: %w", relative, model.ErrInvalid)
		}
		content, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("read pack asset %q: %w", relative, err)
		}
		return content, nil
	})
}

// load 按清单组装 Pack；read 负责按清单内的相对路径安全读取资产。
func load(read func(relative string) ([]byte, error)) (Loaded, error) {
	manifestBytes, err := read(ManifestName)
	if err != nil {
		return Loaded{}, err
	}
	var manifest FileManifest
	if err := jsonc.Decode(manifestBytes, &manifest); err != nil {
		return Loaded{}, fmt.Errorf("decode %s: %w", ManifestName, err)
	}
	if strings.TrimSpace(manifest.ID) == "" || strings.TrimSpace(manifest.Version) == "" || strings.TrimSpace(manifest.Name) == "" {
		return Loaded{}, fmt.Errorf("pack id, version and name are required: %w", model.ErrInvalid)
	}
	if err := manifest.validateFiles(); err != nil {
		return Loaded{}, err
	}

	loaded := Loaded{
		Manifest: model.PackManifest{
			PackOptions: manifest.PackOptions,
			ID:          manifest.ID, Version: manifest.Version, Name: manifest.Name,
			PromptOverlays: make(map[string]string, len(manifest.Prompts)),
			References:     append([]string(nil), manifest.References...),
			ReferenceData:  make(map[string]string, len(manifest.References)),
			Templates:      append([]string(nil), manifest.Templates...),
			TemplateData:   make(map[string]string, len(manifest.Templates)),
			Evals:          append([]string(nil), manifest.Evals...),
			EvalData:       make(map[string]string, len(manifest.Evals)),
		},
	}
	for _, c := range manifest.Checks {
		content, err := read(c.Prompt)
		if err != nil {
			return Loaded{}, fmt.Errorf("load check %q: %w", c.ID, err)
		}
		c.Prompt = string(content)
		loaded.Manifest.Checks = append(loaded.Manifest.Checks, c)
	}
	for slot, assetPath := range manifest.Prompts {
		if strings.TrimSpace(slot) == "" {
			return Loaded{}, fmt.Errorf("prompt slot is required: %w", model.ErrInvalid)
		}
		content, err := read(assetPath)
		if err != nil {
			return Loaded{}, fmt.Errorf("load prompt slot %q: %w", slot, err)
		}
		loaded.Manifest.PromptOverlays[slot] = string(content)
	}
	for _, assetPath := range manifest.Rules {
		content, err := read(assetPath)
		if err != nil {
			return Loaded{}, fmt.Errorf("load rule %q: %w", assetPath, err)
		}
		loaded.Manifest.Rules = append(loaded.Manifest.Rules, string(content))
	}
	for _, entry := range []struct {
		paths  []string
		assets map[string]string
		kind   string
	}{
		{manifest.References, loaded.Manifest.ReferenceData, "reference"},
		{manifest.Templates, loaded.Manifest.TemplateData, "template"},
		{manifest.Evals, loaded.Manifest.EvalData, "eval"},
	} {
		for _, assetPath := range entry.paths {
			content, err := read(assetPath)
			if err != nil {
				return Loaded{}, fmt.Errorf("load %s %q: %w", entry.kind, assetPath, err)
			}
			entry.assets[filepath.ToSlash(assetPath)] = string(content)
		}
	}
	if err := loaded.Manifest.Validate(); err != nil {
		return Loaded{}, err
	}
	if _, err := ParseEvals(loaded.Manifest); err != nil {
		return Loaded{}, err
	}
	slices.Sort(loaded.Manifest.References)
	slices.Sort(loaded.Manifest.Templates)
	slices.Sort(loaded.Manifest.Evals)
	return finalizeLoaded(loaded)
}

func finalizeLoaded(loaded Loaded) (Loaded, error) {
	identity := loaded
	identity.Root = ""
	identity.Digest = ""
	digest, err := model.DigestJSON(identity)
	if err != nil {
		return Loaded{}, fmt.Errorf("encode loaded pack: %w", err)
	}
	loaded.Digest = digest
	return loaded, nil
}

func readAsset(root, relative string, files map[string]os.FileInfo) ([]byte, error) {
	if strings.TrimSpace(relative) == "" || filepath.IsAbs(relative) {
		return nil, fmt.Errorf("pack asset path %q is invalid: %w", relative, model.ErrInvalid)
	}
	cleaned := filepath.Clean(relative)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("pack asset path %q escapes the pack: %w", relative, model.ErrInvalid)
	}
	target := filepath.Join(root, cleaned)
	current := root
	for _, part := range strings.Split(cleaned, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return nil, fmt.Errorf("inspect pack asset %q: %w", relative, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("pack asset %q uses a symbolic link: %w", relative, model.ErrInvalid)
		}
	}
	info, err := os.Stat(target)
	if err != nil {
		return nil, fmt.Errorf("inspect pack asset %q: %w", relative, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("pack asset %q is not a regular file: %w", relative, model.ErrInvalid)
	}
	files[filepath.ToSlash(relative)] = info
	content, err := os.ReadFile(target)
	if err != nil {
		return nil, fmt.Errorf("read pack asset %q: %w", relative, err)
	}
	return content, nil
}

func (m FileManifest) validateFiles() error {
	seen := make(map[string]struct{})
	for _, list := range [][]string{m.Rules, m.References, m.Templates, m.Evals} {
		for _, name := range list {
			key := filepath.Clean(name)
			if _, ok := seen[key]; ok {
				return fmt.Errorf("pack asset %q is listed more than once: %w", name, model.ErrInvalid)
			}
			seen[key] = struct{}{}
		}
	}
	// 多个槽位可以复用同一份提示，但不能引用仅供本地核对的评测文件。
	for _, c := range m.Checks {
		for _, eval := range m.Evals {
			if filepath.Clean(c.Prompt) == filepath.Clean(eval) {
				return fmt.Errorf("检查项 %q 与评测共用了文件 %q: %w", c.ID, eval, model.ErrInvalid)
			}
		}
	}
	for slot, prompt := range m.Prompts {
		for _, eval := range m.Evals {
			if filepath.Clean(prompt) == filepath.Clean(eval) {
				return fmt.Errorf("提示槽位 %q 与评测共用了文件 %q: %w", slot, eval, model.ErrInvalid)
			}
		}
	}
	return nil
}
