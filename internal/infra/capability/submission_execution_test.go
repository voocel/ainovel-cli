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
	"github.com/voocel/ainovel-cli/internal/domain/narrative"
	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
	"github.com/voocel/ainovel-cli/internal/infra/store"
	"github.com/voocel/ainovel-cli/internal/infra/workspace"
	"github.com/voocel/litellm"
	"github.com/voocel/litellm/litellmtest"
)

func TestPlanFeedbackRequiresEvidenceInCitedChapter(t *testing.T) {
	m := checkMaterial{Plans: []narrative.ChapterPlanView{
		{Chapter: 21, Turn: "查明三个圆孔的用途"},
		{Chapter: 25, Summary: "正式公开原理"},
	}}
	keys := []string{"custom/plan"}
	a := model.EditorAdvice{Findings: []model.EditorFinding{{Check: keys[0], Chapter: 21, Quote: "三个圆孔的用途", Note: "早于第25章揭晓"}}}
	if err := m.validate(a, keys); err != nil {
		t.Fatal(err)
	}
	a.Findings[0].Chapter = 25
	if m.validate(a, keys) == nil {
		t.Fatal("不能用其他章的引文作证")
	}
}

func TestChecksOnlySeeDeclaredMaterials(t *testing.T) {
	material := checkMaterial{Chapter: 2, Before: "旧稿", After: "正文", Instructions: []string{"删掉解释"}}
	chapter := material.selectFor(checkGroup{At: model.CheckChapter, Inputs: []string{"chapter"}}, nil)
	if chapter.Text != "正文" || chapter.Before != "" || chapter.After != "" || len(chapter.Instructions) > 0 || chapter.cites(model.EditorFinding{Chapter: 2, Quote: "旧稿"}) {
		t.Fatalf("章节检查泄露未选材料或能引用旧稿: %+v", chapter)
	}
	material.Before = material.After
	if material.skipReason(checkGroup{At: model.CheckRevision}) == "" {
		t.Fatal("正文未变不应触发改稿检查")
	}
	window := checkMaterial{Chapters: []narrative.ChapterText{{Chapter: 2, Text: "正文"}}}
	a := model.EditorAdvice{Findings: []model.EditorFinding{{Check: "custom/scene", Chapter: 2, Quote: "正文", Note: "核对"}}}
	if window.validate(a, []string{"custom/scene"}) != nil || window.validate(a, []string{"other/scene"}) == nil {
		t.Fatal("审阅范围中的意见必须来自已启用的检查项")
	}
}

func TestRangeChecksMatchWithinWindowAndPlanChecksFollowCandidate(t *testing.T) {
	var plan []model.PlanNode
	for n := 1; n <= 12; n++ {
		parent := "a"
		if n == 12 {
			parent = "b"
		}
		plan = append(plan, model.PlanNode{ID: fmt.Sprint(n), ParentID: parent, Kind: model.PlanChapter, Order: n})
	}
	story := narrative.New(narrative.Content{Plan: plan})
	m := checkMaterial{Chapters: []narrative.ChapterText{{Chapter: 9}, {Chapter: 10}, {Chapter: 11}}}
	if got := m.matching(model.CheckWhen{EveryChapters: new(10)}, story); !slices.Equal(got, []int{10}) {
		t.Fatal(got)
	}
	if got := m.matching(model.CheckWhen{EveryChapters: new(10), ArcEnd: true}, story); len(got) != 0 {
		t.Fatal("两个条件不能跨章拼接", got)
	}
	if got := m.matching(model.CheckWhen{Chapters: []int{10, 11}, ArcEnd: true}, story); !slices.Equal(got, []int{11}) {
		t.Fatal(got)
	}
	candidate := checkMaterial{planned: story, Plans: []narrative.ChapterPlanView{{Chapter: 10}, {Chapter: 11}, {Chapter: 12}}}
	if got := candidate.matching(model.CheckWhen{ArcEnd: true}, narrative.New(narrative.Content{})); !slices.Equal(got, []int{11, 12}) {
		t.Fatal(got)
	}
}

const checkProposal = `{"reason":"完成","facts":[{"subject":"主角","predicate":"event.chapter_outcome","value":"改稿"}]}`

func checkSubmit(id string) litellm.ToolUseBlock {
	return litellm.ToolUseBlock{ID: id, Name: prompt.ToolProposalSubmit, Arguments: checkProposal}
}

func respondToCheck(id string, responses string) litellm.ToolUseBlock {
	tool := checkSubmit(id)
	tool.Arguments = strings.TrimSuffix(checkProposal, "}") + `,"editor_responses":` + responses + "}"
	return tool
}

func resumeCheckedWriter(t *testing.T, s *store.Store, op model.Operation, cause error) model.Operation {
	t.Helper()
	ctx, now := t.Context(), time.Now().UTC()
	if _, err := s.FailOperation(ctx, op.ID, op.Attempt, model.FailureCodeFor(cause), cause.Error(), now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.TransitionOperation(ctx, op.ID, model.OperationFailed, model.OperationQueued, "resume", now); err != nil {
		t.Fatal(err)
	}
	next, err := s.ClaimNextOperation(ctx, "resume", time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func TestEditorFeedbackReturnsToWriterBeforeSubmission(t *testing.T) {
	ctx := t.Context()
	s, op := runningWriterWithDraft(t, ctx,
		model.PackCheck{ID: "later", At: model.CheckChapter, When: model.CheckWhen{EveryChapters: new(10)}, Inputs: []string{"chapter"}, Prompt: "后续才查"},
		model.PackCheck{ID: "scene", At: model.CheckChapter, When: model.CheckWhen{Chapters: []int{1}}, Inputs: []string{"chapter"}, Prompt: "核对场景"},
		model.PackCheck{ID: "facts", At: model.CheckRevision, Inputs: []string{"before", "after"}, Prompt: "核对证词"},
		model.PackCheck{ID: "tone", At: model.CheckRevision, Inputs: []string{"after", "before"}, Prompt: "检查口吻"})
	llm := litellmtest.New(
		litellmtest.Respond(checkSubmit("first"), checkSubmit("same-turn")),
		litellmtest.Text(`{"findings":[{"check":"check/scene","chapter":1,"quote":"保留这个草稿","note":"核实场景。"}]}`),
		litellmtest.Reply{Err: &litellm.Error{Type: litellm.ErrorTypeAuth, Message: "writer offline"}},
	)
	_, err := boundRuntime(s, testChat(llm)).Execute(ctx, op)
	if model.FailureCodeFor(err) != model.FailureModelRefused || len(llm.Requests()) != 3 {
		t.Fatalf("同轮重复提交绕过反馈: %v, calls=%d", err, len(llm.Requests()))
	}
	op = resumeCheckedWriter(t, s, op, err)
	llm = litellmtest.New(
		litellmtest.Respond(respondToCheck("unmodified", `[{"new_quote":"保留这个草稿"}]`)),
		callReply("edit", prompt.ToolWorkspaceReplaceBlock, json.RawMessage(`{"block_id":"p1","text":"改稿。"}`)),
		callReply("put", prompt.ToolWorkspacePutChapter, json.RawMessage(`{"chapter":{"blocks":[{"id":"p1","text":"再次改动。"}]}}`)),
		litellmtest.Respond(respondToCheck("revised", `[{"new_quote":"再次改动。"}]`)),
		litellmtest.Text(`{"findings":[{"check":"check/facts","chapter":1,"quote":"保留这个草稿","note":"原话被删了。"}]}`),
		litellmtest.Respond(respondToCheck("final", `[{"new_quote":"再次改动。"},{"keep_reason":"原话是误认，保留订正后的内容。"}]`)),
	)
	outcome, err := boundRuntime(s, testChat(llm)).Execute(ctx, op)
	if err != nil || outcome.Proposal == nil || len(llm.Requests()) != 6 {
		t.Fatalf("恢复后应仅触发首次改稿核对: %v, calls=%d", err, len(llm.Requests()))
	}
	entries, err := s.ListTranscript(ctx, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	var checks []model.SemanticJudgment
	var skipped bool
	var responses []model.EditorResponse
	for _, e := range entries {
		if e.Kind == model.TranscriptJudgment {
			var j model.SemanticJudgment
			if err := json.Unmarshal(e.Payload, &j); err != nil {
				t.Fatal(err)
			}
			if len(j.Skipped) > 0 && j.Skipped[0].Key == "check/later" && j.Skipped[0].Reason != "" && j.Usage == (model.Usage{}) {
				skipped = true
			}
			if len(j.Responses) > 0 {
				responses = j.Responses
				if j.Usage != (model.Usage{}) || len(j.Checks) > 0 {
					t.Fatal("处理反馈不应重复计费")
				}
			}
			if len(j.Checks) > 0 {
				checks = append(checks, j)
			}
		}
	}
	if len(responses) != 2 || responses[0].NewQuote != "再次改动。" || responses[1].KeepReason == "" {
		t.Fatalf("未保留两次反馈的处理结果: %+v", responses)
	}
	if !skipped || len(checks) != 2 || len(checks[0].Checks) != 1 || !slices.Equal(checks[0].Checks[0].Matched, []int{1}) || checks[0].Stage != model.CheckChapter || checks[1].Stage != model.CheckRevision || len(checks[1].Checks) != 2 {
		t.Fatalf("核对记录: %+v", checks)
	}
}

func TestEditorResponseMustMatchSubmittedText(t *testing.T) {
	ctx := t.Context()
	s, op := runningWriterWithDraft(t, ctx,
		model.PackCheck{ID: "scene", At: model.CheckChapter, Inputs: []string{"chapter"}, Prompt: "核对场景"})
	claim := respondToCheck("claim", `[{"removed_quote":"保留这个草稿"}]`)
	claim.Arguments = strings.Replace(claim.Arguments, "完成", "已按反馈删掉原句", 1)
	llm := litellmtest.New(
		litellmtest.Respond(checkSubmit("first")),
		litellmtest.Text(`{"findings":[{"check":"check/scene","chapter":1,"quote":"保留这个草稿","note":"删除这句。"}]}`),
		litellmtest.Respond(checkSubmit("missing")),
		litellmtest.Respond(claim),
		litellmtest.Respond(respondToCheck("keep", `[{"keep_reason":"这句是角色留下的口信，后文用来辨认笔迹。"}]`)),
	)
	out, err := boundRuntime(s, testChat(llm)).Execute(ctx, op)
	if err != nil || out.Proposal == nil || len(llm.Requests()) != 5 {
		t.Fatalf("只改说明不能代替改稿，明确保留应可提交: %v, calls=%d", err, len(llm.Requests()))
	}
	attempts, err := s.ListOperationAttempts(ctx, op.ID)
	if err != nil || len(attempts) != 1 || attempts[0].ToolErrors != 2 {
		t.Fatalf("漏答和虚假修改均应明确报错: %+v %v", attempts, err)
	}
}

func TestEditorEvidenceUsesRoleOutput(t *testing.T) {
	before := checkMaterial{Plans: []narrative.ChapterPlanView{{Title: "交班", Summary: "先退钱"}}}
	after := checkMaterial{Plans: []narrative.ChapterPlanView{{Title: "交班", Summary: "等他回来再退钱"}}}
	for _, r := range []model.EditorResponse{{NewQuote: "交班"}, {RemovedQuote: "不存在"}, {KeepReason: "  "}, {NewQuote: "等他回来", KeepReason: "保留"}} {
		if verifyResponse(before.responseText(), after.responseText(), r) == nil {
			t.Errorf("无效证据: %+v", r)
		}
	}
	if err := verifyResponse(before.responseText(), after.responseText(), model.EditorResponse{RemovedQuote: "先退钱"}); err != nil {
		t.Fatal(err)
	}
	window := checkMaterial{Chapters: []narrative.ChapterText{{Chapter: 1, Text: "原文"}},
		ReviewFindings: []narrative.Finding{{Chapter: 1, Note: "补足交接动作"}}}
	group := checkGroup{At: model.CheckRange, Inputs: []string{"chapters"}}
	if len(window.selectFor(group, nil).ReviewFindings) > 0 {
		t.Fatal("未声明的审阅意见不能交给编辑")
	}
	group.Inputs = append(group.Inputs, "review_findings")
	visible := window.selectFor(group, nil)
	if len(visible.ReviewFindings) != 1 || visible.cites(model.EditorFinding{Chapter: 1, Quote: "交接动作"}) {
		t.Fatal("审阅意见只用于对照，不能当作正文证据")
	}
	if err := verifyResponse("", window.responseText(), model.EditorResponse{NewQuote: "补足交接"}); err != nil || strings.Contains(window.responseText(), "原文") {
		t.Fatalf("审阅者须引用自己的审阅内容: %v", err)
	}
}

func TestEditorFailureResumesOnlyIncompleteChecks(t *testing.T) {
	ctx := t.Context()
	s, op := runningWriterWithDraft(t, ctx,
		model.PackCheck{ID: "one", At: model.CheckChapter, Inputs: []string{"chapter"}, Prompt: "核对场景"},
		model.PackCheck{ID: "two", At: model.CheckChapter, Inputs: []string{"chapter", "submitted_facts"}, Prompt: "核实申报"})
	submit := litellmtest.Respond(checkSubmit("submit"))
	clean := litellmtest.Text(`{"findings":[]}`)
	invalid := litellmtest.Text(`{"findings":[{"check":"wrong","chapter":1,"quote":"草稿","note":"错误来源"}]}`)
	llm := litellmtest.New(submit, clean, invalid, invalid)
	_, err := boundRuntime(s, testChat(llm)).Execute(ctx, op)
	if model.FailureCodeFor(err) != model.FailureModelMalformed || len(llm.Requests()) != 4 {
		t.Fatalf("编辑错误分类或调用次数不符: %v, calls=%d", err, len(llm.Requests()))
	}
	op = resumeCheckedWriter(t, s, op, err)
	llm = litellmtest.New(litellmtest.Respond(checkSubmit("retry")), clean)
	outcome, err := boundRuntime(s, testChat(llm)).Execute(ctx, op)
	if err != nil || outcome.Proposal == nil || len(llm.Requests()) != 2 {
		t.Fatalf("相同材料重复核对: %v, calls=%d", err, len(llm.Requests()))
	}
}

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
	history, cause, err := r.restoreMessages(ctx, op, nil)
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

func runningWriterWithDraft(t *testing.T, ctx context.Context, checks ...model.PackCheck) (*store.Store, model.Operation) {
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
	var packs []prompt.VersionedPack
	if len(checks) > 0 {
		packs = []prompt.VersionedPack{{Revision: 1, Manifest: model.PackManifest{ID: "check", Version: "1", Name: "核对", Checks: checks}}}
	}
	op := model.Operation{ID: "write", Kind: model.OperationWriteChapter, Target: target, State: model.OperationQueued,
		RunID: createRuntimeTestRun(t, ctx, s, target.ID, now), Input: input, CreatedAt: now, UpdatedAt: now,
		Snapshot: runtimeSnapshot(input, 1, model.ApprovalAuto, seedRuntimeProfile(t, ctx, s, target.ID, worker, input, 1, packs...))}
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
