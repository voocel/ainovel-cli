package novel

import (
	"fmt"
	"slices"

	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// 题意、落点或核验类型改变后，旧裁定不再证明新问题。
func threadCheckID(t model.StoryThread, planID string) string {
	kind := "advance"
	if planID == t.Answer {
		kind = "answer"
	}
	return kind + ":" + model.Digest([]byte(t.ID + "\x00" + t.Question + "\x00" + planID))[:16]
}

func answerRequirements(compass *model.Compass, plans []model.PlanNode) []requirement {
	var list []requirement
	for _, t := range compass.Threads {
		if t.Answer == "" {
			continue
		}
		n := slices.IndexFunc(plans, func(p model.PlanNode) bool { return p.ID == t.Answer }) + 1
		list = append(list, requirement{
			Requirement: model.Requirement{
				ID:   threadCheckID(t, t.Answer),
				Text: fmt.Sprintf("第 %d 章回答「%s」：%s", n, t.Name, t.Question),
			},
			covers: func(number int) bool { return number == n }, end: n, answer: true,
		})
	}
	return list
}

// 仅为当前窗口的计划生成观察项，普通长线允许留白。
func (l reviewLedger) observations(chapters []string) []model.Requirement {
	if l.compass == nil {
		return nil
	}
	var list []model.Requirement
	for _, id := range chapters {
		n := l.numbers[id]
		plan := l.plans[n-1]
		for _, key := range plan.Threads {
			t, ok := l.compass.Thread(key)
			if !ok || t.Answer == plan.ID {
				continue
			}
			list = append(list, model.Requirement{
				ID: threadCheckID(t, plan.ID), Observation: true,
				Text: fmt.Sprintf("第 %d 章是否实质推进「%s」：%s？须有新信息、选择或局势变化，仅提及不算。", n, t.Name, t.Question),
			})
		}
	}
	return list
}

// ThreadEvidence 只读当前有效裁定，章纲引用本身不能证明正文已经推进。
func ThreadEvidence(project projectdoc.Snapshot, current map[string]*StoredVerdict) model.ThreadEvidence {
	if project.Compass == nil {
		return nil
	}
	written := manuscriptsByPlanNode(project.Manuscript)
	plans := model.ChapterPlansInOrder(project.Plan)
	evidence := make(model.ThreadEvidence)
	for _, t := range project.Compass.Threads {
		confirmed := func(planID string) bool {
			stored := current[written[planID].ID]
			return stored != nil && stored.Effective().CheckStatus(threadCheckID(t, planID)) == model.CheckSatisfied
		}
		result := model.ThreadResult{Answered: t.Answer != "" && confirmed(t.Answer)}
		for _, p := range slices.Backward(plans) {
			if p.ID == t.Answer && result.Answered || slices.Contains(p.Threads, t.ID) && confirmed(p.ID) {
				result.Advanced = p.ID
				break
			}
		}
		evidence[t.ID] = result
	}
	return evidence
}
