package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/store"
)

func TestReplaceChapterBlockUsesStableID(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC)
	authorityStore, err := store.Open(ctx, filepath.Join(t.TempDir(), "ainovel.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer authorityStore.Close()
	run := model.CreationRun{
		ID: "run:book-1", ProjectID: "book-1",
		Goal: model.NovelGoal{TargetChapters: 1}.Goal(),
		Strategy: model.CreationRunStrategy{
			AutoRepairBudget: 1,
		},
		Preset: model.CreationRunPreset{Source: "test", Digest: "test-preset", Approval: model.ApprovalAuto},
		State:  model.RunRunning, CreatedAt: now, UpdatedAt: now,
	}
	if _, err := authorityStore.CreateCreationRun(ctx, run); err != nil {
		t.Fatalf("create run: %v", err)
	}
	input := json.RawMessage(`{"chapter_id":"chapter-1","chapter_plan_id":"chapter-plan-1","findings":["结尾仓促"]}`)
	operation := model.Operation{
		ID: "rewrite-1", Kind: model.OperationRewriteChapter,
		Target: model.AuthorityTarget{Kind: model.AuthorityProject, ID: "book-1"},
		State:  model.OperationQueued, RunID: run.ID,
		Snapshot: model.ExecutionSnapshot{
			Executor: "llm.agent@1", BaseRevision: 1, InputDigest: model.Digest(input),
			ConfigDigest: "execution-profile", ApprovalPolicy: model.ApprovalManual,
		},
		Input: input, CreatedAt: now, UpdatedAt: now,
	}
	if _, err := authorityStore.CreateOperation(ctx, operation); err != nil {
		t.Fatalf("create operation: %v", err)
	}
	claimed, err := authorityStore.ClaimNextOperation(ctx, "worker-1", time.Minute, now.Add(time.Second))
	if err != nil {
		t.Fatalf("claim operation: %v", err)
	}

	workspace := New(authorityStore)
	chapter := model.ManuscriptChapter{
		ID: "chapter-1", PlanNodeID: "chapter-plan-1", Number: 1, Author: model.AuthorAI,
		Blocks: []model.ManuscriptBlock{{ID: "p-1", Text: "旧段落"}, {ID: "p-2", Text: "保持不变"}},
	}
	artifact, err := workspace.PutChapter(ctx, operation.ID, Draft{Revision: 1, Chapter: chapter}, claimed.Attempt, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("put chapter: %v", err)
	}
	// 同一轮并行改两段：两次都基于同一次读取，都落下，互不覆盖。
	for i, edit := range []struct{ block, text string }{{"p-1", "新段落"}, {"p-2", "也改了"}} {
		if artifact, err = workspace.ReplaceChapterBlock(
			ctx, operation.ID, edit.block, edit.text, claimed.Attempt, now.Add(time.Duration(3+i)*time.Second),
		); err != nil {
			t.Fatalf("replace block %s: %v", edit.block, err)
		}
	}
	if artifact.Version != 3 {
		t.Fatalf("workspace version = %d, want 3", artifact.Version)
	}
	if _, err := workspace.EditChapterBlock(ctx, operation.ID, "p-1", "", "新段落", claimed.Attempt, now.Add(4*time.Second)); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("unchanged draft: %v", err)
	}
	// 按段落改是在原稿上改：照的作品版本不变。
	var updated Draft
	if err := json.Unmarshal(artifact.Content, &updated); err != nil {
		t.Fatalf("decode updated draft: %v", err)
	}
	if blocks := updated.Chapter.Blocks; updated.Revision != 1 || blocks[0].ID != "p-1" || blocks[0].Text != "新段落" || blocks[1].Text != "也改了" {
		t.Fatalf("updated draft = %#v", updated)
	}
	if _, err := workspace.ReplaceChapterBlock(
		ctx, operation.ID, "p-1", "过期实例", claimed.Attempt+1, now.Add(5*time.Second),
	); !errors.Is(err, model.ErrStateConflict) {
		t.Fatalf("stale attempt error = %v, want ErrStateConflict", err)
	}
	if _, err := workspace.ReplaceChapterBlock(
		ctx, operation.ID, "missing", "内容", claimed.Attempt, now.Add(6*time.Second),
	); !errors.Is(err, ErrBlockNotFound) {
		t.Fatalf("missing block error = %v, want ErrBlockNotFound", err)
	}
	if _, err := workspace.EditChapterBlock(ctx, operation.ID, "p-1", "段落", "", claimed.Attempt, now.Add(7*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.EditChapterBlock(ctx, operation.ID, "p-1", "段落", "错误", claimed.Attempt, now.Add(8*time.Second)); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("stale excerpt accepted: %v", err)
	}
	if draft, err := workspace.Chapter(ctx, operation.ID); err != nil || draft.Chapter.Blocks[0].Text != "新" {
		t.Fatalf("excerpt edit: %+v, %v", draft, err)
	}
	if _, err := workspace.EditChapterBlock(ctx, operation.ID, "p-1", "", "", claimed.Attempt, now.Add(9*time.Second)); err != nil {
		t.Fatal(err)
	}
	if draft, err := workspace.Chapter(ctx, operation.ID); err != nil || len(draft.Chapter.Blocks) != 1 || draft.Chapter.Blocks[0].ID != "p-2" {
		t.Fatalf("delete paragraph: %+v, %v", draft, err)
	}
}
