package change

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

type Engine struct {
	store    Store
	semantic SemanticAnalyzer
}

type SemanticAnalyzer interface {
	Analyze(context.Context, model.Proposal, model.StructuralImpact) (json.RawMessage, error)
}

func New(authorityStore Store) *Engine {
	return &Engine{store: authorityStore}
}

func NewWithSemanticAnalyzer(authorityStore Store, analyzer SemanticAnalyzer) *Engine {
	return &Engine{store: authorityStore, semantic: analyzer}
}

func (e *Engine) Prepare(ctx context.Context, proposal model.Proposal) (model.Proposal, error) {
	return e.prepare(ctx, proposal, false, 0)
}

// Validate 只做确定性结构校验、不落库：执行器在工具边界调用它，把冲突当场回给模型
// 自纠（§11 第 7 条），收尾的 PrepareExecution 仍是兜底。基线按提案自己的 BaseRevision
// 读取而不核对当前 Revision——漂移留给收尾时的重定位（D51）处理。
func (e *Engine) Validate(ctx context.Context, proposal model.Proposal) error {
	if err := proposal.Validate(); err != nil {
		return err
	}
	_, err := e.analyze(ctx, proposal)
	return err
}

// PrepareExecution 校验并保存执行提案（attempt 围栏内）：基线落后时先按 D51 重定位，
// 不能重定位返回 model.ErrRevisionConflict。
func (e *Engine) PrepareExecution(ctx context.Context, proposal model.Proposal, attempt int) (model.Proposal, error) {
	if attempt <= 0 {
		return model.Proposal{}, fmt.Errorf("execution proposal requires an attempt: %w", model.ErrInvalid)
	}
	return e.prepare(ctx, proposal, false, attempt)
}

// SemanticScope 在提案基线上做全部确定性校验，给出修改可能与之矛盾的已写章节（创作
// 领域判定，model.SemanticScope），不落库：非空时调用方先做语义影响分析（D77）。
func (e *Engine) SemanticScope(ctx context.Context, proposal model.Proposal) ([]model.DocumentRef, error) {
	if err := proposal.Validate(); err != nil {
		return nil, err
	}
	checked, err := e.validateAndAnalyze(ctx, proposal)
	if err != nil {
		return nil, err
	}
	return model.SemanticScope(proposal.Patches, checked.base)
}

func (e *Engine) PrepareWithSemantic(ctx context.Context, proposal model.Proposal) (model.Proposal, error) {
	return e.prepare(ctx, proposal, true, 0)
}

func (e *Engine) prepare(ctx context.Context, proposal model.Proposal, analyzeSemantic bool, attempt int) (model.Proposal, error) {
	if proposal.ApprovalState != model.ApprovalPending || proposal.DecidedBy != nil || proposal.DecidedAt != nil {
		return model.Proposal{}, fmt.Errorf("prepare requires a pending proposal: %w", model.ErrInvalid)
	}
	if err := proposal.Validate(); err != nil {
		return model.Proposal{}, err
	}
	var err error
	if attempt > 0 {
		if proposal, _, err = e.Relocate(ctx, proposal); err != nil {
			return model.Proposal{}, err
		}
	}
	checked, err := e.validateAndAnalyze(ctx, proposal)
	if err != nil {
		return model.Proposal{}, err
	}
	proposal.Impact.Structural = &checked.impact
	if analyzeSemantic {
		if e.semantic == nil {
			return model.Proposal{}, ErrSemanticUnavailable
		}
		// 分析要读到可能矛盾的已写正文：设定没有结构上的依赖方，正文只在语义范围里。
		scope, err := model.SemanticScope(proposal.Patches, checked.base)
		if err != nil {
			return model.Proposal{}, err
		}
		judged := checked.impact
		judged.Affected = unionRefs(judged.Affected, scope)
		semantic, err := e.semantic.Analyze(ctx, proposal, judged)
		if err != nil {
			return model.Proposal{}, fmt.Errorf("analyze semantic impact: %w", err)
		}
		// 报告能否进入提案由创作领域判定：有的出入要提出者在同一次修改里补齐（D87），退回。
		if proposal.Impact.Semantic, err = model.DecodeSemanticImpact(semantic, checked.base); err != nil {
			return model.Proposal{}, err
		}
	}
	if attempt > 0 {
		return e.store.SaveExecutionProposal(ctx, proposal, attempt)
	}
	return e.store.SaveProposal(ctx, proposal)
}

func Decide(proposal model.Proposal, state model.ApprovalState, decider model.Author, at time.Time) (model.Proposal, error) {
	if proposal.ApprovalState != model.ApprovalPending || proposal.DecidedBy != nil || proposal.DecidedAt != nil {
		return model.Proposal{}, fmt.Errorf("proposal is not pending: %w", model.ErrStateConflict)
	}
	if state != model.ApprovalApproved && state != model.ApprovalRejected {
		return model.Proposal{}, fmt.Errorf("decision must approve or reject: %w", model.ErrInvalid)
	}
	if at.IsZero() {
		return model.Proposal{}, fmt.Errorf("decision time is required: %w", model.ErrInvalid)
	}
	proposal.ApprovalState = state
	proposal.DecidedBy = &decider
	proposal.DecidedAt = &at
	return proposal, nil
}

func (e *Engine) Commit(ctx context.Context, approved model.Proposal) (model.ChangeSet, error) {
	ready, err := e.prepareCommit(ctx, approved)
	if err != nil {
		return model.ChangeSet{}, err
	}
	return e.store.CommitProposal(ctx, ready)
}

// CommitExecution 提交自动批准的提案，同时将当前执行和任务标记为成功（D42）。
func (e *Engine) CommitExecution(ctx context.Context, approved model.Proposal, attempt int) (model.ChangeSet, error) {
	ready, err := e.prepareCommit(ctx, approved)
	if err != nil {
		return model.ChangeSet{}, err
	}
	return e.store.CommitExecutionProposal(ctx, ready, attempt)
}

func (e *Engine) prepareCommit(ctx context.Context, approved model.Proposal) (model.Proposal, error) {
	if approved.ApprovalState != model.ApprovalApproved {
		return model.Proposal{}, model.ErrNotApproved
	}
	checked, err := e.validateAndAnalyze(ctx, approved)
	if err != nil {
		return model.Proposal{}, err
	}
	constraints, err := e.constraints(ctx, checked.task, approved)
	if err != nil {
		return model.Proposal{}, err
	}
	basis := ""
	if len(constraints) > 0 {
		if basis, err = complianceBasis(approved, constraints); err != nil {
			return model.Proposal{}, err
		}
	}
	if err := authorize(approved, checked.base, basis); err != nil {
		return model.Proposal{}, err
	}
	approved.Impact.Structural = &checked.impact
	return approved, nil
}

func (e *Engine) Reject(ctx context.Context, rejected model.Proposal) (model.Proposal, error) {
	if rejected.ApprovalState != model.ApprovalRejected {
		return model.Proposal{}, fmt.Errorf("reject requires a rejected proposal: %w", model.ErrInvalid)
	}
	return e.store.RejectProposal(ctx, rejected)
}

// PrepareRevert creates a new Proposal that restores an earlier authority
// snapshot. History remains append-only; committing it creates a new revision.
func (e *Engine) PrepareRevert(
	ctx context.Context,
	id string,
	target model.AuthorityTarget,
	to model.Revision,
	author model.Author,
	reason string,
	createdAt time.Time,
) (model.Proposal, error) {
	current, err := e.currentRevision(ctx, target)
	if err != nil {
		return model.Proposal{}, err
	}
	if to < model.InitialRevision || to >= current {
		return model.Proposal{}, fmt.Errorf("revert revision %d must be before current revision %d: %w", to, current, model.ErrInvalid)
	}
	currentState, err := e.loadState(ctx, target, current)
	if err != nil {
		return model.Proposal{}, err
	}
	targetState, err := e.loadState(ctx, target, to)
	if err != nil {
		return model.Proposal{}, err
	}

	patches, err := model.StatePatches(currentState, targetState)
	if err != nil {
		return model.Proposal{}, err
	}
	if len(patches) == 0 {
		return model.Proposal{}, fmt.Errorf("revision %d already matches current state: %w", to, model.ErrInvalid)
	}
	return e.Prepare(ctx, model.Proposal{
		ID:            id,
		Target:        target,
		BaseRevision:  current,
		Author:        author,
		Reason:        reason,
		Patches:       patches,
		ApprovalState: model.ApprovalPending,
		CreatedAt:     createdAt,
	})
}

// Undo 给出撤销一次变更的补丁（D77）：它改过的文档恢复成改动之前的样子，基线是当前
// Revision。只追加的文档不随撤销变化；之后又被改过的文档不能单独撤销——那会连带抹掉
// 后来的改动，返回 model.ErrRevisionConflict；没有可撤销的内容返回 model.ErrInvalid。
func (e *Engine) Undo(ctx context.Context, changeSetID string) ([]model.Patch, model.Revision, error) {
	changeSet, err := e.store.GetChangeSet(ctx, changeSetID)
	if err != nil {
		return nil, 0, err
	}
	target := changeSet.Target
	current, err := e.currentRevision(ctx, target)
	if err != nil {
		return nil, 0, err
	}
	var refs []model.DocumentRef
	touched := make(map[string]bool)
	for _, patch := range changeSet.Patches {
		if spec, _ := model.DocumentType(patch.Document.Kind); !spec.AppendOnly {
			refs = append(refs, patch.Document)
			touched[patch.Document.Key()] = true
		}
	}
	for revision := changeSet.NewRevision + 1; revision <= current; revision++ {
		later, err := e.store.GetChangeSetByRevision(ctx, target, revision)
		if err != nil {
			return nil, 0, err
		}
		for _, patch := range later.Patches {
			if touched[patch.Document.Key()] {
				return nil, 0, fmt.Errorf("%s changed again at revision %d: %w", patch.Document.Key(), revision, model.ErrRevisionConflict)
			}
		}
	}
	collect := func(set model.DocumentSet, ref model.DocumentRef, at model.Revision) error {
		if at == model.InitialRevision {
			return nil
		}
		document, err := e.store.GetDocument(ctx, target, ref, at)
		if errors.Is(err, model.ErrNotFound) {
			return nil
		}
		if err == nil {
			set[ref.Key()] = document
		}
		return err
	}
	before, now := make(model.DocumentSet), make(model.DocumentSet)
	for _, ref := range refs {
		if err := collect(before, ref, changeSet.NewRevision-1); err != nil {
			return nil, 0, err
		}
		if err := collect(now, ref, current); err != nil {
			return nil, 0, err
		}
	}
	patches, err := model.StatePatches(now, before)
	if err != nil {
		return nil, 0, err
	}
	if len(patches) == 0 {
		return nil, 0, fmt.Errorf("change set %q has nothing to undo: %w", changeSetID, model.ErrInvalid)
	}
	return patches, current, nil
}

// analysis 是一次确定性校验的结果：结构影响、基线状态与提案所属任务。
type analysis struct {
	impact model.StructuralImpact
	base   model.DocumentSet
	task   *model.Operation
}

func unionRefs(left, right []model.DocumentRef) []model.DocumentRef {
	refs := slices.Concat(left, right)
	slices.SortFunc(refs, compareDocumentRef)
	return slices.CompactFunc(refs, func(a, b model.DocumentRef) bool { return a.Key() == b.Key() })
}

func (e *Engine) validateAndAnalyze(ctx context.Context, change model.Proposal) (analysis, error) {
	current, err := e.currentRevision(ctx, change.Target)
	if err != nil {
		return analysis{}, err
	}
	if current != change.BaseRevision {
		return analysis{}, fmt.Errorf("base revision %d, current revision %d: %w", change.BaseRevision, current, model.ErrRevisionConflict)
	}
	return e.analyze(ctx, change)
}

// analyze 在提案自己的 BaseRevision 上执行全部确定性校验并计算结构影响，不落库：先是
// 通用结构（种类、内容、只追加、工件、依赖），再是创作领域规则与所属任务的提交契约。
func (e *Engine) analyze(ctx context.Context, change model.Proposal) (analysis, error) {
	if err := validateTargetDocuments(change.Target, change.Patches); err != nil {
		return analysis{}, err
	}
	base, err := e.loadState(ctx, change.Target, change.BaseRevision)
	if err != nil {
		return analysis{}, err
	}
	projected := maps.Clone(base) // 已存文档内容不可变，浅拷贝即可
	direct := make([]model.DocumentRef, 0, len(change.Patches))
	for i, patch := range change.Patches {
		key := patch.Document.Key()
		direct = append(direct, patch.Document)
		switch patch.Operation {
		case model.PatchPut:
			if err := model.ValidateDocumentContent(patch.Document, patch.Content); err != nil {
				return analysis{}, fmt.Errorf("patch %d content: %w", i, err)
			}
			projected[key] = model.DocumentVersion{
				Target: change.Target, Document: patch.Document, Revision: change.BaseRevision + 1,
				Content: append(json.RawMessage(nil), patch.Content...), ChangeSetID: change.ID,
			}
		case model.PatchDelete:
			if _, ok := projected[key]; !ok {
				return analysis{}, fmt.Errorf("delete missing document %q: %w", key, model.ErrNotFound)
			}
			delete(projected, key)
		}
	}
	if err := validateAppendOnly(base, change.Patches); err != nil {
		return analysis{}, err
	}
	if err := e.validateArtifacts(ctx, change); err != nil {
		return analysis{}, err
	}
	graph, err := dependenciesOf(projected)
	if err != nil {
		return analysis{}, err
	}
	task, err := e.task(ctx, change)
	if err != nil {
		return analysis{}, err
	}
	if err := model.ValidateChange(model.ChangeCheck{Proposal: change, Task: task, Base: base, Projected: projected}); err != nil {
		return analysis{}, err
	}
	return analysis{impact: graph.impact(projected, direct), base: base, task: task}, nil
}

// task 载入提案所属的任务：任务提交契约随领域规则一起执行（D64）。用户直接发起的
// 变更没有任务。
func (e *Engine) task(ctx context.Context, change model.Proposal) (*model.Operation, error) {
	if change.OperationID == "" {
		return nil, nil
	}
	operation, err := e.store.GetOperation(ctx, change.OperationID)
	if err != nil {
		return nil, fmt.Errorf("load task %q of proposal %q: %w", change.OperationID, change.ID, err)
	}
	return &operation, nil
}

func (e *Engine) currentRevision(ctx context.Context, target model.AuthorityTarget) (model.Revision, error) {
	revision, err := e.store.CurrentRevision(ctx, target)
	if errors.Is(err, model.ErrNotFound) {
		return model.InitialRevision, nil
	}
	return revision, err
}

func (e *Engine) loadState(ctx context.Context, target model.AuthorityTarget, at model.Revision) (model.DocumentSet, error) {
	state := make(model.DocumentSet)
	if at == model.InitialRevision {
		return state, nil
	}
	for _, kind := range model.DocumentKindsFor(target.Kind) {
		documents, err := e.store.ListDocuments(ctx, target, kind, at)
		if err != nil {
			return nil, err
		}
		// 已存文档在提交时校验过，这里不再重验。
		for _, document := range documents {
			state[document.Document.Key()] = document
		}
	}
	return state, nil
}
