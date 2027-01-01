package novel

import (
	"slices"

	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// RepairHold 是自动修订用尽时仍阻塞推进的那一章及其当前依据。
type RepairHold struct {
	Chapter      model.ManuscriptChapter
	Plan         model.PlanNode
	Findings     []string
	Requirements []ChapterRequirement
}

func (p Policy) RepairHold(project projectdoc.Snapshot, run model.CreationRun, evidence Evidence) (*RepairHold, error) {
	_, held, err := p.next(project, run, evidence)
	return held, err
}

// Mark 是标记在案的一章（D94）：Repairs 是它用掉的自动修订次数。
type Mark struct {
	ChapterID string `json:"chapter_id"`
	Number    int    `json:"number"`
	Repairs   int    `json:"repairs"`
}

// Marks 是标记在案的章（D94）：只按审阅标准判的阻塞意见还在，自动修订已用尽，推进接着往下
// 走。与 Next 同一份裁定、预算与规则。
func (Policy) Marks(project projectdoc.Snapshot, run model.CreationRun, evidence Evidence) ([]Mark, error) {
	goal, err := model.DecodeNovelGoal(run.Goal)
	if err != nil {
		return nil, err
	}
	ledger := newReviewLedger(project, lengthOf(project, goal.TargetChapters).Final, evidence.Verdicts)
	var marks []Mark
	for _, number := range ledger.marked(repairable(run, evidence)) {
		id := ledger.chapters[number-1].ID
		marks = append(marks, Mark{ChapterID: id, Number: number, Repairs: evidence.Repairs[id]})
	}
	return marks, nil
}

// repairable 报告某章还有自动修订预算（D63）。
func repairable(run model.CreationRun, evidence Evidence) func(chapterID string) bool {
	return func(chapterID string) bool { return evidence.Repairs[chapterID] < run.Strategy.AutoRepairBudget }
}

// blockedChapter 是裁定要重写的 chapterID（为空取第一个阻塞章）与它的阻塞意见——参考意见
// 不值得一次返工，带上只会扩大改动面（D68）。章节已不在作品里时返回 nil。
func blockedChapter(project projectdoc.Snapshot, verdict model.ReviewVerdict, chapterID string) *RepairHold {
	byID, plans := manuscriptsByID(project.Manuscript), model.IndexPlan(project.Plan)
	for _, id := range verdict.BlockingChapters() {
		if chapterID != "" && id != chapterID {
			continue
		}
		chapter, ok := byID[id]
		if !ok {
			continue
		}
		plan, ok := plans[chapter.PlanNodeID]
		if !ok {
			continue
		}
		var findings []string
		for _, finding := range verdict.Findings {
			if finding.ChapterID == id && finding.Severity == model.FindingBlocking {
				findings = append(findings, finding.Note)
			}
		}
		return &RepairHold{Chapter: chapter, Plan: plan, Findings: findings}
	}
	return nil
}

// Rework 是一章待返工的依据（D78）：作用域命中它、入账晚于它正文最后一次变化的返工要求，
// 以及其中最晚的入账 Revision。
type Rework struct {
	Directives []model.Directive
	Revision   model.Revision
}

// ReworksDue 按正文章节 ID 列出待返工的章：重写之后正文更新，缺口自然关闭；审阅随后按
// 同一条要求核验。推导器与工作台共用这一条规则。
func ReworksDue(project projectdoc.Snapshot) map[string]Rework {
	var reworks []model.Directive
	for _, directive := range model.ActiveDirectives(project.Directives) {
		if directive.Rework {
			reworks = append(reworks, directive)
		}
	}
	plans := model.IndexPlan(project.Plan)
	due := make(map[string]Rework)
	for _, chapter := range project.Manuscript {
		written := project.Index[manuscriptRef(chapter.ID).Key()].Revision
		target := directiveTarget(plans, chapter.Number, chapter.PlanNodeID)
		for _, directive := range reworks {
			noted := project.Index[(model.DocumentRef{Kind: model.DocumentDirective, ID: directive.ID}).Key()].Revision
			if directive.Covers(target) && noted > written {
				rework := due[chapter.ID]
				rework.Directives, rework.Revision = append(rework.Directives, directive), max(rework.Revision, noted)
				due[chapter.ID] = rework
			}
		}
	}
	return due
}

// firstRework 是最靠前的待返工章；没有时 ok=false。
func firstRework(project projectdoc.Snapshot) (chapterSlot, Rework, bool) {
	due := ReworksDue(project)
	plans := model.IndexPlan(project.Plan)
	chapters := slices.Clone(project.Manuscript)
	slices.SortFunc(chapters, func(a, b model.ManuscriptChapter) int { return a.Number - b.Number })
	for _, chapter := range chapters {
		if rework, ok := due[chapter.ID]; ok {
			return chapterSlot{number: chapter.Number, plan: plans[chapter.PlanNodeID], chapterID: chapter.ID}, rework, true
		}
	}
	return chapterSlot{}, Rework{}, false
}
