package capability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"unicode/utf8"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/domain/narrative"
	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
	"github.com/voocel/ainovel-cli/internal/infra/workspace"
	"github.com/voocel/litellm"
)

func (r *Runtime) toolsFor(
	operation model.Operation,
	compiled prompt.Compiled,
	check *submissionCheck,
	submit func(model.Proposal) (model.Proposal, error),
	submitVerdict func(model.ReviewVerdict) (model.ReviewVerdict, error),
) ([]agentcore.Tool, error) {
	story := r.storyLoader(operation)
	submitted := false
	confirm := func(p model.Proposal) (model.Proposal, error) {
		result, err := submit(p)
		submitted = err == nil
		return result, err
	}
	confirmVerdict := func(v model.ReviewVerdict) (model.ReviewVerdict, error) {
		result, err := submitVerdict(v)
		submitted = err == nil
		return result, err
	}
	tools := make([]agentcore.Tool, 0, len(compiled.Tools))
	for _, definition := range compiled.Tools {
		var schema map[string]any
		if err := json.Unmarshal(definition.InputSchema, &schema); err != nil {
			return nil, fmt.Errorf("decode tool schema %q: %w", definition.Name, err)
		}
		execute, err := r.toolExecutor(operation, compiled.WorkerProfile, definition.Name, story, confirm, confirmVerdict, check)
		if err != nil {
			return nil, err
		}
		tools = append(tools, agentcore.Tool{
			Name: definition.Name, Description: definition.Description, Schema: schema,
			Run: func(ctx context.Context, args json.RawMessage) (agentcore.Result, error) {
				submission := definition.Name == prompt.ToolVerdictSubmit || definition.Name == prompt.ToolProposalSubmit
				if submission && check != nil && check.pending {
					return agentcore.TextResult(`{"status":"feedback_pending","next":"本轮已有编辑意见，尚未提交。请读完反馈后再提交。"}`), nil
				}
				result, err := execute(ctx, args)
				if err != nil {
					return agentcore.Result{}, err
				}
				// 编辑建议仍要交回当前作者，只有实际提交才收尾。
				done := submission && submitted
				return agentcore.Result{Content: []litellm.Block{litellm.Text(string(result))}, Terminate: done}, nil
			},
		})
	}
	return tools, nil
}

// storyLoader 按任务冻结基线懒加载故事索引（D66），同一执行内的工具共用一份；
// 加载失败不缓存，下次调用重试。
func (r *Runtime) storyLoader(operation model.Operation) func(context.Context) (*narrative.Story, error) {
	var mu sync.Mutex
	var cached *narrative.Story
	return func(ctx context.Context) (*narrative.Story, error) {
		mu.Lock()
		defer mu.Unlock()
		if cached != nil {
			return cached, nil
		}
		story, err := r.storyAt(ctx, operation.Target, operation.Snapshot.BaseRevision)
		if err != nil {
			return nil, err
		}
		cached = story
		return story, nil
	}
}

// draftView 是写手读回的本章工作稿。工作稿照的作品版本早于本任务时（前任留下的稿，D87），
// ChangedSince 按先后列出这之间书里每次修改的说明：草稿可能还照着改前的样子写。
type draftView struct {
	chapterProgress
	Blocks       []model.ManuscriptBlock `json:"blocks"`
	ChangedSince []string                `json:"changed_since,omitempty"`
}

// changesBetween 是作品从 from 到 to 之间每次修改的说明。
func (r *Runtime) changesBetween(ctx context.Context, target model.AuthorityTarget, from, to model.Revision) ([]string, error) {
	reasons := make([]string, 0, to-from)
	for revision := from + 1; revision <= to; revision++ {
		changeSet, err := r.store.GetChangeSetByRevision(ctx, target, revision)
		if err != nil {
			return nil, err
		}
		reasons = append(reasons, changeSet.Reason)
	}
	return reasons, nil
}

// storyAt 是作品在 revision 上的故事索引。任务读冻结基线，从不读最新 Revision：之后的用户
// 修改不会成为 old_value 的来源。
func (r *Runtime) storyAt(ctx context.Context, target model.AuthorityTarget, revision model.Revision) (*narrative.Story, error) {
	content, err := r.contentAt(ctx, target, revision)
	if err != nil {
		return nil, err
	}
	return narrative.New(content), nil
}

// contentAt 读作品在 revision 上的罗盘、大纲、实体、设定与正文；作品意图由用得着的一方另读。
func (r *Runtime) contentAt(ctx context.Context, target model.AuthorityTarget, revision model.Revision) (narrative.Content, error) {
	var content narrative.Content
	if revision <= model.InitialRevision {
		return content, nil
	}
	compass, err := documentsAt[model.Compass](ctx, r.store, target, revision, model.DocumentCompass)
	if err != nil {
		return narrative.Content{}, err
	}
	if len(compass) > 0 {
		content.Compass = &compass[0]
	}
	if content.Plan, err = documentsAt[model.PlanNode](ctx, r.store, target, revision, model.DocumentPlan); err != nil {
		return narrative.Content{}, err
	}
	if content.Entities, err = documentsAt[model.Entity](ctx, r.store, target, revision, model.DocumentEntity); err != nil {
		return narrative.Content{}, err
	}
	if content.Canon, err = documentsAt[model.CanonFact](ctx, r.store, target, revision, model.DocumentCanon); err != nil {
		return narrative.Content{}, err
	}
	if content.Manuscript, err = documentsAt[model.ManuscriptChapter](ctx, r.store, target, revision, model.DocumentManuscript); err != nil {
		return narrative.Content{}, err
	}
	return content, nil
}

func documentsAt[T any](ctx context.Context, store runtimeStore, target model.AuthorityTarget, revision model.Revision, kind model.DocumentKind) ([]T, error) {
	documents, err := store.ListDocuments(ctx, target, kind, revision)
	if err != nil {
		return nil, fmt.Errorf("read %s baseline: %w", kind, err)
	}
	values := make([]T, 0, len(documents))
	for _, document := range documents {
		var value T
		if err := json.Unmarshal(document.Content, &value); err != nil {
			return nil, fmt.Errorf("decode %s: %w", document.Document.Key(), err)
		}
		values = append(values, value)
	}
	return values, nil
}

type toolFunc = func(context.Context, json.RawMessage) (json.RawMessage, error)

// toolExecutor 构造单个工具；worker 是提交提案时署名的 Worker Profile 标识。返回给模型的
// 错误一律把内部 ID 换成故事标签（D66）。
func (r *Runtime) toolExecutor(
	operation model.Operation,
	worker, name string,
	story func(context.Context) (*narrative.Story, error),
	submit func(model.Proposal) (model.Proposal, error),
	submitVerdict func(model.ReviewVerdict) (model.ReviewVerdict, error),
	check *submissionCheck,
) (toolFunc, error) {
	execute, err := r.executor(operation, worker, name, story, submit, submitVerdict, check)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
		result, err := execute(ctx, raw)
		if err != nil {
			if base, loadErr := story(ctx); loadErr == nil {
				err = base.Humanize(err)
			}
		}
		return result, err
	}, nil
}

func (r *Runtime) executor(
	operation model.Operation,
	worker, name string,
	story func(context.Context) (*narrative.Story, error),
	submit func(model.Proposal) (model.Proposal, error),
	submitVerdict func(model.ReviewVerdict) (model.ReviewVerdict, error),
	check *submissionCheck,
) (toolFunc, error) {
	ws := r.workspace
	if check != nil && operation.Kind == model.OperationWriteChapter && check.revises() {
		ws = ws.WithOriginal()
	}
	switch name {
	case prompt.ToolAuthorityRead:
		return func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var query narrative.Query
			if err := DecodeToolArgs(raw, &query); err != nil {
				return nil, err
			}
			base, err := story(ctx)
			if err != nil {
				return nil, err
			}
			view, err := base.Read(query)
			if err != nil {
				return nil, err
			}
			return json.Marshal(view)
		}, nil
	case prompt.ToolWorkspaceRead:
		return func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var args struct{}
			if err := DecodeToolArgs(raw, &args); err != nil {
				return nil, err
			}
			// 还没写的工作稿读回来就是空的，不是错：模型先读一眼再动笔很常见。
			draft, err := r.workspace.Chapter(ctx, operation.ID)
			if errors.Is(err, model.ErrNotFound) {
				return json.Marshal(draftView{Blocks: []model.ManuscriptBlock{}})
			}
			if err != nil {
				return nil, err
			}
			input, err := model.DecodeTaskInput(operation.Kind, operation.Input)
			if err != nil {
				return nil, err
			}
			view := draftView{Blocks: draft.Chapter.Blocks, chapterProgress: progressOf(input, draft.Chapter)}
			if draft.Revision < operation.Snapshot.BaseRevision {
				if view.ChangedSince, err = r.changesBetween(ctx, operation.Target, draft.Revision, operation.Snapshot.BaseRevision); err != nil {
					return nil, err
				}
			}
			return json.Marshal(view)
		}, nil
	case prompt.ToolWorkspacePutChapter:
		return func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var args struct {
				Chapter narrative.ChapterDraft `json:"chapter"`
			}
			if err := DecodeToolArgs(raw, &args); err != nil {
				return nil, err
			}
			input, err := model.DecodeTaskInput(operation.Kind, operation.Input)
			if err != nil {
				return nil, err
			}
			base, err := story(ctx)
			if err != nil {
				return nil, err
			}
			// 章的身份由宿主按任务确定（D66）：模型只写段落。
			chapter, err := base.Draft(input, args.Chapter)
			if err != nil {
				return nil, err
			}
			artifact, err := ws.PutChapter(ctx, operation.ID, workspace.Draft{Revision: operation.Snapshot.BaseRevision, Chapter: chapter}, operation.Attempt, r.now())
			if err != nil {
				return nil, err
			}
			return chapterReceipt(artifact, input, chapter)
		}, nil
	case prompt.ToolWorkspaceReplaceBlock:
		return func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var args struct {
				BlockID  string  `json:"block_id"`
				Original string  `json:"original,omitempty"`
				Text     *string `json:"text"`
			}
			if err := DecodeToolArgs(raw, &args); err != nil {
				return nil, err
			}
			if args.Text == nil {
				return nil, fmt.Errorf("缺少要写入的 text: %w", model.ErrInvalid)
			}
			artifact, err := ws.EditChapterBlock(ctx, operation.ID, args.BlockID, args.Original, *args.Text, operation.Attempt, r.now())
			if err != nil {
				return nil, err
			}
			input, err := model.DecodeTaskInput(operation.Kind, operation.Input)
			if err != nil {
				return nil, err
			}
			var draft workspace.Draft
			if err := json.Unmarshal(artifact.Content, &draft); err != nil {
				return nil, err
			}
			return chapterReceipt(artifact, input, draft.Chapter)
		}, nil
	case prompt.ToolWorkspacePutCandidate:
		return func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var args struct {
				Key     string          `json:"key"`
				Content json.RawMessage `json:"content"`
			}
			if err := DecodeToolArgs(raw, &args); err != nil {
				return nil, err
			}
			artifact, err := r.store.PutWorkspaceArtifact(ctx, model.WorkspaceArtifact{
				OperationID: operation.ID, Key: args.Key, MediaType: "application/json",
				Content: args.Content, UpdatedAt: r.now(),
			}, nil, operation.Attempt)
			if err != nil {
				return nil, err
			}
			return json.Marshal(receiptOf(artifact))
		}, nil
	case prompt.ToolWorkspacePutReview:
		return func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var args struct {
				Key      string              `json:"key"`
				Findings []narrative.Finding `json:"findings"`
			}
			if err := DecodeToolArgs(raw, &args); err != nil {
				return nil, err
			}
			input, err := model.TaskInputAs[model.ReviewRangeInput](operation)
			if err != nil {
				return nil, err
			}
			base, err := story(ctx)
			if err != nil {
				return nil, err
			}
			findings, err := base.Findings(input, args.Findings)
			if err != nil {
				return nil, err
			}
			content, err := json.Marshal(findings)
			if err != nil {
				return nil, fmt.Errorf("encode review findings: %w", err)
			}
			artifact, err := r.store.PutWorkspaceArtifact(ctx, model.WorkspaceArtifact{
				OperationID: operation.ID, Key: args.Key,
				MediaType: model.ReviewArtifactMediaType, Content: content, UpdatedAt: r.now(),
			}, nil, operation.Attempt)
			if err != nil {
				return nil, err
			}
			return json.Marshal(receiptOf(artifact))
		}, nil
	case prompt.ToolProposalSubmit:
		return func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var args struct {
				Reason    string                 `json:"reason"`
				Responses []model.EditorResponse `json:"editor_responses"`
				narrative.Submission
			}
			if err := DecodeToolArgs(raw, &args); err != nil {
				return nil, err
			}
			draft, err := r.submissionDraft(ctx, operation)
			if err != nil {
				return nil, err
			}
			var drafts []model.ManuscriptChapter
			if draft.Chapter.Number > 0 {
				drafts = []model.ManuscriptChapter{draft.Chapter}
			}
			input, err := model.DecodeTaskInput(operation.Kind, operation.Input)
			if err != nil {
				return nil, err
			}
			base, err := story(ctx)
			if err != nil {
				return nil, err
			}
			// 新文档的 ID 让开此刻等裁决的提案：写作途中主编可能提了修改（D77）。
			pending, err := r.store.PendingDocuments(ctx, operation.Target)
			if err != nil {
				return nil, err
			}
			resolved, err := base.Avoiding(pending).ResolveSubmission(input, args.Submission, drafts)
			if err != nil {
				return nil, err
			}
			// 正文的故事依赖由宿主按事实变化写入（D40）。
			resolved.Patches, err = model.NormalizeSubmission(resolved.Patches)
			if err != nil {
				return nil, err
			}
			proposal := model.Proposal{
				ID: operation.ID + "-proposal", OperationID: operation.ID,
				Target: operation.Target, BaseRevision: operation.Snapshot.BaseRevision,
				Author: model.Author{Kind: model.AuthorAI, ID: worker},
				Reason: args.Reason, Patches: resolved.Patches,
				ApprovalState: model.ApprovalPending, CreatedAt: r.now(),
			}
			// 确定性校验（结构、事实、任务提交契约，D41/D63/D64）在工具边界当场反馈，收尾的
			// PrepareExecution 执行同一份：否则模型看到"提交成功"，任务却在收尾失败且无从自纠。
			// 报错可能指向本次新建的文档，用应用后的故事翻译。
			if err := proposal.Validate(); err != nil {
				return nil, err
			}
			if err := r.validator.Validate(ctx, proposal); err != nil {
				if projected, applyErr := base.Apply(resolved.Patches); applyErr == nil {
					return nil, projected.Humanize(err)
				}
				return nil, err
			}
			if check != nil {
				material, err := r.proposalMaterial(ctx, operation, base, input, resolved, draft, check)
				if err != nil {
					return nil, err
				}
				if feedback, err := r.checkSubmission(ctx, operation, check, base, material, args.Responses); err != nil || feedback != nil {
					return feedback, err
				}
			}
			if _, err := submit(proposal); err != nil {
				return nil, err
			}
			return json.Marshal(struct {
				Status string `json:"status"`
			}{"submitted"})
		}, nil
	case prompt.ToolVerdictSubmit:
		return func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			var args struct {
				ReviewKey string                   `json:"review_key"`
				Responses []model.EditorResponse   `json:"editor_responses"`
				Checks    []model.RequirementCheck `json:"checks"`
			}
			if err := DecodeToolArgs(raw, &args); err != nil {
				return nil, err
			}
			// 宿主已知的事实由宿主盖入，不让模型复述再校验（D60）：Revision 与证据基线取自
			// 启动快照和任务输入，章节范围就是任务请求的范围，发现取自工作区审阅记录的当前版本，
			// 结论由发现推出（D81）。
			input, err := model.TaskInputAs[model.ReviewRangeInput](operation)
			if err != nil {
				return nil, err
			}
			findings, err := r.reviewFindings(ctx, operation, args.ReviewKey)
			if err != nil {
				return nil, err
			}
			verdict := model.ReviewVerdict{
				Revision:   operation.Snapshot.BaseRevision,
				ChapterIDs: input.ChapterIDs, ReviewKey: args.ReviewKey, Basis: input.Basis.Normalize(),
				Checks: args.Checks, Findings: findings,
			}
			if err := model.ValidateReviewVerdictForOperation(operation, verdict); err != nil {
				return nil, err
			}
			base, err := story(ctx)
			if err != nil {
				return nil, err
			}
			if err := base.VerifyQuotes(input, verdict.Checks); err != nil {
				return nil, err
			}
			if check != nil {
				chapters := base.Texts(input.ChapterIDs)
				if len(chapters) != len(input.ChapterIDs) {
					return nil, fmt.Errorf("审阅范围缺少正文: %w", model.ErrNotFound)
				}
				material := checkMaterial{Chapters: chapters, ReviewFindings: base.FindingViews(findings), reviewChecks: verdict.Checks}
				if feedback, err := r.checkSubmission(ctx, operation, check, base, material, args.Responses); err != nil || feedback != nil {
					return feedback, err
				}
			}
			verdict, err = submitVerdict(verdict)
			if err != nil {
				return nil, err
			}
			status := model.ReviewPass
			if verdict.Blocking() > 0 {
				status = model.ReviewBlocked
			}
			return json.Marshal(struct {
				Status string `json:"status"`
			}{status})
		}, nil
	default:
		return nil, fmt.Errorf("worker tool %q has no host implementation: %w", name, model.ErrInvalid)
	}
}

// reviewFindings 读取审阅记录当前版本的发现。同一执行内工作区只有本执行串行写入，
// 当前版本就是模型刚写完的那份；提交后被改由收尾时的证据检查拒绝。
func (r *Runtime) reviewFindings(ctx context.Context, operation model.Operation, key string) ([]model.ReviewFinding, error) {
	artifact, err := r.store.GetWorkspaceArtifact(ctx, operation.ID, key)
	if err != nil {
		return nil, fmt.Errorf("read review record %q (write it with workspace_put_review first): %w", key, err)
	}
	if artifact.MediaType != model.ReviewArtifactMediaType {
		return nil, fmt.Errorf("workspace artifact %q is not a review record: %w", key, model.ErrInvalid)
	}
	var findings []model.ReviewFinding
	if err := DecodeToolArgs(artifact.Content, &findings); err != nil {
		return nil, fmt.Errorf("decode review record %q: %w", key, err)
	}
	return findings, nil
}

// DecodeToolArgs 在解码前检查每个对象。encoding/json 对重名字段取后值，会把前一段正文静默丢掉。
func DecodeToolArgs(raw json.RawMessage, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := checkToolValue(decoder); err != nil {
		return fmt.Errorf("decode tool arguments: %w", err)
	}
	if err := model.DecodeStrict(raw, target); err != nil {
		return fmt.Errorf("decode tool arguments: %w", err)
	}
	return nil
}

func checkToolValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	if token != json.Delim('{') && token != json.Delim('[') {
		return nil
	}
	seen := make(map[string]bool)
	for decoder.More() {
		if token == json.Delim('{') {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok {
				return fmt.Errorf("字段名必须是字符串")
			}
			if seen[name] {
				return fmt.Errorf("同一对象内重复字段 %q，前面的内容会丢失。请完整重发，数组的每一项分别用 {} 包裹", name)
			}
			seen[name] = true
		}
		if err := checkToolValue(decoder); err != nil {
			return err
		}
	}
	_, err = decoder.Token()
	return err
}

type chapterProgress struct {
	Words        int               `json:"words,omitempty"`
	Min          int               `json:"min_words,omitempty"`
	Max          int               `json:"max_words,omitempty"`
	Adjust       string            `json:"adjust,omitempty"`
	BlockWords   map[string]int    `json:"block_words,omitempty"`
	ReplaceRange map[string][2]int `json:"replace_range,omitempty"`
}

func progressOf(input model.TaskInput, chapter model.ManuscriptChapter) chapterProgress {
	p := chapterProgress{Words: chapter.Runes()}
	for _, d := range model.TaskDirectives(input) {
		low, high, _ := d.Constraints.Bounds()
		p.Min = max(p.Min, low)
		if high > 0 && (p.Max == 0 || high < p.Max) {
			p.Max = high
		}
	}
	switch {
	case p.Max > 0 && p.Min > p.Max:
		p.Adjust = "字数要求冲突，无法提交，请明确返回工具错误"
	case p.Words < p.Min:
		target := p.Min
		if p.Max > 0 {
			target += (p.Max - p.Min) / 2
		}
		p.Adjust = fmt.Sprintf("目标 %d 字，补约 %d 字。选一段扩写具体行动，用 workspace_replace_block 一次补足，合规再提交", target, target-p.Words)
	}
	var longest string
	if p.Adjust != "" || p.Max > 0 {
		p.BlockWords = make(map[string]int, len(chapter.Blocks))
		for _, b := range chapter.Blocks {
			words := utf8.RuneCountInString(b.Text)
			p.BlockWords[b.ID] = words
			if words > p.BlockWords[longest] {
				longest = b.ID
			}
			// 保持其他段落原样，反推这一整段替换后的可用字数。
			other := p.Words - words
			if p.Max > 0 && p.Max >= p.Min && other <= p.Max {
				if p.ReplaceRange == nil {
					p.ReplaceRange = make(map[string][2]int)
				}
				p.ReplaceRange[b.ID] = [2]int{max(0, p.Min-other), p.Max - other}
			}
		}
	}
	if p.Max > 0 && p.Min <= p.Max && p.Words > p.Max {
		p.suggestCut(longest)
	}
	return p
}

func (p *chapterProgress) suggestCut(longest string) {
	target := p.Max
	if p.Min > 0 {
		target = p.Min + (p.Max-p.Min)/2
	}
	// 先削减最长段，最多建议缩到目标均长。下一次回执按实稿重新选段。
	size := p.BlockWords[longest]
	goal := size - (p.Words - target)
	avg := target / len(p.BlockWords)
	if goal > 0 && goal >= avg {
		p.Adjust = fmt.Sprintf("用 workspace_replace_block 只改 %s，从 %d 字缩为约 %d 字。删减重复描述，保留具体时间、数字和转折。", longest, size, goal)
		return
	}
	p.ReplaceRange = nil
	goal = avg
	if goal == 0 {
		p.Adjust = fmt.Sprintf("目标 %d 字，现有段落数超过目标字数。请合并零碎段落，用 workspace_put_chapter 写回完整精简稿。", target)
		return
	}
	p.Adjust = fmt.Sprintf("下一步用 workspace_replace_block 只改 %s，从 %d 字缩为约 %d 字，需减约 %d 字。把整段改写成一两句转述。保留原文的时间、数额、矛盾和段尾转折，删掉重复动作。不要照抄或只改标点。按新回执继续。", longest, size, goal, size-goal)
}

func chapterReceipt(artifact model.WorkspaceArtifact, input model.TaskInput, chapter model.ManuscriptChapter) (json.RawMessage, error) {
	return json.Marshal(struct {
		workspaceReceipt
		chapterProgress
	}{receiptOf(artifact), progressOf(input, chapter)})
}

type workspaceReceipt struct {
	Key     string `json:"key"`
	Version int64  `json:"version"`
}

func receiptOf(artifact model.WorkspaceArtifact) workspaceReceipt {
	return workspaceReceipt{Key: artifact.Key, Version: artifact.Version}
}
