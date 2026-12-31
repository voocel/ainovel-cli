package prompt

import (
	"fmt"
	"maps"
	"slices"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// PackStack 保留绑定顺序。后一个包可以替换指定槽位，其余方法继续叠加。
type PackStack []VersionedPack

func (packs PackStack) Context() model.PackContext {
	var result model.PackContext
	for _, pack := range slices.Backward(packs) {
		for _, key := range pack.Manifest.Context.Prioritize {
			if !slices.Contains(result.Prioritize, key) {
				result.Prioritize = append(result.Prioritize, key)
			}
		}
	}
	return result
}

type PackPreview struct {
	Worker  string            `json:"worker"`
	Context model.PackContext `json:"context,omitzero"`
	Checks  []BoundCheck      `json:"checks,omitempty"`
	Sources []Source          `json:"sources"`
	Blocks  []block           `json:"blocks"`
}

func (packs PackStack) Preview(worker string) (PackPreview, error) {
	slots := []Slot{SlotChiefConverse}
	preview := PackPreview{Worker: worker}
	if worker != ChiefRole {
		profile, err := BuiltinWorkerProfile(worker)
		if err != nil {
			return PackPreview{}, err
		}
		slots = profile.PromptSlots
		preview.Context = packs.Context()
		preview.Checks = packs.checks(slots)
	}
	blocks, sources, err := compilePacks(packs, slots)
	if err != nil {
		return PackPreview{}, err
	}
	preview.Sources = sources
	sortBlocks(blocks)
	preview.Blocks = blocks
	return preview, nil
}

func (packs PackStack) checks(slots []Slot) []BoundCheck {
	var out []BoundCheck
	for _, p := range packs {
		for _, c := range p.Manifest.Checks {
			var slot Slot
			switch c.At {
			case model.CheckPlan:
				slot = SlotArchitectStoryDesign
			case model.CheckChapter, model.CheckRevision:
				slot = SlotWriterChapterDraft
			case model.CheckRange:
				slot = SlotEditorStoryReview
			}
			if !slices.Contains(slots, slot) {
				continue
			}
			c.Inputs = slices.Sorted(slices.Values(c.Inputs))
			c.When.Chapters = slices.Sorted(slices.Values(c.When.Chapters))
			if c.When.EveryChapters != nil {
				c.When.EveryChapters = new(*c.When.EveryChapters)
			}
			out = append(out, BoundCheck{PackCheck: c, Pack: p.Manifest.ID, Version: p.Manifest.Version, Revision: p.Revision})
		}
	}
	return out
}

func compilePacks(packs PackStack, slots []Slot) ([]block, []Source, error) {
	seen := make(map[string]bool)
	start := make(map[string]int)
	for i, pack := range packs {
		if err := model.ValidatePackChecks(pack.Manifest.Checks); err != nil {
			return nil, nil, fmt.Errorf("pack %q: %w", pack.Manifest.ID, err)
		}
		if seen[pack.Manifest.ID] {
			return nil, nil, fmt.Errorf("duplicate pack %q: %w", pack.Manifest.ID, model.ErrInvalid)
		}
		seen[pack.Manifest.ID] = true
		for _, slot := range pack.Manifest.Replace {
			start[slot] = i
		}
	}

	active := func(slot string) bool { return slices.Contains(slots, Slot(slot)) }
	review := slices.Contains(slots, SlotEditorStoryReview) || slices.Contains(slots, SlotEditorStyleReview)
	var blocks []block
	var sources []Source
	for i, pack := range packs {
		m := pack.Manifest
		id := m.ID + "@" + m.Version
		overlays := make(map[string]string)
		var overlaySlots []Slot
		for slot, value := range m.PromptOverlays {
			if i < start[slot] {
				continue
			}
			if active(slot) {
				overlays[slot] = value
			}
			if active(slot) || !slices.Contains(Slots, Slot(slot)) {
				overlaySlots = append(overlaySlots, Slot(slot))
			}
		}
		slices.Sort(overlaySlots)
		var focus []string
		if review {
			focus = m.Review.Focus
		}
		content, err := canonicalValue(struct {
			Rules    []string          `json:"rules,omitempty"`
			Overlays map[string]string `json:"prompt_overlays,omitempty"`
			Focus    []string          `json:"review_focus,omitempty"`
		}{Rules: m.Rules, Overlays: overlays, Focus: focus})
		if err != nil {
			return nil, nil, err
		}
		if len(m.Rules)+len(overlays)+len(focus) > 0 {
			blocks = append(blocks, block{Layer: "pack_defaults", Priority: 250, Kind: SourceInstruction, ID: id, Content: content})
		}
		sources = append(sources, Source{Layer: "pack_defaults", ID: id, Revision: pack.Revision, Kind: SourceInstruction, Slots: overlaySlots})

		for _, assets := range []struct {
			layer    string
			priority int
			data     map[string]string
		}{
			{"pack_reference", 50, m.ReferenceData},
			{"pack_template", 60, m.TemplateData},
		} {
			for _, name := range slices.Sorted(maps.Keys(assets.data)) {
				if scope, scoped := m.Scopes[name]; scoped && !slices.ContainsFunc(scope, active) {
					continue
				}
				assetID := m.ID + "/" + name
				blocks = append(blocks, block{Layer: assets.layer, Priority: assets.priority, Kind: SourceData, ID: assetID, Content: jsonString(assets.data[name])})
				sources = append(sources, Source{Layer: assets.layer, ID: assetID, Revision: pack.Revision, Kind: SourceData})
			}
		}
	}
	return blocks, sources, nil
}
