package capability

import (
	"context"
	"encoding/json"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/workspace"
)

// 首次改稿以任务冻结的正文为工作稿，续跑和接手前任草稿时保留已有编辑。
func (r *Runtime) prepareRevisionDraft(ctx context.Context, op model.Operation, task model.TaskInput, artifacts []model.WorkspaceArtifact) error {
	var id string
	switch t := task.(type) {
	case *model.RewriteChapterInput:
		id = t.ChapterID
	case *model.ReworkChapterInput:
		id = t.ChapterID
	default:
		return nil
	}
	for _, artifact := range artifacts {
		if artifact.Key == workspace.ChapterKey {
			return nil
		}
	}
	ref := model.DocumentRef{Kind: model.DocumentManuscript, ID: id}
	doc, err := r.store.GetDocument(ctx, op.Target, ref, op.Snapshot.BaseRevision)
	if err != nil {
		return err
	}
	draft := workspace.Draft{Revision: op.Snapshot.BaseRevision}
	if err := json.Unmarshal(doc.Content, &draft.Chapter); err != nil {
		return err
	}
	draft.Chapter.Author = model.AuthorAI
	draft.Chapter.DependsOn = nil // 提交时按实际申报的事实重新生成
	_, err = r.workspace.PutChapter(ctx, op.ID, draft, op.Attempt, r.now())
	return err
}

// chapterDrafts 取写章任务的本章工作稿：正文只经工作稿提交，一次任务只有一份（D86）。章节
// 是否是任务目标、字数与事实变化等契约由 changes.Validate 统一执行（D64）。
func (r *Runtime) chapterDrafts(ctx context.Context, operation model.Operation) ([]model.ManuscriptChapter, error) {
	if operation.Kind != model.OperationWriteChapter && operation.Kind != model.OperationRewriteChapter && operation.Kind != model.OperationReworkChapter {
		return nil, nil
	}
	draft, err := r.workspace.Chapter(ctx, operation.ID)
	if err != nil {
		return nil, err
	}
	return []model.ManuscriptChapter{draft.Chapter}, nil
}
