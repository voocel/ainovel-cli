package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

func TestLibrarySummaryCountsLatestLiveChapters(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	target := model.AuthorityTarget{Kind: model.AuthorityProject, ID: "long-book"}
	intent := json.RawMessage(`{"premise":"雨夜来信"}`)
	patches := []model.Patch{
		{Document: model.DocumentRef{Kind: model.DocumentIntent, ID: "root"}, Operation: model.PatchPut, Content: intent},
		// 已规划章数只数 chapter 节点：卷弧不算。
		{Document: model.DocumentRef{Kind: model.DocumentPlan, ID: "arc-1"}, Operation: model.PatchPut, Content: json.RawMessage(`{"id":"arc-1","kind":"arc","parent_id":"v","order":1,"title":"弧","summary":"s"}`)},
		{Document: model.DocumentRef{Kind: model.DocumentPlan, ID: "c-1"}, Operation: model.PatchPut, Content: json.RawMessage(`{"id":"c-1","kind":"chapter","turn":"转折","parent_id":"arc-1","order":1,"title":"章","summary":"s"}`)},
		{Document: model.DocumentRef{Kind: model.DocumentPlan, ID: "c-2"}, Operation: model.PatchPut, Content: json.RawMessage(`{"id":"c-2","kind":"chapter","turn":"转折","parent_id":"arc-1","order":2,"title":"章","summary":"s"}`)},
	}
	body, _ := json.Marshal(map[string]string{"text": strings.Repeat("雨夜来信", 500)})
	for i := 1; i <= 500; i++ {
		patches = append(patches, model.Patch{Document: model.DocumentRef{Kind: model.DocumentManuscript, ID: fmt.Sprint(i)}, Operation: model.PatchPut, Content: body})
	}
	if _, err := commitTestProposal(ctx, s, testChange("initial", target, 0, patches...)); err != nil {
		t.Fatal(err)
	}
	revisions := []model.Patch{{Document: model.DocumentRef{Kind: model.DocumentManuscript, ID: "1"}, Operation: model.PatchPut, Content: body}, {Document: model.DocumentRef{Kind: model.DocumentManuscript, ID: "2"}, Operation: model.PatchDelete}}
	if _, err := commitTestProposal(ctx, s, testChange("revision", target, 1, revisions...)); err != nil {
		t.Fatal(err)
	}
	summaries, err := s.ListProjectSummaries(ctx, operationTime())
	if err != nil || len(summaries) != 1 || summaries[0].Written != 499 || summaries[0].Planned != 2 ||
		string(summaries[0].Intent) != string(intent) || summaries[0].Closed {
		t.Fatalf("summary = %+v, %v", summaries, err)
	}
	// 收官看终章弧的最新版本：标上即收官，撤回后不再读到旧版本（D98）。
	arc := func(finale bool) model.Patch {
		content, _ := json.Marshal(model.PlanNode{ID: "arc-1", Kind: model.PlanArc, ParentID: "v", Order: 1, Title: "弧", Summary: "s", Finale: finale})
		return model.Patch{Document: model.DocumentRef{Kind: model.DocumentPlan, ID: "arc-1"}, Operation: model.PatchPut, Content: content}
	}
	for revision, finale := range []bool{true, false} {
		if _, err := commitTestProposal(ctx, s, testChange(fmt.Sprint("finale-", finale), target, model.Revision(revision+2), arc(finale))); err != nil {
			t.Fatal(err)
		}
		if summaries, err = s.ListProjectSummaries(ctx, operationTime()); err != nil || summaries[0].Closed != finale {
			t.Fatalf("summary with finale=%v: %+v, %v", finale, summaries, err)
		}
	}
}

// 运行标着进行中不等于有人在写：只有持着未过期租约的任务才算此刻在写。
func TestLibrarySummaryReportsWritingOnlyWhileLeaseHolds(t *testing.T) {
	s := openOperationStore(t)
	ctx := context.Background()
	now := operationTime()
	target := model.AuthorityTarget{Kind: model.AuthorityProject, ID: "book-1"}
	intent := model.Patch{Document: model.DocumentRef{Kind: model.DocumentIntent, ID: "root"}, Operation: model.PatchPut, Content: json.RawMessage(`{"premise":"雨夜来信"}`)}
	if _, err := commitTestProposal(ctx, s, testChange("initial", target, 0, intent)); err != nil {
		t.Fatal(err)
	}
	writing := func(at time.Time) bool {
		t.Helper()
		summaries, err := s.ListProjectSummaries(ctx, at)
		if err != nil || len(summaries) != 1 {
			t.Fatalf("summaries = %+v, %v", summaries, err)
		}
		return summaries[0].Writing
	}
	if _, err := s.CreateOperation(ctx, testOperation("op", 1, now)); err != nil {
		t.Fatal(err)
	}
	if writing(now) {
		t.Fatal("a queued task is not writing")
	}
	if _, err := s.ClaimNextOperation(ctx, "worker-1", time.Minute, now); err != nil {
		t.Fatal(err)
	}
	if !writing(now) || writing(now.Add(2*time.Minute)) {
		t.Fatal("writing must follow the lease")
	}
}
