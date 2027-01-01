package resource

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	packloader "github.com/voocel/ainovel-cli/internal/infra/capability/pack"
	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
	"github.com/voocel/ainovel-cli/internal/infra/store"
)

func SplitAssetRef(ref string) (string, model.Revision, error) {
	name, version, ok := strings.Cut(ref, "@")
	if strings.TrimSpace(name) == "" {
		return "", 0, fmt.Errorf("引用不能为空")
	}
	if !ok {
		return name, 0, nil
	}
	value, err := strconv.ParseInt(version, 10, 64)
	if err != nil || value <= 0 {
		return "", 0, fmt.Errorf("版本必须是正整数")
	}
	return name, model.Revision(value), nil
}

func ParsePackRefs(values []string) ([]PackRef, error) {
	var refs []PackRef
	for _, value := range values {
		id, revision, err := SplitAssetRef(value)
		if err != nil {
			return nil, fmt.Errorf("pack %q: %w", value, err)
		}
		refs = append(refs, PackRef{ID: id, Revision: revision})
	}
	return refs, nil
}

type PackPreset struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	IDs  []string `json:"ids"`
}

func Presets() []PackPreset {
	return []PackPreset{
		{"novel", "通用小说", []string{"official"}},
		{"fantasy", "玄幻长篇", []string{"official", "official-cultivation", "official-longform", "official-pace"}},
		{"mystery-drama", "悬疑短剧", []string{"official", "official-drama", "official-mystery", "official-pace"}},
		{"romance", "都市情感", []string{"official", "official-romance", "official-dialogue", "official-natural"}},
	}
}

func SelectPacks(preset string, ids []string) ([]PackRef, error) {
	switch preset {
	case "":
		return ParsePackRefs(ids)
	case "none":
		if len(ids) > 0 {
			return nil, fmt.Errorf("空组合不能同时指定包: %w", model.ErrInvalid)
		}
		return []PackRef{}, nil
	}
	for _, p := range Presets() {
		if preset == p.ID || preset == p.Name {
			return ParsePackRefs(append(p.IDs, ids...))
		}
	}
	return nil, fmt.Errorf("未知创作包组合 %q，请用 pack list 查看: %w", preset, model.ErrInvalid)
}

type PackInfo struct {
	Archived bool `json:"archived,omitempty"`
	store.PackSummary
	Builtin bool `json:"builtin,omitempty"`
}

type PackLibrary struct {
	Presets   []PackPreset           `json:"presets"`
	Archived  []PackInfo             `json:"archived,omitempty"`
	Installed []PackInfo             `json:"installed"`
	Bound     []model.ProjectPackRef `json:"bound,omitempty"`
}

func (s *Catalog) ListPacks(ctx context.Context, projectID string) (PackLibrary, error) {
	installed, err := s.store.ListPackSummaries(ctx)
	if err != nil {
		return PackLibrary{}, err
	}
	result := PackLibrary{Presets: Presets()}
	for _, id := range slices.Sorted(maps.Keys(s.official.sources)) {
		loaded, err := s.official.load(id)
		if err != nil {
			return PackLibrary{}, err
		}
		m := loaded.Manifest
		result.Installed = append(result.Installed, PackInfo{Builtin: true, PackSummary: store.PackSummary{
			ID: id, Name: m.Name, Version: m.Version, Category: m.Category, Description: m.Description,
		}})
	}
	for _, p := range installed {
		if !s.official.builtin(p.ID) {
			result.Installed = append(result.Installed, PackInfo{PackSummary: p})
		}
	}
	if projectID != "" {
		target := model.AuthorityTarget{Kind: model.AuthorityProject, ID: projectID}
		rev, err := s.store.CurrentRevision(ctx, target)
		if err != nil {
			return PackLibrary{}, err
		}
		assets, err := projectdoc.LoadDocuments[model.ProjectAssetRefs](ctx, s.store, target, model.DocumentAssets, rev)
		if err != nil {
			return PackLibrary{}, err
		}
		if len(assets) > 0 {
			result.Bound = assets[0].Packs
		}
	}
	for _, ref := range result.Bound {
		if slices.ContainsFunc(result.Installed, func(info PackInfo) bool { return info.ID == ref.ID }) {
			continue
		}
		p, err := s.ReadPack(ctx, ref)
		if err != nil {
			return PackLibrary{}, err
		}
		m := p.Manifest
		result.Archived = append(result.Archived, PackInfo{Archived: true, PackSummary: store.PackSummary{
			ID: m.ID, Name: m.Name, Version: m.Version, Category: m.Category, Description: m.Description, Revision: p.Revision,
		}})
	}
	return result, nil
}

// PreviewPack 仅读取，未安装的目录作为最后一层试装。浮动官方包与绑定时一样取内置版本。
func (s *Catalog) PreviewPack(ctx context.Context, refs []PackRef, dir, worker string) (prompt.PackPreview, error) {
	stack, err := s.packStack(ctx, refs, dir)
	if err != nil {
		return prompt.PackPreview{}, err
	}
	return stack.Preview(worker)
}

func (s *Catalog) packStack(ctx context.Context, refs []PackRef, dir string) (prompt.PackStack, error) {
	var stack prompt.PackStack
	for _, ref := range refs {
		p, err := s.ReadPack(ctx, ref)
		if err != nil {
			return nil, fmt.Errorf("load pack %q: %w", ref.ID, err)
		}
		stack = append(stack, p)
	}
	if dir != "" {
		loaded, err := packloader.LoadDirectory(dir)
		if err != nil {
			return nil, err
		}
		if s.official.builtin(loaded.Manifest.ID) {
			return nil, fmt.Errorf("pack id %q is reserved: %w", loaded.Manifest.ID, model.ErrInvalid)
		}
		if err := validateSlots(loaded.Manifest); err != nil {
			return nil, err
		}
		stack = append(stack, prompt.VersionedPack{Manifest: loaded.Manifest})
	}
	return stack, nil
}

func (s *Catalog) checkPackID(id string) error {
	if strings.TrimSpace(id) == "" || s.official.builtin(id) || strings.Contains(id, "@") {
		return fmt.Errorf("Pack ID 不能为空、使用内置标识或含 @: %w", model.ErrInvalid)
	}
	return nil
}

func (s *Catalog) InitPack(ctx context.Context, dir, id, name, from string) (packloader.Loaded, error) {
	if err := s.checkPackID(id); err != nil {
		return packloader.Loaded{}, err
	}
	if from == "" {
		return packloader.InitDirectory(dir, id, name)
	}
	refs, err := ParsePackRefs([]string{from})
	if err != nil {
		return packloader.Loaded{}, err
	}
	p, err := s.ReadPack(ctx, refs[0])
	if err != nil {
		return packloader.Loaded{}, err
	}
	m := p.Manifest
	m.ID, m.Version, m.Name = id, "1", name
	return packloader.WriteDirectory(dir, m)
}

func (s *Catalog) ReadPack(ctx context.Context, ref PackRef) (prompt.VersionedPack, error) {
	if ref.Revision == 0 && s.official.builtin(ref.ID) {
		loaded, err := s.official.load(ref.ID)
		if err != nil {
			return prompt.VersionedPack{}, err
		}
		return prompt.VersionedPack{Manifest: loaded.Manifest}, nil
	}
	return LoadPack(ctx, s.store, ref)
}

// UninstallPack 删除当前安装，已固定修订号的作品仍然可以重现。
func (s *Catalog) UninstallPack(ctx context.Context, id, user string, at time.Time) error {
	if s.official.builtin(id) {
		return fmt.Errorf("内置包随程序分发，可从作品解绑: %w", model.ErrInvalid)
	}
	p, err := LoadPack(ctx, s.store, PackRef{ID: id})
	if err != nil {
		return err
	}
	_, err = s.changes.CommitUser(ctx, model.Proposal{
		ID: projectdoc.NewID("uninstall", at), Target: model.AuthorityTarget{Kind: model.AuthorityPack, ID: id}, BaseRevision: p.Revision,
		Author: model.Author{Kind: model.AuthorUser, ID: user}, Reason: "卸载创作包",
		Patches:       []model.Patch{{Document: model.DocumentRef{Kind: model.DocumentPack, ID: id}, Operation: model.PatchDelete}},
		ApprovalState: model.ApprovalPending, CreatedAt: at,
	})
	return err
}

func (s *Catalog) PurgePack(ctx context.Context, id string) error {
	if s.official.builtin(id) {
		return fmt.Errorf("不能清除内置包: %w", model.ErrInvalid)
	}
	return s.store.PurgePack(ctx, id)
}
