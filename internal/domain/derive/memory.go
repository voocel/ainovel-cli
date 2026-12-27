package derive

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/domain/narrative"
)

// 同一人物、同一话题只索引目标章开始前最近一次认知。窗口内获得的消息按原章保留。
func (s *selector) knowledgeAt(anchor int, entities []model.Entity) map[string]narrative.FactRef {
	if len(entities) == 0 {
		return nil
	}
	names := make(map[string]string)
	for _, e := range entities {
		if e.Kind == model.EntityCharacter {
			names[e.ID] = e.Name
		}
	}
	seen := make(map[model.CanonKey]bool)
	latest := make(map[string]narrative.FactRef)
	for i := anchor - 1; i >= 0; i-- {
		for _, id := range s.sourced[s.written[s.chapters[i].ID].ID] {
			fact := s.facts[id]
			name := names[fact.SubjectID]
			key := model.CanonKey{SubjectID: fact.SubjectID, Predicate: fact.Predicate}
			if name != "" && fact.IsKnowledge() && !seen[key] {
				seen[key] = true
				latest[id] = narrative.FactRef{Subject: name, Predicate: fact.Predicate, Chapter: i + 1}
			}
		}
	}
	return latest
}

// ArcRecap 只汇总上一完整弧的已入账变化，不把章纲预想当成结果。
type ArcRecap struct {
	From        int                  `json:"from"`
	Through     int                  `json:"through"`
	Outcomes    []narrative.FactView `json:"outcomes,omitempty"`
	Changes     []narrative.FactView `json:"changes,omitempty"`
	Unconfirmed []string             `json:"unconfirmed_threads,omitempty"`
}

func (s *selector) previousArc(anchor int) *ArcRecap {
	if anchor == 0 {
		return nil
	}
	arc := s.chapters[anchor-1].ParentID
	if anchor < len(s.chapters) && s.chapters[anchor].ParentID == arc {
		return nil
	}
	first := anchor - 1
	for first > 0 && s.chapters[first-1].ParentID == arc {
		first--
	}
	return &ArcRecap{From: first + 1, Through: anchor}
}

func (a *ArcRecap) includes(n int) bool { return n >= a.From && n <= a.Through }

func (a *ArcRecap) collect(context *StoryContext) {
	context.Facts = slices.DeleteFunc(context.Facts, func(f narrative.FactView) bool {
		if !a.includes(f.Chapter) {
			return false
		}
		if f.Predicate == "event.chapter_outcome" {
			a.Outcomes = append(a.Outcomes, f)
		} else {
			a.Changes = append(a.Changes, f)
		}
		return true
	})
	if context.Compass != nil {
		for _, t := range context.Compass.Threads {
			if a.includes(t.Planned) && t.Planned > t.Advanced && !t.Answered {
				a.Unconfirmed = append(a.Unconfirmed, t.Name)
			}
		}
	}
}

func (s *selector) indexKnowledge(known map[string]narrative.FactRef) error {
	var refs []narrative.FactRef
	for id, ref := range known {
		if _, ok := s.selected[canonRef(id).Key()]; ok {
			refs = append(refs, ref)
		}
	}
	slices.SortFunc(refs, func(a, b narrative.FactRef) int {
		return cmp.Or(b.Chapter-a.Chapter, strings.Compare(a.Subject, b.Subject), strings.Compare(a.Predicate, b.Predicate))
	})
	return includeHints(s, &s.knowledge, refs)
}

// 派生提示同样占用上下文预算，按展示顺序计入。
func includeHints[T any](s *selector, dst *[]T, items []T) error {
	for _, item := range items {
		data, err := json.Marshal(item)
		if err != nil {
			return err
		}
		cost := utf8.RuneCount(data) + 1
		if s.used+cost <= s.limit {
			*dst = append(*dst, item)
			s.used += cost
		}
	}
	return nil
}
