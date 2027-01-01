package derive

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/domain/narrative"
)

func put(kind model.DocumentKind, id string, value any) model.Patch {
	content, _ := json.Marshal(value)
	return model.Patch{Document: model.DocumentRef{Kind: kind, ID: id}, Operation: model.PatchPut, Content: content}
}

func commit(revision model.Revision, patches ...model.Patch) model.ChangeSet {
	return model.ChangeSet{Proposal: model.Proposal{OperationID: "write", Patches: patches}, NewRevision: revision}
}

// layeredFixture 是写到第 1 章的书：第一个故事弧有 4 章，第二个故事弧有 1 章，长线「渡河」
// 由第 3 章推进。
func layeredFixture() ProjectContent {
	content := contextFixture()
	content.Revision = 2
	content.Compass = &model.Compass{Ending: "渡过大河", Threads: []model.StoryThread{{ID: "t1", Name: "渡河", Question: "能否渡河"}}}
	content.Plan[4].Threads = []string{"t1"}
	content.Plan = append(content.Plan,
		model.PlanNode{ID: "chapter-plan-4", Kind: model.PlanChapter, Turn: "转折", ParentID: "arc-1", Order: 4, Title: "第四章", Summary: "上船"},
		model.PlanNode{ID: "arc-2", Kind: model.PlanArc, ParentID: "volume-1", Order: 2, Title: "对岸", Summary: "新天地"},
		model.PlanNode{ID: "chapter-plan-5", Kind: model.PlanChapter, Turn: "转折", ParentID: "arc-2", Order: 5, Title: "第五章", Summary: "登岸"},
	)
	content.Manuscript = content.Manuscript[:1]
	return content
}

func TestProgressIsFrozenWithTaskAndKeptOutOfTheSharedBook(t *testing.T) {
	content := layeredFixture()
	content.Plan[2].Threads = []string{"t1"}
	task := model.WriteChapterInput{ChapterPlanID: "chapter-plan-2", Threads: model.ThreadEvidence{"t1": {}}}
	build := func() (ModelView, string) {
		t.Helper()
		raw, err := json.Marshal(task)
		if err != nil {
			t.Fatal(err)
		}
		key, err := defaultPolicy.ViewKey(model.OperationWriteChapter, raw)
		if err != nil {
			t.Fatal(err)
		}
		view, err := defaultPolicy.BuildModelView(content, &Epoch{Base: content}, model.OperationWriteChapter, raw)
		if err != nil {
			t.Fatal(err)
		}
		return view, key
	}
	before, oldKey := build()
	task.Threads["t1"] = model.ThreadResult{Advanced: "chapter-plan-1"}
	after, newKey := build()
	if oldKey == newKey || before.Context.Progress[0].Advanced != 0 || after.Context.Progress[0].Advanced != 1 {
		t.Fatalf("same revision, different verdicts: %+v / %+v", before.Context.Progress, after.Context.Progress)
	}
	if after.Book.Compass.Threads[0].Advanced != 0 || strings.Contains(string(after.Task), "chapter-plan-1") {
		t.Fatal("审阅进度进入了共享层或泄漏内部标识")
	}
}

func chapterText(id, plan string, number int, text string) model.ManuscriptChapter {
	return model.ManuscriptChapter{ID: id, PlanNodeID: plan, Number: number, Author: model.AuthorAI, Blocks: []model.ManuscriptBlock{{ID: "b1", Text: text}}}
}

// 同一故事弧里相邻的写章任务逐字共用全书层，弧层只在末尾追加；本章层只留前两层没有的内容。
func TestLayersShareTheBookAndAppendRecords(t *testing.T) {
	base := layeredFixture()
	second := chapterText("chapter-2", "chapter-plan-2", 2, "荒村正文")
	moved := model.CanonFact{ID: "hero-location", Kind: model.CanonState, SubjectID: "hero", Predicate: "state.location", Value: json.RawMessage(`"渡口"`), SourceChapterID: "chapter-2"}
	boatman := model.Entity{ID: "boatman", Kind: model.EntityCharacter, Name: "船夫"}
	r3 := commit(3, put(model.DocumentManuscript, second.ID, second), put(model.DocumentCanon, moved.ID, moved), put(model.DocumentEntity, boatman.ID, boatman))
	third := chapterText("chapter-3", "chapter-plan-3", 3, "河边正文")
	r4 := commit(4, put(model.DocumentManuscript, third.ID, third),
		model.Patch{Document: model.DocumentRef{Kind: model.DocumentCanon, ID: "villain-goal"}, Operation: model.PatchDelete})

	at3 := base
	at3.Revision = 3
	at3.Manuscript = append(slices.Clone(base.Manuscript), second)
	at3.Entities = append(slices.Clone(base.Entities), boatman)
	at3.Canon = slices.Clone(base.Canon)
	at3.Canon[0] = moved
	at4 := at3
	at4.Revision = 4
	at4.Manuscript = append(slices.Clone(at3.Manuscript), third)
	at4.Canon = slices.DeleteFunc(slices.Clone(at3.Canon), func(fact model.CanonFact) bool { return fact.ID == "villain-goal" })

	write := func(content ProjectContent, plan string, changes ...model.ChangeSet) ModelView {
		t.Helper()
		view, err := defaultPolicy.BuildModelView(content, &Epoch{Base: base, Changes: changes}, model.OperationWriteChapter, json.RawMessage(`{"chapter_plan_id":"`+plan+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	view3, view4 := write(at3, "chapter-plan-3", r3), write(at4, "chapter-plan-4", r3, r4)

	book3, _ := json.Marshal(view3.Book)
	book4, _ := json.Marshal(view4.Book)
	if string(book3) != string(book4) || strings.Contains(string(book3), `"written"`) {
		t.Fatalf("the book layer must stay byte-identical and unmarked:\n%s\n%s", book3, book4)
	}
	if thread := view3.Book.Compass.Threads[0]; thread != (narrative.ThreadView{Name: "渡河", Question: "能否渡河"}) {
		t.Fatalf("the book carries only the direction: %+v", thread)
	}
	first3, _ := json.Marshal(view3.Records)
	first4, _ := json.Marshal(view4.Records[:1])
	if len(view4.Records) != 2 || string(first3) != string(first4) {
		t.Fatalf("records must only append:\n%s\n%s", first3, first4)
	}
	record := view3.Records[0]
	if record.Chapter != 2 || record.Title != "第二章" || record.Revised || len(record.Entities) != 1 || record.Entities[0].Name != "船夫" ||
		len(record.Facts) != 1 || string(record.Facts[0].Value) != `"渡口"` || record.Facts[0].Chapter != 2 {
		t.Fatalf("record = %+v", record)
	}
	if removed := view4.Records[1].Removed; len(removed) != 1 || removed[0] != (narrative.FactRef{Subject: "反派", Predicate: "state.goal", Chapter: 1}) {
		t.Fatalf("removed = %+v", removed)
	}

	// 本章层：上一章正文与长线进度；前两层已给出的设定、本弧大纲不再重复，弧外的后续章纲照给。
	context := view3.Context
	if len(context.Chapters) != 1 || context.Chapters[0].Chapter != 2 || context.Compass != nil {
		t.Fatalf("chapter layer = %+v", context)
	}
	if len(context.Progress) != 1 || context.Progress[0] != (narrative.ThreadProgress{Name: "渡河", Next: 3}) {
		t.Fatalf("progress = %+v", context.Progress)
	}
	if slices.ContainsFunc(context.Facts, func(fact narrative.FactView) bool { return fact.Predicate == "state.location" }) ||
		len(context.Outline) != 1 || context.Outline[0].Arcs[0].Arc != 2 {
		t.Fatalf("the chapter layer repeats shared content: %+v", context)
	}
}

// 纪元只延续同一故事弧里的创作任务提交：规划、用户修改、别的故事弧的正文、删除正文与实体都开启新纪元。
func TestEpochContinuesOnlyThroughChapterCommits(t *testing.T) {
	plan := layeredFixture().Plan
	cases := map[string]struct {
		change model.ChangeSet
		want   bool
	}{
		"chapter":        {commit(3, put(model.DocumentManuscript, "chapter-2", chapterText("chapter-2", "chapter-plan-2", 2, "正文")), put(model.DocumentCanon, "f", model.CanonFact{})), true},
		"facts only":     {commit(3, put(model.DocumentCanon, "f", model.CanonFact{})), true},
		"other arc":      {commit(3, put(model.DocumentManuscript, "chapter-5", chapterText("chapter-5", "chapter-plan-5", 5, "正文"))), false},
		"planning":       {commit(3, put(model.DocumentPlan, "chapter-plan-4", plan[5])), false},
		"user decision":  {commit(3, put(model.DocumentApproval, model.SingletonDocumentID, model.ApprovalSetting{})), false},
		"delete chapter": {commit(3, model.Patch{Document: model.DocumentRef{Kind: model.DocumentManuscript, ID: "chapter-1"}, Operation: model.PatchDelete}), false},
		"delete entity":  {commit(3, model.Patch{Document: model.DocumentRef{Kind: model.DocumentEntity, ID: "boatman"}, Operation: model.PatchDelete}), false},
		"user edit":      {model.ChangeSet{Proposal: model.Proposal{Patches: []model.Patch{put(model.DocumentEntity, "hero", model.Entity{ID: "hero", Name: "陈渡"})}}, NewRevision: 3}, false},
	}
	for name, c := range cases {
		if got, err := Continues(c.change, "arc-1", plan); err != nil || got != c.want {
			t.Errorf("%s: continues = %v, %v", name, got, err)
		}
	}
}

// 任务在纪元内给实体改名：全书层仍是原名，弧层记录写明原名，两层合起来就是当前状态。
func TestRecordsNameTheRenamedEntity(t *testing.T) {
	base := layeredFixture()
	renamed := model.Entity{ID: "hero", Kind: model.EntityCharacter, Name: "陈渡"}
	current := base
	current.Revision = 3
	current.Entities = slices.Clone(base.Entities)
	current.Entities[0] = renamed
	view, err := defaultPolicy.BuildModelView(current, &Epoch{Base: base, Changes: []model.ChangeSet{commit(3, put(model.DocumentEntity, renamed.ID, renamed))}},
		model.OperationWriteChapter, json.RawMessage(`{"chapter_plan_id":"chapter-plan-2"}`))
	if err != nil {
		t.Fatal(err)
	}
	if entities := view.Records[0].Entities; len(entities) != 1 || entities[0].Name != "陈渡" || entities[0].RenamedFrom != "主角" {
		t.Fatalf("renamed entity = %+v", entities)
	}
}

// 弧层有界：累计记录超过上限，就从超出的那次提交重开纪元。
func TestEpochStartBoundsTheRecords(t *testing.T) {
	fact := func(size int) model.ChangeSet {
		return commit(3, model.Patch{Document: model.DocumentRef{Kind: model.DocumentCanon, ID: "f"}, Operation: model.PatchPut,
			Content: json.RawMessage(`"` + strings.Repeat("长", size) + `"`)})
	}
	half := defaultPolicy.Records/2 + 1
	if start := EpochStart([]model.ChangeSet{fact(10), fact(10), fact(10)}); start != 0 {
		t.Fatalf("small records start at %d", start)
	}
	if start := EpochStart([]model.ChangeSet{fact(half), fact(half), fact(half)}); start != 2 {
		t.Fatalf("overflowing records start at %d", start)
	}
}

// 分层任务必须带纪元，规划任务不分层。
func TestOnlyLayeredTasksTakeAnEpoch(t *testing.T) {
	content := layeredFixture()
	if _, err := defaultPolicy.BuildModelView(content, nil, model.OperationWriteChapter, json.RawMessage(`{"chapter_plan_id":"chapter-plan-2"}`)); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("writing without an epoch: %v", err)
	}
	if _, err := defaultPolicy.BuildModelView(content, &Epoch{Base: content}, model.OperationRevisePlan, json.RawMessage(`{"existing_chapters":5}`)); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("planning with an epoch: %v", err)
	}
}
