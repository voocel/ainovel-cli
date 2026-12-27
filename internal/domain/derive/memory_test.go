package derive

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/domain/narrative"
)

func TestKnowledgeBeforeRewriteFollowsSourceChapters(t *testing.T) {
	book := longBook(22, 22)
	const topic = "event.knowledge_key"
	for _, n := range []int{22, 2, 21, 10} {
		book.Canon = append(book.Canon, model.CanonFact{ID: "key-" + chapterID(n), SubjectID: "hero", Kind: model.CanonEvent,
			Predicate: topic, Value: json.RawMessage(`"从邻居处听说钥匙丢了"`), SourceChapterID: chapterID(n)})
	}
	task := json.RawMessage(`{"chapter_plan_id":"plan-021","chapter_id":"ch-021","findings":["核对钥匙"]}`)
	assertSource := func(want int) {
		t.Helper()
		view, err := defaultPolicy.BuildModelView(book, &Epoch{Base: book}, model.OperationRewriteChapter, task)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(view.Context.KnowledgeBefore, []narrative.FactRef{{Subject: "主角", Predicate: topic, Chapter: want}}) {
			t.Fatalf("第 21 章改稿前的认知应来自第 %d 章，得到 %+v", want, view.Context.KnowledgeBefore)
		}
		if !slices.ContainsFunc(view.Context.Facts, func(f narrative.FactView) bool { return f.Chapter == want && f.Predicate == topic }) {
			t.Fatal("认知索引缺少对应事实")
		}
	}
	assertSource(10)
	book.Canon = book.Canon[:len(book.Canon)-1]
	book.Revision++
	assertSource(2)
}

func TestArcRecapUsesRecordedOutcomesOnlyOnce(t *testing.T) {
	book := longBook(20, 20)
	book.Compass = &model.Compass{Ending: "重逢", Threads: []model.StoryThread{{ID: "t1", Name: "归途", Question: "谁带他回家"}}}
	book.Plan[len(book.Plan)-1].Threads = []string{"t1"}
	for _, n := range []int{1, 11, 20} {
		book.Canon = append(book.Canon, model.CanonFact{ID: "result-" + chapterID(n), SubjectID: "hero", Kind: model.CanonEvent,
			Predicate: "event.chapter_outcome", Value: json.RawMessage(`"交出钥匙，失去开门的机会"`), SourceChapterID: chapterID(n)})
	}
	view, err := defaultPolicy.BuildModelView(book, nil, model.OperationRevisePlan, json.RawMessage(`{"existing_chapters":20}`))
	if err != nil {
		t.Fatal(err)
	}
	arc := view.Context.PreviousArc
	if arc == nil || arc.From != 11 || arc.Through != 20 {
		t.Fatalf("上一弧 = %+v", arc)
	}
	var outcomes []int
	for _, f := range arc.Outcomes {
		outcomes = append(outcomes, f.Chapter)
	}
	if !slices.Equal(arc.Unconfirmed, []string{"归途"}) {
		t.Fatalf("尚未确认的长线 = %v", arc.Unconfirmed)
	}
	if !slices.Equal(outcomes, []int{11, 20}) || slices.ContainsFunc(view.Context.Facts, func(f narrative.FactView) bool { return arc.includes(f.Chapter) }) {
		t.Fatalf("上一弧结果缺失或重复：%v", outcomes)
	}
}

func TestRepetitionUsesDistinctChaptersAndRespectsReviewScope(t *testing.T) {
	book := longBook(8, 8)
	for i, text := range []string{"窗纸轻颤。", "雨打在窗上。", "雨打在窗上。", "他攥紧了钥匙。", "屋里没人。", "又是夜里。", "他攥紧了钥匙，他攥紧了钥匙。窗纸轻颤。", "窗纸轻颤。"} {
		book.Manuscript[i].Blocks[0].Text = text
	}
	task := json.RawMessage(`{"chapter_ids":["ch-007"],"basis":{"documents":[{"ref":{"kind":"manuscript","id":"ch-007"},"revision":2}]}}`)
	view, err := defaultPolicy.BuildModelView(book, &Epoch{Base: book}, model.OperationReviewRange, task)
	if err != nil {
		t.Fatal(err)
	}
	got := view.Context.Repetitions
	if len(got) != 1 || got[0].Text != "他攥紧了钥匙" || !slices.Equal(got[0].Chapters, []int{4, 7}) {
		t.Fatalf("审阅只提示目标章涉及的跨章重复，得到 %+v", got)
	}
	book.Manuscript = book.Manuscript[:7]
	write, err := defaultPolicy.BuildModelView(book, &Epoch{Base: book}, model.OperationWriteChapter, writeTask(8))
	if err != nil {
		t.Fatal(err)
	}
	if hints := write.Context.Repetitions; len(hints) != 1 || !slices.Equal(hints[0].Chapters, []int{4, 7}) {
		t.Fatalf("写章只参考最近窗口，得到 %+v", hints)
	}
}
