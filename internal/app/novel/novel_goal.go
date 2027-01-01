package novel

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/domain/creation"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/domain/narrative"
)

// Policy 只根据作品快照和审阅证据推导下一步，读取和执行由外层负责。
type Policy struct{}

func (Policy) ValidateGoal(payload json.RawMessage) error {
	_, err := model.DecodeNovelGoal(model.CreationRunGoal{Kind: model.GoalNovel, Payload: payload})
	return err
}

// chapterSlot 是一章任务的定位：章号、章节计划，与已写的正文（写新章时为空）。
type chapterSlot struct {
	number    int
	plan      model.PlanNode
	chapterID string
}

func (c chapterSlot) label() string { return fmt.Sprintf("第 %d 章《%s》", c.number, c.plan.Title) }

// directives 是命中本章的用户要求（§4.9），随任务输入进入指令平面。
func (c chapterSlot) directives(project projectdoc.Snapshot) []model.Directive {
	return model.ActiveDirectivesFor(project.Directives, directiveTarget(model.IndexPlan(project.Plan), c.number, c.plan.ID))
}

// basis 是章节任务的基线（D51）：只钉住本章命中的要求作用域。
func (c chapterSlot) basis(project projectdoc.Snapshot) model.EvidenceBasis {
	return model.EvidenceBasis{Scopes: []model.ScopeBasis{directiveScope(project, directiveTarget(model.IndexPlan(project.Plan), c.number, c.plan.ID))}}
}

// upcoming 是还要规划或写的下一件事：write 非空是写这一章；否则是规划蓝图，covered 是已覆盖
// 的章数，0 即首次规划。
type upcoming struct {
	write         *chapterSlot
	previousArcID string
	covered       int
}

// Next 的顺序即小说的推进规则：主编的修改等用户确认时先停下（D77）→ 蓝图超出固定篇幅
// 先停下 → 事实缺口先核验（D41）→ 用户点名的返工（D78/D86）→ 审阅闸门（D62：写满一个窗口
// 先审、先审后扩，阻塞发现按预算重写，用尽后标记接着写、违反用户要求的等用户，到期要求
// 必须兑现）→ 完成契约（D29/§6.4）→ 写章或扩窗（D63：全书章数未知或蓝图未到末章时扩窗）。
func (p Policy) Next(project projectdoc.Snapshot, run model.CreationRun, evidence Evidence) (creation.Step, error) {
	step, _, err := p.next(project, run, evidence)
	return step, err
}

func (Policy) next(project projectdoc.Snapshot, run model.CreationRun, evidence Evidence) (creation.Step, *RepairHold, error) {
	goal, err := model.DecodeNovelGoal(run.Goal)
	if err != nil {
		return creation.Step{}, nil, err
	}
	if evidence.Change {
		return creation.Step{Wait: "主编提出的修改等你确认，确认或撤回后接着写"}, nil, nil
	}
	length := lengthOf(project, goal.TargetChapters)
	if planCount := len(model.ChapterPlansInOrder(project.Plan)); length.Fixed > 0 && planCount > length.Fixed {
		return creation.Step{Wait: fmt.Sprintf(
			"蓝图包含 %d 个有效章节节点，但篇幅固定为 %d 章；请先裁剪蓝图或调整篇幅",
			planCount, length.Fixed,
		)}, nil, nil
	}
	var work creation.WorkItem
	if gaps := CanonGaps(project); len(gaps) > 0 {
		// 事实缺口优先（§4.4 D41 / §4.5）：待核验事实与未入账章节先核验，
		// 旧事实不得继续指导后续创作与审阅。
		work = canonWork(run, gaps[0])
	} else if chapter, rework, ok := firstRework(project); ok {
		// 用户说已写的不满足：先按要求重写，审阅再核验它，不把旧正文带进后面的审阅与写作。
		work = reworkWork(project, run, chapter, rework)
	} else {
		// 完成契约（§6.4）：内容齐全（没有要写或要规划的）不等于完成，全书每章都要有基线
		// 仍成立的裁定、阻塞意见已消除或接受或标记在案（D94）、每项要求都已兑现；相干文档
		// 或要求再变化时旧证据随基线自动失效。
		ledger := newReviewLedger(project, length.Final, evidence.Verdicts).withPrior(evidence.Prior)
		through := length.Final
		next, unwritten := nextUpcoming(project, length)
		if unwritten {
			through = ledger.reviewedThrough(next)
		}
		// AI 的收官不得让用户要求落空（D63、D98）：固定篇幅是用户自己划的边界，AI 的收官
		// 不是——作用域落在全书之外的要求交给用户裁决，而不是静默跳过后完成。
		if length.Fixed == 0 && len(ledger.dropped) > 0 {
			directive := ledger.dropped[0]
			return creation.Step{Wait: fmt.Sprintf(
				"AI 让全书在第 %d 章收官，要求「%s」（作用域：%s）因此落空；请退役或调整这条要求，或让 AI 续写、固定更长的篇幅",
				length.Final, directive.Text, storyOf(project).DescribeScope(directive),
			)}, nil, nil
		}
		canRepair := repairable(run, evidence)
		step := ledger.gate(through, canRepair)
		switch {
		case step.blocked != nil:
			target := step.chapter
			if target == "" {
				target = repairTarget(*step.blocked, canRepair)
			}
			blocked := blockedChapter(project, *step.blocked, target)
			if blocked == nil {
				return creation.Step{Fail: "审阅发现指向了不存在的章节，需要人工检查"}, nil, nil
			}
			chapter := chapterSlot{number: blocked.Chapter.Number, plan: blocked.Plan, chapterID: blocked.Chapter.ID}
			if !canRepair(chapter.chapterID) {
				blocked.Requirements = chapterRequirements(ledger.reqs, chapter.number)
				return creation.Step{Wait: fmt.Sprintf(
					"第 %d 章《%s》自动修订了 %d 次仍没做到你的要求，等你决定：接受现状，或跟主编说怎么改",
					chapter.number, chapter.plan.Title, evidence.Repairs[chapter.chapterID],
				)}, blocked, nil
			}
			work = rewriteWork(project, run, chapter, blocked.Findings, step.blocked.Revision)
		case step.review != nil:
			if work, err = reviewWork(project, run, ledger, step); err != nil {
				return creation.Step{}, nil, err
			}
		case !unwritten:
			if marked := ledger.marked(canRepair); len(marked) > 0 {
				return creation.Step{Done: fmt.Sprintf("全书 %d 章完成；%s自动修订后仍有审阅意见，已标记", length.Final, chapterList(marked))}, nil, nil
			}
			return creation.Step{Done: fmt.Sprintf("全书 %d 章完成并通过审阅", length.Final)}, nil, nil
		case next.write != nil:
			if wait, ok := next.boundaryPause(project, goal); ok {
				return wait, nil, nil
			}
			work = writeWork(project, run, *next.write, ThreadEvidence(project, ledger.current))
		case next.covered == 0:
			// 首次规划就要为用户已经提的要求安排落点：开书时给的大纲、蓝图等确认时提的要求。
			work = planWork(run, length, ledger.pending(0))
		default:
			work = extendWork(run, length, ledger, next.covered, ThreadEvidence(project, ledger.current))
		}
	}
	return creation.Step{Work: &work}, nil, nil
}

// chapterList 把章号写成「第 3、7 章」。
func chapterList(numbers []int) string {
	parts := make([]string, len(numbers))
	for i, number := range numbers {
		parts[i] = strconv.Itoa(number)
	}
	return "第 " + strings.Join(parts, "、") + " 章"
}

// reviewedThrough 是开始下一件事前必须审过的章数（D62/D67）：写第 n 章前审完已封口的
// 窗口（蓝图一次铺满也按容量分窗审），扩窗前审完已覆盖章节。
func (l reviewLedger) reviewedThrough(next upcoming) int {
	if next.write != nil {
		return l.settledThrough(next.write.number - 1)
	}
	return next.covered
}

// nextUpcoming 是还要规划或写的下一件事；全书章数已知（用户固定或已收官）、蓝图恰好
// 覆盖它且每章都有正文时没有（ok=false）。队列为空不等于完成，完成还要审阅（D29/D63）。
func nextUpcoming(project projectdoc.Snapshot, length Length) (upcoming, bool) {
	plans := model.ChapterPlansInOrder(project.Plan)
	if len(plans) == 0 {
		return upcoming{}, true
	}
	// 先写满当前窗口再扩窗（§6.3）：窗口审阅意见要能流进下一段规划。
	covered := len(plans)
	if length.Final > 0 {
		covered = min(covered, length.Final)
	}
	written := manuscriptsByPlanNode(project.Manuscript)
	for index, plan := range plans[:covered] {
		if _, ok := written[plan.ID]; !ok {
			next := upcoming{write: &chapterSlot{number: index + 1, plan: plan}}
			if index > 0 {
				next.previousArcID = plans[index-1].ParentID
			}
			return next, true
		}
	}
	if length.Final == 0 || covered < length.Final {
		return upcoming{covered: covered}, true
	}
	return upcoming{}, false
}

// 只在新章派发前比较相邻章纲。扩窗可能仍在同一弧内，完本没有下一章。
func (next upcoming) boundaryPause(project projectdoc.Snapshot, goal model.NovelGoal) (creation.Step, bool) {
	chapter := next.write
	if goal.PauseAfter == "" || chapter.number == 1 || goal.ResumeAt == chapter.plan.ID ||
		next.previousArcID == chapter.plan.ParentID {
		return creation.Step{}, false
	}
	plans := model.IndexPlan(project.Plan)
	section := plans[next.previousArcID]
	label := "故事弧"
	if goal.PauseAfter == model.PlanVolume {
		if section.ParentID == plans[chapter.plan.ParentID].ParentID {
			return creation.Step{}, false
		}
		section = plans[section.ParentID]
		label = "卷"
	}
	goal.ResumeAt = chapter.plan.ID
	resume := goal.Goal()
	return creation.Step{
		Wait:       fmt.Sprintf("%s《%s》已写完。审读后继续创作，将从%s开始", label, section.Title, chapter.label()),
		ResumeGoal: &resume,
	}, true
}

// storyOf 是作品的故事索引：交给模型或用户的文字用章号、名称指称，不露文档 ID（D66）。
func storyOf(project projectdoc.Snapshot) *narrative.Story {
	return narrative.New(narrative.Content{Compass: project.Compass, Plan: project.Plan, Entities: project.Entities, Canon: project.Canon, Manuscript: project.Manuscript})
}

func manuscriptsByID(manuscript []model.ManuscriptChapter) map[string]model.ManuscriptChapter {
	byID := make(map[string]model.ManuscriptChapter, len(manuscript))
	for _, chapter := range manuscript {
		byID[chapter.ID] = chapter
	}
	return byID
}

func manuscriptsByPlanNode(manuscript []model.ManuscriptChapter) map[string]model.ManuscriptChapter {
	byPlan := make(map[string]model.ManuscriptChapter, len(manuscript))
	for _, chapter := range manuscript {
		byPlan[chapter.PlanNodeID] = chapter
	}
	return byPlan
}
