package workbench

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/app/novel"
	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// 进行中环节要点名正在处理的章：审阅与重写的都是已入稿章节，不能笼统成种类文案。
func TestOperationPhaseNamesChaptersInFlight(t *testing.T) {
	project := projectdoc.Snapshot{
		Plan: []model.PlanNode{
			{ID: "p1", Kind: model.PlanChapter, Turn: "转折", Order: 1}, {ID: "p2", Kind: model.PlanChapter, Turn: "转折", Order: 2}, {ID: "p3", Kind: model.PlanChapter, Turn: "转折", Order: 3},
		},
		Manuscript: []model.ManuscriptChapter{
			{ID: "c1", PlanNodeID: "p1", Number: 1}, {ID: "c2", PlanNodeID: "p2", Number: 2}, {ID: "c3", PlanNodeID: "p3", Number: 3},
		},
	}
	const basis = `"basis":{"documents":[{"ref":{"kind":"manuscript","id":"c1"},"revision":3}]}`
	for _, tc := range []struct {
		kind               model.OperationKind
		input, phase, plan string
	}{
		{model.OperationReviewRange, `{"chapter_ids":["c1","c2","c3"],` + basis + `}`, "正在审阅第 1–3 章", ""},
		{model.OperationReviewRange, `{"chapter_ids":["c2"],` + basis + `}`, "正在审阅第 2 章", ""},
		{model.OperationReviewRange, `{"chapter_ids":["c1","c2","c3"],"reviewed":["c1","c3"],` + basis + `}`, "正在复审第 1–3 章", ""},
		{model.OperationRewriteChapter, `{"chapter_id":"c1","chapter_plan_id":"p1","findings":["称呼混用"]}`, "正在按意见重写第 1 章", "p1"},
		{model.OperationReworkChapter, `{"chapter_id":"c2","chapter_plan_id":"p2","directives":[{"id":"r","scope":"plan_node:p2","text":"重写","status":"active","rework":true}]}`, "正在按你的要求重写第 2 章", "p2"},
	} {
		if phase, plan := operationPhase(model.Operation{Kind: tc.kind, Input: []byte(tc.input)}, project); phase != tc.phase || plan != tc.plan {
			t.Errorf("%s: phase=%q plan=%q, want %q %q", tc.kind, phase, plan, tc.phase, tc.plan)
		}
	}
}

// 待确认方案用故事语言呈现并投进大纲：规模摘要、按卷弧章成树的大纲、人物名、设定句，
// 全程不露文档 ID；未过期的方案在大纲里标为 Proposed，过期的不投。
func TestPendingProposalReadsAsStoryAndPreviewsInOutline(t *testing.T) {
	put := func(kind model.DocumentKind, id string, value any) model.Patch {
		content, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return model.Patch{Document: model.DocumentRef{Kind: kind, ID: id}, Operation: model.PatchPut, Content: content}
	}
	volume := model.PlanNode{ID: "plan-volume-1", Kind: model.PlanVolume, Order: 1, Title: "雨城", Summary: "旧案重启"}
	arc := model.PlanNode{ID: "plan-arc-1", Kind: model.PlanArc, ParentID: volume.ID, Order: 1, Title: "来信", Summary: "无名信"}
	chapter := model.PlanNode{ID: "plan-chapter-1", Kind: model.PlanChapter, Turn: "转折", ParentID: arc.ID, Order: 1, Title: "来信", Summary: "陈渡收到信"}
	project := projectdoc.Snapshot{
		Plan:       []model.PlanNode{volume, arc, chapter},
		Entities:   []model.Entity{{ID: "entity-hero", Kind: model.EntityCharacter, Name: "陈渡"}},
		Manuscript: []model.ManuscriptChapter{{ID: "chapter-1", PlanNodeID: chapter.ID, Number: 1}},
	}
	revised := chapter
	revised.Summary = "陈渡收到信，认出笔迹"
	newArc := model.PlanNode{ID: "plan-arc-2", Kind: model.PlanArc, ParentID: volume.ID, Order: 2, Title: "对峙", Summary: "门后的人"}
	proposal := model.Proposal{Patches: []model.Patch{
		put(model.DocumentPlan, revised.ID, revised),
		put(model.DocumentPlan, newArc.ID, newArc),
		put(model.DocumentPlan, "plan-chapter-2", model.PlanNode{ID: "plan-chapter-2", Kind: model.PlanChapter, Turn: "转折", ParentID: newArc.ID, Order: 2, Title: "门后", Summary: "声音"}),
		put(model.DocumentPlan, "plan-chapter-3", model.PlanNode{ID: "plan-chapter-3", Kind: model.PlanChapter, Turn: "转折", ParentID: newArc.ID, Order: 3, Title: "旧友", Summary: "相认"}),
		put(model.DocumentEntity, "entity-su", model.Entity{ID: "entity-su", Kind: model.EntityCharacter, Name: "苏晚", Aliases: []string{"晚晚"}}),
		put(model.DocumentCanon, "fact-su", model.CanonFact{ID: "fact-su", Kind: model.CanonState, SubjectID: "entity-su", Predicate: "state.identity", Value: json.RawMessage(`"陈渡的旧友"`)}),
		put(model.DocumentCompass, model.SingletonDocumentID, model.Compass{Ending: "真相大白", Roadmap: []string{"旧友归来"}}),
		put(model.DocumentOverlay, model.SingletonDocumentID, map[string]string{}),
	}}

	view, err := proposalView(project, proposal.Patches)
	if err != nil {
		t.Fatal(err)
	}
	wantSummary := []string{"新增 1 个故事弧 · 2 章", "修订大纲 1 处", "新增人物地点 1 个", "设定 1 条", "其他变更 1 项"}
	if !slices.Equal(view.Summary, wantSummary) {
		t.Fatalf("summary = %q, want %q", view.Summary, wantSummary)
	}
	if len(view.Outline) != 1 || len(view.Outline[0].Arcs) != 2 || view.Outline[0].Arcs[0].Chapters[0].Summary != revised.Summary ||
		len(view.Outline[0].Arcs[1].Chapters) != 2 || view.Outline[0].Arcs[1].Chapters[1].Chapter != 3 {
		t.Fatalf("outline tree = %+v", view.Outline)
	}
	if len(view.Entities) != 1 || view.Entities[0].Name != "苏晚" || view.Facts[0] != (Fact{Kind: model.CanonState, Subject: "苏晚", Text: "陈渡的旧友"}) ||
		view.Compass == nil || view.Compass.Ending != "真相大白" || !slices.Equal(view.Other, []string{"书级创作规则"}) {
		t.Fatalf("view = %+v", view)
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"plan-", "entity-", "fact-", "overlay"} {
		if strings.Contains(string(encoded), id) {
			t.Fatalf("view leaks document id %q: %s", id, encoded)
		}
	}

	plan, proposed, err := proposedPlan(project.Plan, []model.Proposal{proposal})
	if err != nil {
		t.Fatal(err)
	}
	outline := buildOutline(plan, proposed, project.Manuscript, nil, "")
	var got []string
	for _, entry := range outline {
		got = append(got, fmt.Sprintf("%s#%d:%s:%t:%s", entry.Node.Title, entry.Number, entry.State, entry.Proposed, entry.Detail))
	}
	want := []string{
		"雨城#0::false:", "来信#0::false:", "来信#1:confirmed:true:",
		"对峙#0::true:", "门后#2:planned:true:方案待你确认", "旧友#3:planned:true:方案待你确认",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("outline = %q\nwant %q", got, want)
	}
	if outline[0].Volume != 1 || slices.ContainsFunc(outline[1:], func(entry OutlineNode) bool { return entry.Volume != 0 }) {
		t.Fatalf("only volumes carry their number: %+v", outline)
	}
	if plan, proposed, err = proposedPlan(project.Plan, nil); err != nil || len(plan) != 3 || len(proposed) != 0 {
		t.Fatalf("nothing pending projects nothing: plan=%d proposed=%d err=%v", len(plan), len(proposed), err)
	}
}

// 一章的依据：它推进的长线与答在这一章的长线；覆盖它的要求（意图、全书与本章要求）带着
// 当前裁定的结论，没审过的章没有结论；正文写在返工要求之前的章标出要按它重写；这一章记下
// 的设定用故事语言，正文改过的标待核验。
func TestChapterBriefsCarryCoveringRequirementsAndChecks(t *testing.T) {
	plan := []model.PlanNode{{ID: "v", Kind: model.PlanVolume, Order: 1, Title: "雨城"}}
	for i := 1; i <= 3; i++ {
		plan = append(plan, model.PlanNode{ID: fmt.Sprint("p", i), Kind: model.PlanChapter, Turn: "转折", ParentID: "v", Order: i, Title: fmt.Sprint("第", i, "章")})
	}
	plan[2].Threads = []string{"t2", "t1"}
	project := projectdoc.Snapshot{
		Plan: plan,
		Compass: &model.Compass{Ending: "找到姐姐", Threads: []model.StoryThread{
			{ID: "t1", Name: "姐姐", Question: "姐姐为何失踪", Answer: "p3"},
			{ID: "t2", Name: "钥匙", Question: "钥匙开哪扇门"},
		}},
		Intent:   model.Intent{Required: []string{"保持悬疑"}, Forbidden: []string{"主角死亡"}},
		Entities: []model.Entity{{ID: "hero", Kind: model.EntityCharacter, Name: "陈渡"}},
		Directives: []model.Directive{
			{ID: "d1", Scope: model.DirectiveScopeProject, Text: "每章结尾留钩子", Status: model.DirectiveActive},
			{ID: "d2", Scope: model.DirectiveScopeChapters(2, 2), Text: "门后的人不露脸", Status: model.DirectiveActive},
			{ID: "d3", Scope: model.DirectiveScopeChapters(1, 3), Text: "紧凑点", Status: model.DirectiveActive, Rework: true},
		},
		Manuscript: []model.ManuscriptChapter{{ID: "c1", PlanNodeID: "p1", Number: 1}, {ID: "c2", PlanNodeID: "p2", Number: 2}},
		Canon: []model.CanonFact{
			{ID: "f1", Kind: model.CanonState, SubjectID: "hero", Predicate: "state.job", Value: json.RawMessage(`"邮差"`), SourceChapterID: "c1"},
			{ID: "f2", Kind: model.CanonEvent, SubjectID: "hero", Predicate: "event.find_key", Value: json.RawMessage(`"捡到一把陌生的钥匙"`), SourceChapterID: "c2"},
		},
		// 第 2 章正文在 f2 入账之后改过：f2 待核验。
		// 返工要求 d3 在 revision 4 入账：第 1 章写在它之前，第 2 章之后改过。
		Index: projectdoc.DocumentIndex{
			model.DocumentRef{Kind: model.DocumentManuscript, ID: "c1"}.Key(): {Revision: 2},
			model.DocumentRef{Kind: model.DocumentCanon, ID: "f1"}.Key():      {Revision: 2},
			model.DocumentRef{Kind: model.DocumentManuscript, ID: "c2"}.Key(): {Revision: 5},
			model.DocumentRef{Kind: model.DocumentCanon, ID: "f2"}.Key():      {Revision: 3},
			model.DocumentRef{Kind: model.DocumentDirective, ID: "d3"}.Key():  {Revision: 4},
		},
	}
	var required string // 意图条目的核验项 ID 带原文摘要
	for _, r := range novel.RequirementsByChapter(project, 0)[1] {
		if r.Text == "保持悬疑" {
			required = r.ID
		}
	}
	window := &novel.StoredVerdict{Key: "review-1", Verdict: model.ReviewVerdict{ChapterIDs: []string{"c1", "c2"}, Checks: []model.RequirementCheck{
		{ID: required, Status: model.CheckSatisfied},
		{ID: "directive:d1", Status: model.CheckPending},
		{ID: "directive:d2", Status: model.CheckViolated},
	}}}
	current := map[string]*novel.StoredVerdict{"c1": window, "c2": window}
	briefs := chapterBriefs(project, 0, current, nil)
	if want := []BriefThread{{Name: "姐姐"}, {Name: "钥匙"}}; !slices.Equal(briefs[2].Threads, want) ||
		!slices.Equal(briefs[3].Threads, []BriefThread{{Name: "姐姐", Answer: true}}) || briefs[1].Threads != nil {
		t.Fatalf("threads = %+v / %+v / %+v", briefs[1].Threads, briefs[2].Threads, briefs[3].Threads)
	}

	line := func(r BriefRequirement) string {
		return fmt.Sprintf("%s|%s|%t|%s|%t", r.Text, r.Scope, r.Forbidden, r.Status, r.Rework)
	}
	var second, third []string
	for _, r := range briefs[2].Requirements {
		second = append(second, line(r))
	}
	for _, r := range briefs[3].Requirements {
		third = append(third, line(r))
	}
	if want := []string{
		"保持悬疑||false|satisfied|false", "主角死亡||true||false", "每章结尾留钩子||false|pending|false",
		"门后的人不露脸|第 2 章|false|violated|false", "紧凑点|第 1–3 章|false||false",
	}; !slices.Equal(second, want) {
		t.Fatalf("chapter 2 requirements = %q, want %q", second, want)
	}
	if want := []string{"保持悬疑||false||false", "主角死亡||true||false", "第 3 章回答「姐姐」：姐姐为何失踪||false||false", "每章结尾留钩子||false||false", "紧凑点|第 1–3 章|false||false"}; !slices.Equal(third, want) {
		t.Fatalf("an unreviewed chapter has no checks and only its covering requirements: %q", third)
	}
	// 那一窗判 pending、要求已在别处兑现：依据显示已满足；没审过的章仍为空。
	settled := chapterBriefs(project, 0, current, map[string]bool{"directive:d1": true})
	if hook := settled[2].Requirements[2]; hook.Text != "每章结尾留钩子" || hook.Status != model.CheckSatisfied || settled[3].Requirements[2].Status != "" {
		t.Fatalf("settled requirement = %+v / %+v", hook, settled[3].Requirements[2])
	}
	if first := briefs[1].Requirements; !first[len(first)-1].Rework {
		t.Fatalf("chapter 1 was written before the rework requirement: %+v", first)
	}
	if facts := briefs[2].Facts; len(facts) != 1 || facts[0].Fact != (Fact{Kind: model.CanonEvent, Subject: "陈渡", Text: "捡到一把陌生的钥匙"}) || !facts[0].Pending ||
		len(briefs[1].Facts) != 1 || briefs[1].Facts[0].Pending {
		t.Fatalf("facts = %+v / %+v", briefs[1].Facts, briefs[2].Facts)
	}
}
