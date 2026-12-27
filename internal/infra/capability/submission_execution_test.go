package capability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
	"github.com/voocel/ainovel-cli/internal/infra/store"
	"github.com/voocel/ainovel-cli/internal/infra/workspace"
	"github.com/voocel/litellm"
	"github.com/voocel/litellm/litellmtest"
)

func TestRuntimePersistsSubmissionFailureAndRetainsDraft(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, op := runningWriterWithDraft(t, ctx)
	// 第四次调用越出脚本：守卫没拦住就会以别的错误收场。
	var replies []litellmtest.Reply
	for i := 1; i <= 3; i++ {
		replies = append(replies, callReply(fmt.Sprintf("submit-%d", i), prompt.ToolProposalSubmit,
			json.RawMessage(`{"reason":"提交","facts":[{"subject":"路人","predicate":"event.arrival","value":"抵达"}]}`)))
	}
	llm := litellmtest.New(replies...)
	r := boundRuntime(s, testChat(llm))
	_, err := r.Execute(ctx, op)
	if !errors.Is(err, model.ErrSubmissionBlocked) || model.FailureCodeFor(err) != model.FailureSubmissionBlocked || !strings.Contains(err.Error(), "连续 3 次") || !strings.Contains(err.Error(), "实体「路人」不存在") || len(llm.Requests()) != 3 {
		t.Fatalf("failure was hidden or loop continued: calls=%d err=%v", len(llm.Requests()), err)
	}
	if ctx.Err() != nil {
		t.Fatal("submission guard cancelled its caller")
	}
	artifact, err := s.GetWorkspaceArtifact(ctx, op.ID, workspace.ChapterKey)
	if err != nil || artifact.Version != 1 {
		t.Fatalf("draft lost: %+v %v", artifact, err)
	}
	// 三次被拒的提交都是工具报错，写入时计入尝试摘要（D59、D72）。
	attempts, err := s.ListOperationAttempts(ctx, op.ID)
	if err != nil || len(attempts) != 1 || attempts[0].ToolErrors != 3 {
		t.Fatalf("tool errors were not counted: %+v %v", attempts, err)
	}
}

func TestRepeatedStopWithoutToolProgress(t *testing.T) {
	ctx := t.Context()
	s, op := runningWriterWithDraft(t, ctx)
	stop := litellmtest.Text("无法提交，请检查草稿。")
	llm := litellmtest.New(stop, stop)
	_, err := boundRuntime(s, testChat(llm)).Execute(ctx, op)
	if !errors.Is(err, model.ErrSubmissionBlocked) || len(llm.Requests()) != 2 {
		t.Fatalf("calls=%d error=%v", len(llm.Requests()), err)
	}
}

func TestSubmissionErrorStopsAndResumesFromDraft(t *testing.T) {
	ctx := t.Context()
	s, op := runningWriterWithDraft(t, ctx)
	llm := litellmtest.New(callReply("bad", prompt.ToolProposalSubmit,
		json.RawMessage(`{"reason":"提交","facts":[{"subject":"路人","predicate":"event.arrival","value":"抵达"}]}`)),
		litellmtest.Text("工具错误：无法提交"))
	r := boundRuntime(s, testChat(llm))
	_, err := r.Execute(ctx, op)
	if !errors.Is(err, model.ErrSubmissionBlocked) || !strings.Contains(err.Error(), "实体「路人」不存在") || len(llm.Requests()) != 2 {
		t.Fatalf("calls=%d error=%v", len(llm.Requests()), err)
	}
	if _, err := s.FailOperation(ctx, op.ID, op.Attempt, model.FailureCodeFor(err), err.Error(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	op.Attempt++
	history, cause, err := r.restoreMessages(ctx, op)
	if err != nil || len(history) != 0 || !strings.Contains(cause, "路人") {
		t.Fatalf("recovered %d messages, cause=%s, err=%v", len(history), cause, err)
	}
	if _, err := s.GetWorkspaceArtifact(ctx, op.ID, workspace.ChapterKey); err != nil {
		t.Fatal(err)
	}
}

// 模型没提交就想停：提醒它继续，而不是以"没有 Proposal"收场；每次回应的用量都计入尝试摘要。
func TestRuntimeRemindsToSubmitBeforeStopping(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, op := runningWriterWithDraft(t, ctx)
	stop := litellmtest.Text("草稿写好了。")
	stop.Usage = litellm.Usage{InputTokens: 10, OutputTokens: 3}
	submit := callReply("submit-existing", prompt.ToolProposalSubmit,
		json.RawMessage(`{"reason":"完成","facts":[{"subject":"主角","predicate":"event.arrival","value":"抵达山门"}]}`))
	submit.Usage = litellm.Usage{InputTokens: 20, OutputTokens: 5}
	llm := litellmtest.New(stop, submit)
	outcome, err := boundRuntime(s, testChat(llm)).Execute(ctx, op)
	if err != nil || outcome.Proposal == nil {
		t.Fatalf("outcome = %+v, %v", outcome, err)
	}
	requests := llm.Requests()
	if len(requests) != 2 {
		t.Fatalf("the model was not reminded to submit: %d requests", len(requests))
	}
	if reminder := requestText(requests[1].Messages[len(requests[1].Messages)-1]); !strings.Contains(reminder, "任务尚未形成 Proposal") || strings.Contains(reminder, "只有思考") {
		t.Fatalf("reminder = %q", reminder)
	}
	// 提醒前后的两次回复都记下用量：随各自的消息并入尝试摘要，加起来是这次执行的全部。
	attempts, err := s.ListOperationAttempts(ctx, op.ID)
	if err != nil || len(attempts) != 1 || attempts[0].Usage != (model.Usage{Input: 30, Output: 8}) || attempts[0].ToolErrors != 0 {
		t.Fatalf("attempts = %+v, %v", attempts, err)
	}
}

// 思考被截断的回复只有思考、没有正文也没有工具调用：提醒点明这一点，让模型接着分析调工具，
// 而不是从头重新审题。
func TestRuntimeRemindsATruncatedThoughtToContinue(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, op := runningWriterWithDraft(t, ctx)
	thought := litellmtest.Respond(litellm.ReasoningBlock{Text: "先核对第一章的大纲，再看草稿里"})
	submit := callReply("submit-existing", prompt.ToolProposalSubmit,
		json.RawMessage(`{"reason":"完成","facts":[{"subject":"主角","predicate":"event.arrival","value":"抵达山门"}]}`))
	llm := litellmtest.New(thought, submit)
	if outcome, err := boundRuntime(s, testChat(llm)).Execute(ctx, op); err != nil || outcome.Proposal == nil {
		t.Fatalf("outcome = %+v, %v", outcome, err)
	}
	requests := llm.Requests()
	if len(requests) != 2 {
		t.Fatalf("the model was not reminded: %d requests", len(requests))
	}
	if reminder := requestText(requests[1].Messages[len(requests[1].Messages)-1]); !strings.Contains(reminder, "只有思考、没有输出") || !strings.Contains(reminder, "任务尚未形成 Proposal") {
		t.Fatalf("reminder = %q", reminder)
	}
}

// 模型一直调工具不交稿：一次执行到 taskTurns 回合就停，不按默认的 100 回合空转。
func TestRuntimeStopsAtTheTurnLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, op := runningWriterWithDraft(t, ctx)
	replies := make([]litellmtest.Reply, taskTurns+1)
	for i := range replies {
		replies[i] = callReply(fmt.Sprintf("read-%d", i), prompt.ToolWorkspaceRead, json.RawMessage(`{}`))
	}
	llm := litellmtest.New(replies...)
	if _, err := boundRuntime(s, testChat(llm)).Execute(ctx, op); err == nil || len(llm.Requests()) != taskTurns {
		t.Fatalf("calls = %d, err = %v", len(llm.Requests()), err)
	}
}

// 写作途中主编提了修改、还在等确认（D77）：写手交稿时新文档的 ID 让开它，两份先后生效时
// 不撞号。
func TestSubmissionIDsAvoidThePendingChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, op := runningWriterWithDraft(t, ctx)
	fact, err := json.Marshal(model.CanonFact{ID: "f1", Kind: model.CanonState, SubjectID: "hero", Predicate: "state.temper", Value: json.RawMessage(`"沉默寡言"`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveProposal(ctx, model.Proposal{
		ID: "change", Target: op.Target, BaseRevision: op.Snapshot.BaseRevision, Author: model.ChiefAuthor, Reason: "锁住人设",
		Patches:       []model.Patch{{Document: model.DocumentRef{Kind: model.DocumentCanon, ID: "f1"}, Operation: model.PatchPut, Content: fact}},
		ApprovalState: model.ApprovalPending, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	submit := callReply("submit", prompt.ToolProposalSubmit,
		json.RawMessage(`{"reason":"完成","facts":[{"subject":"主角","predicate":"event.arrival","value":"抵达山门"}]}`))
	outcome, err := boundRuntime(s, testChat(litellmtest.New(submit))).Execute(ctx, op)
	if err != nil || outcome.Proposal == nil {
		t.Fatalf("outcome = %+v, %v", outcome, err)
	}
	var facts []string
	for _, patch := range outcome.Proposal.Patches {
		if patch.Document.Kind == model.DocumentCanon {
			facts = append(facts, patch.Document.ID)
		}
	}
	if !slices.Equal(facts, []string{"f2"}) {
		t.Fatalf("new facts = %v", facts)
	}
}

func runningWriterWithDraft(t *testing.T, ctx context.Context) (*store.Store, model.Operation) {
	t.Helper()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "runtime.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Now().UTC()
	target := model.AuthorityTarget{Kind: model.AuthorityProject, ID: "book"}
	seedRuntimeProject(t, ctx, s, target, now)
	worker, err := prompt.BuiltinWorkerProfile("writer.compose")
	if err != nil {
		t.Fatal(err)
	}
	input := json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`)
	op := model.Operation{ID: "write", Kind: model.OperationWriteChapter, Target: target, State: model.OperationQueued,
		RunID: createRuntimeTestRun(t, ctx, s, target.ID, now), Input: input, CreatedAt: now, UpdatedAt: now,
		Snapshot: runtimeSnapshot(input, 1, model.ApprovalAuto, seedRuntimeProfile(t, ctx, s, target.ID, worker, input, 1))}
	if _, err := s.CreateOperation(ctx, op); err != nil {
		t.Fatal(err)
	}
	op, err = s.ClaimNextOperation(ctx, "worker", time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	chapter := model.ManuscriptChapter{ID: "chapter-1", PlanNodeID: "chapter-plan-1", Number: 1, Author: model.AuthorAI, Blocks: []model.ManuscriptBlock{{ID: "p1", Text: "保留这个草稿。"}}}
	if _, err := workspace.New(s).PutChapter(ctx, op.ID, workspace.Draft{Revision: op.Snapshot.BaseRevision, Chapter: chapter}, op.Attempt, now); err != nil {
		t.Fatal(err)
	}
	return s, op
}

type failedResultStore struct {
	runtimeStore
	cause error
}

func (s failedResultStore) AppendTranscript(ctx context.Context, entry model.TranscriptEntry, spent model.Usage, toolErrors int) (model.TranscriptEntry, error) {
	var message agentcore.Message
	if err := json.Unmarshal(entry.Payload, &message); err != nil {
		return model.TranscriptEntry{}, err
	}
	if isSubmitResult(message) {
		return model.TranscriptEntry{}, s.cause
	}
	return s.runtimeStore.AppendTranscript(ctx, entry, spent, toolErrors)
}

func TestRuntimeSubmissionStopsOnlyAfterResultIsPersisted(t *testing.T) {
	for _, failCommit := range []bool{false, true} {
		t.Run(fmt.Sprintf("fail_commit=%t", failCommit), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			s, op := runningWriterWithDraft(t, ctx)
			llm := recoveryScript(json.RawMessage(`{"reason":"完成","facts":[{"subject":"主角","predicate":"event.arrival","value":"抵达山门"}]}`))
			r := boundRuntime(s, testChat(llm))
			cause := errors.New("result persistence failed")
			if failCommit {
				r.store = failedResultStore{runtimeStore: s, cause: cause}
			}
			outcome, err := r.Execute(ctx, op)
			if failCommit {
				if !errors.Is(err, cause) || outcome.Proposal != nil {
					t.Fatalf("persistence failure hidden: %+v %v", outcome, err)
				}
			} else if err != nil || outcome.Proposal == nil {
				t.Fatalf("submission failed: %+v %v", outcome, err)
			}
			if len(llm.Requests()) != 2 {
				t.Fatalf("extra model calls: %d", len(llm.Requests()))
			}
			transcript, err := s.ListTranscript(ctx, op.ID)
			if err != nil {
				t.Fatal(err)
			}
			resultSaved := false
			for _, entry := range transcript {
				var message agentcore.Message
				if err := json.Unmarshal(entry.Payload, &message); err != nil {
					t.Fatal(err)
				}
				resultSaved = resultSaved || isSubmitResult(message)
			}
			if resultSaved == failCommit {
				t.Fatalf("persistence order: result saved = %t", resultSaved)
			}
		})
	}
}

// isSubmitResult 报告 message 是否是 recoveryScript 那次 proposal_submit 的结果。
func isSubmitResult(message agentcore.Message) bool {
	result, ok := message.ToolResult()
	return ok && result.ToolUseID == "submit-existing"
}
