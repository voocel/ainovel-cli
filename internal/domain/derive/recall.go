package derive

import (
	"slices"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// 召回只看任务目标。共享大纲、衔接章和预读计划中的人物不扩大查询范围。
type eventFocus struct {
	entities []model.Entity
	threads  map[string]bool
	recent   map[string]bool
}

func (s *selector) eventFocus(f focus, window int) eventFocus {
	if f.book || f.planning {
		return eventFocus{}
	}
	q := eventFocus{threads: make(map[string]bool), recent: make(map[string]bool)}
	var text strings.Builder
	ids := make(map[string]bool)
	for _, target := range f.targets {
		var planID string
		switch target.Kind {
		case model.DocumentPlan:
			planID = target.ID
		case model.DocumentManuscript:
			ch := s.manuscripts[target.ID]
			planID = ch.PlanNodeID
			for _, block := range ch.Blocks {
				text.WriteString(block.Text)
				text.WriteByte('\n')
			}
			for _, dep := range ch.DependsOn {
				if dep.Kind == model.DocumentEntity {
					ids[dep.ID] = true
				}
			}
		case model.DocumentCanon:
			ids[s.facts[target.ID].SubjectID] = true
			continue
		}
		plan := s.chapters[s.position[planID]]
		text.WriteString(plan.Title + "\n" + plan.Summary + "\n" + plan.Turn + "\n")
		for _, id := range plan.Threads {
			q.threads[id] = true
		}
		for _, dep := range plan.DependsOn {
			if dep.Kind == model.DocumentEntity {
				ids[dep.ID] = true
			}
		}
	}
	for _, entity := range s.entities {
		if ids[entity.ID] || entity.MentionedIn(text.String()) {
			q.entities = append(q.entities, entity)
		}
	}
	for _, plan := range s.chapters[max(0, f.anchor-window):f.anchor] {
		for _, id := range s.sourced[s.written[plan.ID].ID] {
			if fact := s.facts[id]; fact.IsEvent() {
				q.recent[fact.SubjectID] = true
			}
		}
	}
	return q
}

// 同场人物、物件和共同长线增加相关性。近期连续登场的主角仅凭主体相同
// 不召回全部往事；久别重逢时则能凭主体直接找回历史。
func (q eventFocus) matches(fact model.CanonFact, source model.PlanNode) int {
	hits := 0
	subject := false
	text := string(fact.Value)
	for _, entity := range q.entities {
		dep := model.DocumentRef{Kind: model.DocumentEntity, ID: entity.ID}
		if entity.ID == fact.SubjectID {
			subject = true
			hits++
		} else if slices.Contains(fact.DependsOn, dep) || entity.MentionedIn(text) {
			hits++
		}
	}
	if hits == 0 {
		return 0
	}
	for _, id := range source.Threads {
		if q.threads[id] {
			hits++
		}
	}
	if hits == 1 && subject && q.recent[fact.SubjectID] {
		return 0
	}
	return hits
}
