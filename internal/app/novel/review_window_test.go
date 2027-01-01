package novel

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/domain/creation"
	"github.com/voocel/ainovel-cli/internal/domain/derive"
	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// requirementFixture 在小说快照上加意图条目与各类作用域的要求。
// 夹具意图条目在核验项里的 ID。
var (
	intentRequired  = intentRequirementID("required", 0, "主角登场")
	intentForbidden = intentRequirementID("forbidden", 0, "感情线")
)

func requirementFixture(t *testing.T, plans, written int) projectdoc.Snapshot {
	t.Helper()
	project := novelFixture(t, plans, written)
	project.Intent.Required = []string{"主角登场"}
	project.Intent.Forbidden = []string{"感情线"}
	project.Intent.EndingDirection = "称帝"
	project.Directives = []model.Directive{
		{ID: "d-arc", Scope: "plan_node:arc-1", Text: "弧一压住节奏", Status: model.DirectiveActive},
		{ID: "d-empty", Scope: "plan_node:arc-9", Text: "弧九换视角", Status: model.DirectiveActive},
		{ID: "d-late", Scope: "from_chapter:9", Text: "第九章起换地图", Status: model.DirectiveActive},
		{ID: "d-range", Scope: "chapter_range:2-3", Text: "第二三章下雨", Status: model.DirectiveActive},
	}
	return project
}

func check(id, status string) model.RequirementCheck {
	return model.RequirementCheck{ID: id, Status: status}
}

func TestThreadProgressUsesReviewedProse(t *testing.T) {
	project := withCompass(novelFixture(t, 3, 3))
	thread := model.StoryThread{ID: "t1", Name: "归途", Question: "谁带他回家", Answer: project.Plan[4].ID}
	project.Compass.Threads = []model.StoryThread{thread}
	var ids []string
	for i, chapter := range project.Manuscript {
		project.Plan[i+2].Threads = []string{thread.ID}
		ids = append(ids, chapter.ID)
	}
	run := testRun(6, 2)
	next := func(verdicts ...StoredVerdict) creation.WorkItem {
		t.Helper()
		step, err := (Policy{}).Next(project, run, Evidence{Verdicts: verdicts})
		if err != nil || step.Work == nil {
			t.Fatalf("next = %+v, %v", step, err)
		}
		return *step.Work
	}
	input := next().Input.(model.ReviewRangeInput)
	if len(input.Requirements) != 4 || !input.Requirements[0].Settle || !input.Requirements[0].RequireQuote || !input.Requirements[1].Observation || !input.Requirements[2].Observation || input.Requirements[3].ID != premiseCheck("故事").ID {
		t.Fatalf("window = %+v", input.Requirements)
	}
	answer, first, second := input.Requirements[0].ID, input.Requirements[1].ID, input.Requirements[2].ID
	if err := input.AdmitsFinding(model.ReviewFinding{ChapterID: ids[0], Requirement: answer, Severity: model.FindingBlocking}); err == nil {
		t.Fatal("作答缺失不应让同一窗口的其他章返工")
	}
	old := storedTestVerdict("old", 1, ids, nil, check(first, model.CheckSatisfied), check(second, model.CheckPending))
	evidence := ThreadEvidence(project, CurrentVerdicts([]StoredVerdict{old}))
	if got := evidence[thread.ID]; got.Advanced != project.Plan[2].ID || got.Answered {
		t.Fatalf("提及和预定作答都不能算进展: %+v", got)
	}
	if work := next(old); work.Kind != model.OperationReviewRange {
		t.Fatalf("漏审作答须补审: %+v", work)
	}
	pass := storedTestVerdict("pass", 2, ids, nil, check(first, model.CheckSatisfied), check(second, model.CheckPending), check(answer, model.CheckSatisfied))
	plan := next(old, pass).Input.(model.RevisePlanInput)
	if got := plan.Threads[thread.ID]; got.Advanced != thread.Answer || !got.Answered {
		t.Fatalf("规划未收到作答证据: %+v", got)
	}
	fail := storedTestVerdict("fail", 3, ids, []model.ReviewFinding{{ChapterID: ids[2], Severity: model.FindingBlocking, Requirement: answer, Note: "没有回答"}}, check(answer, model.CheckViolated))
	if work := next(pass, fail); work.Kind != model.OperationRewriteChapter || work.Input.(model.RewriteChapterInput).ChapterID != ids[2] {
		t.Fatalf("未兑现的作答应修改对应章: %+v", work)
	}
	project.Compass.Threads[0].Question = "他们为何离家"
	if work := next(pass); work.Kind != model.OperationReviewRange {
		t.Fatalf("题意变化后须重新核验: %+v", work)
	}
}

func requirementEnds(list []requirement, _ []model.Directive) map[string]int {
	ends := make(map[string]int, len(list))
	for _, r := range list {
		ends[r.ID] = r.end
	}
	return ends
}

// 作用域末章：章号作用域立即确定；plan_node 作用域要等蓝图覆盖全书；全书内没有章节的跳过。
// 全书章数未知（D63）：全书与起始章作用域末章未定、照样投递，章号区间自带末章，没有收官要求。
func TestRequirementScopesAndEnds(t *testing.T) {
	assertEnds := func(t *testing.T, got, want map[string]int) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("ends = %v, want %v", got, want)
		}
		for id, end := range want {
			if value, ok := got[id]; !ok || value != end {
				t.Fatalf("%s end = %d (present %v), want %d; all = %v", id, value, ok, end, got)
			}
		}
	}
	project := requirementFixture(t, 3, 3)
	assertEnds(t, requirementEnds(requirements(project, 5)), map[string]int{
		intentRequired: 5, intentForbidden: 5, finaleRequirement(project, 5).ID: 5,
		"directive:d-arc": 0, "directive:d-empty": 0, "directive:d-range": 3,
	})
	assertEnds(t, requirementEnds(requirements(project, 0)), map[string]int{
		intentRequired: 0, intentForbidden: 0,
		"directive:d-arc": 0, "directive:d-empty": 0, "directive:d-late": 0, "directive:d-range": 3,
	})
	// 作用域落在全书之外的用户要求单列出来，由推导器按篇幅来源处理。
	if _, dropped := requirements(project, 5); len(dropped) != 1 || dropped[0].ID != "d-late" {
		t.Fatalf("dropped = %+v, want d-late", dropped)
	}
	complete := requirementEnds(requirements(requirementFixture(t, 5, 3), 5))
	if complete["directive:d-arc"] != 5 {
		t.Fatalf("complete blueprint must settle the plan-scoped end: %v", complete)
	}
	if _, ok := complete["directive:d-empty"]; ok {
		t.Fatalf("plan-scoped requirement without chapters must be skipped once the blueprint is complete: %v", complete)
	}
}

// 各章依据的“已兑现”与闸门同一口径：同窗后来审出 pending，更早的 satisfied 仍算数；
// 只在别的章节范围判过满足，同样算兑现。
func TestSatisfiedRequirementsFollowTheGate(t *testing.T) {
	project := requirementFixture(t, 5, 5)
	first := []string{"chapter-i", "chapter-ii", "chapter-iii"}
	last := []string{"chapter-iiii", "chapter-iiiii"}
	satisfied := SatisfiedRequirements(project, 5, []StoredVerdict{
		storedTestVerdict("review-a", 1, first, nil,
			check(intentRequired, model.CheckSatisfied), check("directive:d-range", model.CheckSatisfied)),
		storedTestVerdict("review-c", 3, first, nil,
			check(intentRequired, model.CheckPending), check("directive:d-range", model.CheckSatisfied)),
		storedTestVerdict("review-b", 2, last, nil,
			check(intentRequired, model.CheckPending), check("directive:d-arc", model.CheckPending)),
	})
	if !satisfied[intentRequired] || !satisfied["directive:d-range"] || satisfied["directive:d-arc"] || len(satisfied) != 2 {
		t.Fatalf("satisfied = %v, want the intent entry and directive:d-range", satisfied)
	}
}

func TestTimedPremiseFollowsChapterAndReview(t *testing.T) {
	project := novelFixture(t, 12, 12)
	project.Intent.Premise = "第三章让她取得物证。母亲相信父亲，第七章之前她不能知道物证。第10章才揭开谜底。第十二章必须交代代价。"
	for i := range project.Manuscript {
		project.Manuscript[i].Blocks[0].Text = "正文"
	}
	ledger := newReviewLedger(project, 12, nil)
	for start, end := range map[int]int{0: 6, 6: 9} {
		if ids, closed := ledger.chunk(start, 12); !closed || len(ids) != end-start {
			t.Fatalf("审阅应截止第 %d 章，得到 %v，封口 %v", end, ids, closed)
		}
	}
	scope := []string{ledger.chapters[2].ID, ledger.chapters[6].ID}
	input := model.ReviewRangeInput{ChapterIDs: scope, Requirements: ledger.window(scope)}
	for _, req := range input.Requirements {
		if !strings.Contains(req.Text, "母亲相信父亲") {
			continue
		}
		if !slices.Equal(req.ChapterIDs, scope[:1]) || input.AdmitsFinding(model.ReviewFinding{ChapterID: scope[1], Severity: model.FindingBlocking, Requirement: req.ID}) == nil {
			t.Fatalf("timing issue attached to wrong chapter: %+v", req)
		}
	}
	for _, tc := range []struct {
		n     int
		want  string
		count int
	}{{3, "母亲相信父亲", 3}, {6, "不能知道", 2}, {7, "才揭开", 1}, {10, "才揭开", 1}, {12, "交代代价", 1}} {
		checks := ledger.window([]string{ledger.chapters[tc.n-1].ID})
		if !slices.ContainsFunc(checks, func(r model.Requirement) bool { return strings.Contains(r.Text, tc.want) }) ||
			len(checks) != tc.count+1 || slices.ContainsFunc(checks, func(r model.Requirement) bool { return !r.Settle }) {
			t.Fatalf("chapter %d: checks=%v", tc.n, checks)
		}
	}
}

func TestDeadlineAndFinaleAreCheckedSeparately(t *testing.T) {
	project := novelFixture(t, 12, 12)
	project.Intent.Premise = "第七章之前必须找到船票。结尾必须交代渡船是否靠岸、父亲为何签字、弟弟的下落，并让她付出代价。"
	ledger := newReviewLedger(project, 12, nil)
	first, deadline, last := ledger.chapters[0].ID, ledger.chapters[5].ID, ledger.chapters[11].ID
	if ledger.window([]string{first})[0].Settle || !ledger.window([]string{deadline})[0].Settle {
		t.Fatal("期限内允许等待，到期必须核验")
	}
	brief := RequirementsByChapter(project, 12)[12]
	checks := ledger.window([]string{ledger.chapters[10].ID, last})
	if len(brief) != 4 || len(checks) != 5 {
		t.Fatalf("终章约定未逐项进入工作台和审阅任务 %v %v", brief, checks)
	}
	for i, item := range brief {
		r := checks[i]
		if r.ID != item.ID || r.AnswerChapterID != last || !r.RequireQuote || !r.Settle {
			t.Fatalf("未按终章原文独立核验 %+v", r)
		}
	}
}

func requirementWant(t *testing.T, work creation.WorkItem, settle map[string]bool) {
	t.Helper()
	input := work.Input.(model.ReviewRangeInput)
	got := make(map[string]bool, len(input.Requirements))
	settle[premiseCheck("故事").ID] = true
	for _, r := range input.Requirements {
		got[r.ID] = r.Settle
	}
	if len(got) != len(settle) {
		t.Fatalf("requirements = %+v, want settle %v", input.Requirements, settle)
	}
	for id, want := range settle {
		if value, ok := got[id]; !ok || value != want {
			t.Fatalf("requirement %s settle = %v (present %v), want %v; all = %+v", id, value, ok, want, input.Requirements)
		}
	}
}

// Settle 规则：禁止项每窗必判；其余要求由作用域末章所在窗口兑现，已在别处满足的不强迫末窗重判。
func TestReviewWindowSettlesDueRequirements(t *testing.T) {
	run := testRun(5, 2)
	first := []string{"chapter-i", "chapter-ii", "chapter-iii"}
	last := []string{"chapter-iiii", "chapter-iiiii"}
	firstChecks := func(required string) []model.RequirementCheck {
		return []model.RequirementCheck{
			check(intentRequired, required), check(intentForbidden, model.CheckSatisfied),
			check("directive:d-arc", model.CheckSatisfied), check("directive:d-range", model.CheckSatisfied),
		}
	}
	project := requirementFixture(t, 5, 5)
	finale := finaleRequirement(project, 5).ID

	t.Run("first window delivers what it can see", func(t *testing.T) {
		next, err := Policy{}.Next(project, run, Evidence{})
		if err != nil || next.Work == nil {
			t.Fatalf("next = %#v, %v", next, err)
		}
		requirementWant(t, *next.Work, map[string]bool{
			intentRequired: false, intentForbidden: true, "directive:d-arc": false, "directive:d-range": true,
		})
	})
	t.Run("final window settles what is still open", func(t *testing.T) {
		evidence := Evidence{Verdicts: []StoredVerdict{storedTestVerdict("review-a", 1, first, nil, firstChecks(model.CheckPending)...)}}
		next, err := Policy{}.Next(project, run, evidence)
		if err != nil || next.Work == nil || next.Work.Input.(model.ReviewRangeInput).ChapterIDs[0] != "chapter-iiii" {
			t.Fatalf("next = %#v, %v", next, err)
		}
		requirementWant(t, *next.Work, map[string]bool{
			intentRequired: true, intentForbidden: true, finale: true, "directive:d-arc": false,
		})
	})
	t.Run("already satisfied elsewhere is not forced on the final window", func(t *testing.T) {
		evidence := Evidence{Verdicts: []StoredVerdict{storedTestVerdict("review-a", 1, first, nil, firstChecks(model.CheckSatisfied)...)}}
		next, err := Policy{}.Next(project, run, evidence)
		if err != nil || next.Work == nil {
			t.Fatalf("next = %#v, %v", next, err)
		}
		requirementWant(t, *next.Work, map[string]bool{
			intentRequired: false, intentForbidden: true, finale: true, "directive:d-arc": false,
		})
	})

	lastChecks := []model.RequirementCheck{
		check(intentRequired, model.CheckPending), check(intentForbidden, model.CheckSatisfied),
		check(finale, model.CheckSatisfied), check("directive:d-arc", model.CheckSatisfied),
	}
	t.Run("covered but unmet requirement re-reviews its closing window", func(t *testing.T) {
		evidence := Evidence{Verdicts: []StoredVerdict{
			storedTestVerdict("review-a", 1, first, nil, firstChecks(model.CheckPending)...),
			storedTestVerdict("review-b", 2, last, nil, lastChecks...),
		}}
		next, err := Policy{}.Next(project, run, evidence)
		if err != nil || next.Work == nil || next.Work.Kind != model.OperationReviewRange {
			t.Fatalf("next = %#v, %v", next, err)
		}
		input := next.Work.Input.(model.ReviewRangeInput)
		// 窗口正文都已审过（D68）：跟审只为兑现要求，不重新挑刺。
		if !slices.Equal(input.ChapterIDs, last) || !slices.Equal(input.Reviewed, last) {
			t.Fatalf("settle review = %+v, want window and reviewed %v", input, last)
		}
		requirementWant(t, *next.Work, map[string]bool{
			intentRequired: true, intentForbidden: true, finale: false, "directive:d-arc": false,
		})
		// ID 标识完整输入：必须下结论的再审与先前的窗口审阅不撞 ID。
		earlier := slices.Clone(input.Requirements)
		for i := range earlier {
			earlier[i].Settle = earlier[i].ID == intentForbidden
		}
		if next.Work.ID == reviewOperationID(run.ID, 2, model.ReviewRangeInput{ChapterIDs: last, Requirements: earlier}) {
			t.Fatal("settle review must not reuse the earlier review id")
		}
	})
	// 复核反例：同窗后来又审出 pending，更早的 satisfied 仍是有效证据（正文未变），不再二次派发末窗。
	t.Run("satisfied evidence is monotonic", func(t *testing.T) {
		evidence := Evidence{Verdicts: []StoredVerdict{
			storedTestVerdict("review-a", 1, first, nil, firstChecks(model.CheckSatisfied)...),
			storedTestVerdict("review-c", 3, first, nil, firstChecks(model.CheckPending)...),
			storedTestVerdict("review-b", 2, last, nil, lastChecks...),
		}}
		assertStep(t, project, run, evidence, stepWant{done: "全书 5 章完成并通过审阅"})
	})
}

// 扩窗携带仍待兑现的要求：已兑现的、禁止项、收官要求与作用域已收尾的都不带。
func TestExtendCarriesPendingRequirements(t *testing.T) {
	project := requirementFixture(t, 3, 3)
	first := []string{"chapter-i", "chapter-ii", "chapter-iii"}
	evidence := Evidence{Verdicts: []StoredVerdict{storedTestVerdict("review-a", 1, first, nil,
		check(intentRequired, model.CheckPending), check(intentForbidden, model.CheckSatisfied),
		check("directive:d-arc", model.CheckSatisfied), check("directive:d-range", model.CheckSatisfied),
	)}}
	assertStep(t, project, testRun(5, 1), evidence, stepWant{
		kind: model.OperationRevisePlan, id: "run:book:1:plan:extend:3:f5",
		check: func(t *testing.T, work creation.WorkItem) {
			got := work.Input.(model.RevisePlanInput).PendingRequirements
			if !slices.Equal(got, []string{"主角登场", "弧九换视角（作用域：大纲中尚不存在的节点）"}) {
				t.Fatalf("pending requirements = %v", got)
			}
		},
	})
}

// 首次规划也带上用户已经提的要求（开书时给的大纲、蓝图等确认时说的），规划据此安排落点；
// 禁止项与作用域落在全书之外的不带。
func TestDevelopCarriesPendingRequirements(t *testing.T) {
	assertStep(t, requirementFixture(t, 0, 0), testRun(5, 1), Evidence{}, stepWant{
		kind: model.OperationDevelopPlan, id: "run:book:1:plan:f5",
		check: func(t *testing.T, work creation.WorkItem) {
			got := work.Input.(model.DevelopPlanInput).PendingRequirements
			if !slices.Equal(got, []string{
				"主角登场", "弧一压住节奏（作用域：第 1 个故事弧《弧一》）", "弧九换视角（作用域：大纲中尚不存在的节点）", "第二三章下雨（作用域：第 2–3 章）",
			}) {
				t.Fatalf("pending requirements = %v", got)
			}
		},
	})
}

// 审阅基线钉住窗口正文与衔接章，不钉 Canon（D62）：事实原地更新不会废掉旧窗口。
func TestReviewBasisPinsSeamButNotCanon(t *testing.T) {
	project := novelFixture(t, 5, 5)
	keys := func(chapters []string) []string {
		basis, err := ReviewBasis(project, chapters)
		if err != nil {
			t.Fatal(err)
		}
		var refs []string
		for _, document := range basis.Documents {
			refs = append(refs, document.Ref.Key())
			if document.Ref.Kind == model.DocumentCanon {
				t.Fatalf("review basis pins canon %s", document.Ref.Key())
			}
		}
		return refs
	}
	if refs := keys([]string{"chapter-iiii", "chapter-iiiii"}); !slices.Contains(refs, "manuscript:chapter-iii") {
		t.Fatalf("later window must pin its seam chapter: %v", refs)
	}
	manuscripts := 0
	for _, key := range keys([]string{"chapter-i", "chapter-ii", "chapter-iii"}) {
		if strings.HasPrefix(key, "manuscript:") {
			manuscripts++
		}
	}
	if manuscripts != 3 {
		t.Fatalf("first window has no seam, pinned %d manuscripts", manuscripts)
	}
}

// sizedFixture 让前 len(runes) 章已写，各章正文按给定字符数铺开。
func sizedFixture(t *testing.T, plans int, runes ...int) projectdoc.Snapshot {
	t.Helper()
	project := novelFixture(t, plans, len(runes))
	for i, n := range runes {
		project.Manuscript[i].Blocks[0].Text = strings.Repeat("字", n)
	}
	return project
}

func reviewOf(chapters ...string) stepWant {
	return stepWant{kind: model.OperationReviewRange, id: reviewOperationID("run:book:1", 2, fixtureReview(chapters)), check: func(t *testing.T, work creation.WorkItem) {
		if got := work.Input.(model.ReviewRangeInput).ChapterIDs; !slices.Equal(got, chapters) {
			t.Fatalf("review chapters = %v, want %v", got, chapters)
		}
	}}
}

// 审阅窗口按容量切（D67）：规划章数由 AI 定，窗口不再固定 N 章。正文合计装得下就同窗；
// 写下一章前，已封口的窗口（再添一章按最长章估计就放不下，或遇到已审章节）先审，
// 未封口的尾窗等扩窗或完成前再审。
func TestReviewWindowsFollowCapacity(t *testing.T) {
	run := testRun(0, 2)
	budget := derive.ReviewTextBudget
	short, quarter, half := budget/10, budget/4, budget/2+1
	for _, c := range []struct {
		name    string
		project projectdoc.Snapshot
		want    stepWant
	}{
		{"short chapters keep writing past three", sizedFixture(t, 6, short, short, short, short),
			stepWant{kind: model.OperationWriteChapter, id: "run:book:1:chapter:chapter-plan-iiiii"}},
		{"a full window is reviewed before the next chapter", sizedFixture(t, 6, quarter, quarter, quarter, quarter),
			reviewOf("chapter-i", "chapter-ii", "chapter-iii", "chapter-iiii")},
		{"long chapters close the window early", sizedFixture(t, 6, half, half),
			reviewOf("chapter-i")},
		{"a chapter beyond capacity is a window of its own", sizedFixture(t, 3, budget+1),
			reviewOf("chapter-i")},
		{"extending reviews the open tail", sizedFixture(t, 4, short, short, short, short),
			reviewOf("chapter-i", "chapter-ii", "chapter-iii", "chapter-iiii")},
	} {
		t.Run(c.name, func(t *testing.T) { assertStep(t, c.project, run, Evidence{}, c.want) })
	}

	// 已审前缀照常过闸：尾窗未封口时，前缀里到期未兑现的要求仍交给覆盖其末章的窗口再审。
	project := requirementFixture(t, 6, 4)
	for i := range project.Manuscript {
		project.Manuscript[i].Blocks[0].Text = strings.Repeat("字", short)
	}
	first := []string{"chapter-i", "chapter-ii", "chapter-iii"}
	prefix := Evidence{Verdicts: []StoredVerdict{storedTestVerdict("review-a", 1, first, nil)}}
	next, err := Policy{}.Next(project, run, prefix)
	if err != nil || next.Work == nil || next.Work.Kind != model.OperationReviewRange {
		t.Fatalf("due requirement step = %#v, %v", next, err)
	}
	input := next.Work.Input.(model.ReviewRangeInput)
	settled := slices.ContainsFunc(input.Requirements, func(r model.Requirement) bool { return r.ID == "directive:d-range" && r.Settle })
	if !slices.Equal(input.ChapterIDs, first) || !slices.Equal(input.Reviewed, first) || !settled {
		t.Fatalf("due requirement must re-review its window while the tail stays open: %+v", input)
	}
	satisfied := Evidence{Verdicts: []StoredVerdict{storedTestVerdict("review-a", 1, first, nil, check("directive:d-range", model.CheckSatisfied))}}
	assertStep(t, project, run, satisfied, stepWant{kind: model.OperationWriteChapter, id: "run:book:1:chapter:chapter-plan-iiiii"})
}

// 一段规划跨多个审阅窗口时，扩窗从后往前逐窗带上审阅意见，合计不超过意见容量；
// 最后一窗的意见总是带上（D67）。
func TestExtendCarriesNotesAcrossWindows(t *testing.T) {
	run := testRun(0, 2)
	project := novelFixture(t, 6, 6)
	first := []string{"chapter-i", "chapter-ii", "chapter-iii"}
	last := []string{"chapter-iiii", "chapter-iiiii", "chapter-iiiiii"}
	noted := func(key string, at int, chapters []string, note string) StoredVerdict {
		return storedTestVerdict(key, at, chapters,
			[]model.ReviewFinding{{ChapterID: chapters[0], Severity: model.FindingNote, Note: note}})
	}
	notes := func(want ...string) stepWant {
		return stepWant{kind: model.OperationRevisePlan, id: "run:book:1:plan:extend:6:f0", check: func(t *testing.T, work creation.WorkItem) {
			if got := work.Input.(model.RevisePlanInput).ReviewNotes; !slices.Equal(got, want) {
				t.Fatalf("review notes = %q, want %q", got, want)
			}
		}}
	}
	long := strings.Repeat("长", derive.PlanNotesBudget)
	assertStep(t, project, run, Evidence{Verdicts: []StoredVerdict{noted("review-a", 1, first, "节奏偏慢"), noted("review-b", 2, last, "动机要更明确")}},
		notes("节奏偏慢", "动机要更明确"))
	assertStep(t, project, run, Evidence{Verdicts: []StoredVerdict{noted("review-a", 1, first, long), noted("review-b", 2, last, "动机要更明确")}},
		notes("动机要更明确"))
	assertStep(t, project, run, Evidence{Verdicts: []StoredVerdict{noted("review-a", 1, first, "节奏偏慢"), noted("review-b", 2, last, long)}},
		notes(long))
}

// splitArc 把第 from 章起的章节计划挂到新故事弧 arc-2 下。
func splitArc(t *testing.T, project projectdoc.Snapshot, from int) projectdoc.Snapshot {
	t.Helper()
	project.Plan = append(slices.Clone(project.Plan), model.PlanNode{ID: "arc-2", Kind: model.PlanArc, ParentID: "volume-1", Order: 2, Title: "弧二", Summary: "转折"})
	for i := range project.Plan {
		node := &project.Plan[i]
		if node.Kind == model.PlanChapter && node.Order >= from {
			node.ParentID = "arc-2"
		}
	}
	for _, node := range project.Plan {
		content, err := json.Marshal(node)
		if err != nil {
			t.Fatal(err)
		}
		if err := project.Index.Add(model.DocumentVersion{Document: model.DocumentRef{Kind: model.DocumentPlan, ID: node.ID}, Revision: 2, Content: content}); err != nil {
			t.Fatal(err)
		}
	}
	return project
}

// 故事弧是规划与审阅的单位（D67）：窗口不跨弧，写进下一弧前先审完上一弧；
// 扩窗只带刚写完那一弧的审阅意见。
func TestReviewWindowsFollowArcs(t *testing.T) {
	run := testRun(0, 2)
	short := derive.ReviewTextBudget / 10
	arc := []string{"chapter-i", "chapter-ii", "chapter-iii"}
	assertStep(t, splitArc(t, sizedFixture(t, 6, short, short, short), 4), run, Evidence{}, reviewOf(arc...))

	spanning := splitArc(t, sizedFixture(t, 4, short, short, short, short), 3)
	assertStep(t, spanning, run, Evidence{}, reviewOf("chapter-i", "chapter-ii"))
	firstArc := Evidence{Verdicts: []StoredVerdict{storedTestVerdict("review-a", 1, []string{"chapter-i", "chapter-ii"}, nil)}}
	assertStep(t, spanning, run, firstArc, reviewOf("chapter-iii", "chapter-iiii"))

	last := []string{"chapter-iiii", "chapter-iiiii", "chapter-iiiiii"}
	noted := func(key string, at int, chapters []string, note string) StoredVerdict {
		return storedTestVerdict(key, at, chapters,
			[]model.ReviewFinding{{ChapterID: chapters[0], Severity: model.FindingNote, Note: note}})
	}
	assertStep(t, splitArc(t, novelFixture(t, 6, 6), 4), run,
		Evidence{Verdicts: []StoredVerdict{noted("review-a", 1, arc, "节奏偏慢"), noted("review-b", 2, last, "动机要更明确")}},
		stepWant{kind: model.OperationRevisePlan, id: "run:book:1:plan:extend:6:f0", check: func(t *testing.T, work creation.WorkItem) {
			if got := work.Input.(model.RevisePlanInput).ReviewNotes; !slices.Equal(got, []string{"动机要更明确"}) {
				t.Fatalf("review notes = %q, want only the last arc", got)
			}
		}})
}
