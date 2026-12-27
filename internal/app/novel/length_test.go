package novel

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/domain/creation"
	"github.com/voocel/ainovel-cli/internal/domain/model"
)

func TestInitialDraftChapterWords(t *testing.T) {
	intent := model.Intent{Premise: "写一部小说，采用单卷结构，每章约1200字。第三章发现证据。"}
	draft, err := InitialDraft(intent, nil, model.ApprovalAuto)
	if err != nil || draft.Intent.Premise != intent.Premise || len(draft.Directives) != 1 {
		t.Fatalf("draft = %+v, %v", draft, err)
	}
	d := draft.Directives[0]
	if low, high, ok := d.Constraints.Bounds(); !ok || low != 1080 || high != 1320 || d.Text != "每章约1200字" || !d.Covers(model.DirectiveTarget{ChapterNumber: 3}) {
		t.Fatalf("directive = %+v", d)
	}
	if _, err := InitialDraft(model.Intent{Premise: "每章1200字，每章3000字"}, nil, ""); err == nil {
		t.Fatal("conflicting targets accepted")
	}
}

func withCompass(project projectdoc.Snapshot) projectdoc.Snapshot {
	project.Compass = &model.Compass{Ending: "称帝"}
	return project
}

// closed 把夹具唯一的故事弧标为终章弧：蓝图收官（D98）。
func closed(project projectdoc.Snapshot) projectdoc.Snapshot {
	project.Plan = slices.Clone(project.Plan)
	project.Plan[1].Finale = true
	return project
}

// successorSuffix 是后继链的 ID 后缀；规划任务 ID 不得以它结尾，否则会被误认成后继。
var successorSuffix = regexp.MustCompile(`:r\d+$`)

func extendPlan(id string) stepWant {
	return stepWant{kind: model.OperationRevisePlan, id: id, check: func(t *testing.T, work creation.WorkItem) {
		input := work.Input.(model.RevisePlanInput)
		if input.ExistingChapters != 3 || input.FixedChapters != 0 || !strings.Contains(input.Goal, "这一弧多少章由你按故事走向决定") {
			t.Fatalf("extend input = %+v", input)
		}
		// 篇幅不预计：规划的说明里没有篇幅数字；照罗盘的走向展开，展开后修订走向，到终点才收官（D98）。
		if !strings.Contains(input.Goal, "不预计章数") || !strings.Contains(input.Goal, "roadmap") ||
			!strings.Contains(input.Goal, "当前卷的阶段讲完了才开新卷") || !strings.Contains(input.Goal, "终章弧（finale）") {
			t.Fatalf("extend goal = %s", input.Goal)
		}
		if successorSuffix.MatchString(work.ID) {
			t.Fatalf("plan id %q looks like a successor", work.ID)
		}
	}}
}

// 篇幅交给 AI（D98）：规划不指定章数，也不预计篇幅；蓝图没有终章弧就接着展开下一个故事弧，
// 标了终章弧即收官，按蓝图章数完成。规划任务 ID 只编码用户固定的章数。
func TestAILengthRollsUntilTheFinale(t *testing.T) {
	run := testRun(0, 2)
	first := []string{"chapter-i", "chapter-ii", "chapter-iii"}
	reviewed := Evidence{Verdicts: []StoredVerdict{storedTestVerdict("review-a", 1, first, nil)}}
	written := novelFixture(t, 3, 3)

	assertStep(t, novelFixture(t, 0, 0), run, Evidence{}, stepWant{kind: model.OperationDevelopPlan, id: "run:book:1:plan:f0",
		check: func(t *testing.T, work creation.WorkItem) {
			if input := work.Input.(model.DevelopPlanInput); input.FixedChapters != 0 ||
				!strings.Contains(input.Goal, "roadmap") || !strings.Contains(input.Goal, "第一卷、它的第一个故事弧与这一弧的全部章节") ||
				!strings.Contains(input.Goal, "终章弧（finale）") || !strings.Contains(input.Goal, "不预计章数") {
				t.Fatalf("develop input = %+v", input)
			}
		}})
	for _, c := range []struct {
		name    string
		project projectdoc.Snapshot
	}{
		{"missing compass", written},
		{"open phase extends", withCompass(written)},
	} {
		t.Run(c.name, func(t *testing.T) { assertStep(t, c.project, run, reviewed, extendPlan("run:book:1:plan:extend:3:f0")) })
	}

	// 收官章所在窗口必须对收官要求下结论；满足后完成，章数就是蓝图章数。
	finished := closed(withCompass(written))
	finale := finaleRequirement(finished, 3).ID
	next, err := Policy{}.Next(finished, run, reviewed)
	if err != nil || next.Work == nil || next.Work.Kind != model.OperationReviewRange {
		t.Fatalf("finale review = %#v, %v", next, err)
	}
	requirementWant(t, *next.Work, map[string]bool{finale: true})
	concluded := Evidence{Verdicts: []StoredVerdict{storedTestVerdict("review-a", 1, first, nil, check(finale, model.CheckSatisfied))}}
	assertStep(t, finished, run, concluded, stepWant{done: "全书 3 章完成并通过审阅"})

	// 续写：撤回终章弧后接着展开，文案点明第 3 章是已写成的结局。
	assertStep(t, withCompass(written), run, concluded, stepWant{kind: model.OperationRevisePlan, id: "run:book:1:plan:extend:3:f0:c",
		check: func(t *testing.T, work creation.WorkItem) {
			if goal := work.Input.(model.RevisePlanInput).Goal; !strings.Contains(goal, "第 3 章已作为全书结局写成，这是续写") ||
				!strings.Contains(goal, "compass.ending") {
				t.Fatalf("continuation goal = %q", goal)
			}
		}})
	if goal := func() string {
		next, _ := Policy{}.Next(withCompass(written), run, reviewed)
		return next.Work.Input.(model.RevisePlanInput).Goal
	}(); strings.Contains(goal, "续写") {
		t.Fatalf("an unconcluded window must not be treated as continuation: %q", goal)
	}
}

// 收官要求只覆盖末章：文案是终局方向加未回收伏笔，ID 随伏笔集合变化——新增伏笔后
// 旧的"满足"不再算数，回收后回到原身份；终局与伏笔都没有时不生成。
func TestFinaleRequirementTracksOpenThreads(t *testing.T) {
	project := withCompass(novelFixture(t, 5, 5))
	base := finaleRequirement(project, 5)
	if !base.covers(5) || base.covers(4) || base.end != 5 || !strings.Contains(base.Text, "称帝") {
		t.Fatalf("finale = %+v", base)
	}
	thread := model.CanonFact{ID: "jade-seal", Kind: model.CanonForeshadow, SubjectID: "hero",
		Predicate: "foreshadow.jade_seal", Value: json.RawMessage(`"玉玺下落"`)}
	project.Canon = append(project.Canon, thread)
	open := finaleRequirement(project, 5)
	if open.ID == base.ID || !strings.Contains(open.Text, "「主角」foreshadow.jade_seal：玉玺下落") || strings.Contains(open.Text, "jade-seal") {
		t.Fatalf("open thread finale = %+v", open)
	}
	project.Canon[len(project.Canon)-1].Resolved = true
	if resolved := finaleRequirement(project, 5); resolved.ID != base.ID {
		t.Fatalf("resolved thread must restore the finale identity: %s vs %s", resolved.ID, base.ID)
	}
	project.Compass = nil
	list, _ := requirements(project, 5)
	for _, r := range list {
		if strings.HasPrefix(r.ID, "book:finale:") {
			t.Fatalf("finale without ending or threads must be skipped: %+v", r)
		}
	}
}

// 长线（D91）同理：没有作答章的长线要结局回答，身份随长线的问题变化；定下作答章后回到原身份。
func TestFinaleRequirementAsksUnansweredStoryThreads(t *testing.T) {
	project := withCompass(novelFixture(t, 5, 5))
	base := finaleRequirement(project, 5)
	project.Compass.Threads = []model.StoryThread{{ID: "t1", Name: "王位", Question: "主角能否坐上王位"}}
	open := finaleRequirement(project, 5)
	if open.ID == base.ID || !strings.Contains(open.Text, "「王位」（主角能否坐上王位）") || strings.Contains(open.Text, "t1") {
		t.Fatalf("open story thread finale = %+v", open)
	}
	project.Compass.Threads[0].Question = "主角能否守住王位"
	if reworded := finaleRequirement(project, 5); reworded.ID == open.ID {
		t.Fatal("a reworded question must change the finale identity")
	}
	project.Compass.Threads[0].Answer = "chapter-plan-iiiii"
	if answered := finaleRequirement(project, 5); answered.ID != base.ID || strings.Contains(answered.Text, "王位") {
		t.Fatalf("answered thread must restore the finale identity: %+v", answered)
	}
}

// 续跑与工作台的篇幅口径：没有运行时交给 AI，收官前全书章数未知，收官后就是蓝图章数。
func TestLengthOfReadsTheRunAndTheFinale(t *testing.T) {
	project := withCompass(novelFixture(t, 3, 0))
	if got := LengthOf(project, nil); got != (Length{}) {
		t.Fatalf("open length = %+v", got)
	}
	if got := LengthOf(closed(project), nil); got != (Length{Closed: true, Final: 3}) {
		t.Fatalf("closed length = %+v", got)
	}
	run := testRun(8, 2)
	if got := LengthOf(project, &run); got != (Length{Fixed: 8, Final: 8}) {
		t.Fatalf("fixed run length = %+v", got)
	}
}

// AI 的收官不得让用户要求落空（D98）：作用域落在全书之外时等待用户，而不是跳过后完成；
// 固定篇幅是用户自己划的边界，照旧跳过。
func TestAIFinaleCannotDropUserRequirements(t *testing.T) {
	project := closed(withCompass(novelFixture(t, 3, 3)))
	project.Directives = []model.Directive{{ID: "d-death", Scope: "chapter_range:5-6", Text: "第五六章主角死亡", Status: model.DirectiveActive}}
	finale := finaleRequirement(project, 3).ID
	first := []string{"chapter-i", "chapter-ii", "chapter-iii"}
	concluded := Evidence{Verdicts: []StoredVerdict{storedTestVerdict("review-a", 1, first, nil, check(finale, model.CheckSatisfied))}}
	assertStep(t, project, testRun(0, 2), concluded, stepWant{wait: "要求「第五六章主角死亡」（作用域：第 5–6 章）因此落空"})
	assertStep(t, project, testRun(3, 2), concluded, stepWant{done: "全书 3 章完成并通过审阅"})
}

// 固定篇幅的规划说明交代边界：不超过固定章数，写到那一章的规划标出终章弧。
func TestFixedLengthPlanningNamesTheBoundary(t *testing.T) {
	assertStep(t, novelFixture(t, 0, 0), testRun(8, 2), Evidence{}, stepWant{kind: model.OperationDevelopPlan, id: "run:book:1:plan:f8",
		check: func(t *testing.T, work creation.WorkItem) {
			if input := work.Input.(model.DevelopPlanInput); input.FixedChapters != 8 ||
				!strings.Contains(input.Goal, "全书固定 8 章：蓝图不超过第 8 章。规划到第 8 章时系统自动标记最后一个故事弧为终章弧（finale）") {
				t.Fatalf("fixed develop input = %+v", input)
			}
		}})
}
