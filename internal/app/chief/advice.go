package chief

import (
	"context"
	"fmt"
	"strings"

	"github.com/voocel/ainovel-cli/internal/app/novel"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/capability"
)

type Advice struct {
	RunID    string                   `json:"run_id"`
	Revision model.Revision           `json:"revision"`
	State    model.CreationRunState   `json:"state"`
	Reason   string                   `json:"state_reason,omitempty"`
	Chapter  int                      `json:"chapter,omitempty"`
	Advice   *capability.RepairAdvice `json:"advice,omitempty"`
	Model    string                   `json:"model,omitempty"`
	Usage    *model.Usage             `json:"usage,omitempty"`
}

// Advise 只对当前轮次的修订僵局请求建议，不打开有工具权限的主编会话。
func (s *Service) Advise(ctx context.Context, runID string) (Advice, error) {
	requested, err := s.runs.CreationRun(ctx, runID)
	if err != nil {
		return Advice{}, err
	}
	run, ok, err := s.runs.LatestCreationRun(ctx, requested.ProjectID)
	if err != nil {
		return Advice{}, err
	}
	if !ok || run.ID != runID {
		return Advice{}, fmt.Errorf("只能分析当前创作轮次，%q 已过期", runID)
	}
	target := model.AuthorityTarget{Kind: model.AuthorityProject, ID: run.ProjectID}
	revision, err := s.store.CurrentRevision(ctx, target)
	if err != nil {
		return Advice{}, err
	}
	result := Advice{RunID: runID, Revision: revision, State: run.State, Reason: run.DisplayReason()}
	if run.State != model.RunWaitingUser {
		return result, nil
	}
	if run.WaitingOperationID != "" {
		if _, pending, err := s.runs.WaitingProposal(ctx, runID); err != nil || pending {
			return result, err
		}
	}
	if _, pending, err := s.decisions.PendingDraft(ctx, run.ProjectID); err != nil || pending {
		return result, err
	}
	project, err := s.projects.Project(ctx, run.ProjectID, revision)
	if err != nil {
		return Advice{}, err
	}
	held, err := s.reviews.RepairHold(ctx, project, run)
	if err != nil || held == nil {
		return result, err
	}
	input := repairCase(held)
	if input.Text == "" || len(input.Findings) == 0 {
		return Advice{}, fmt.Errorf("无法找到卡住章节的正文或有效阻塞意见")
	}
	binding, ok := s.models.Binding(model.ChiefRole)
	if !ok {
		return Advice{}, fmt.Errorf("还没有可用的主编模型，请先配置模型")
	}
	compiled, err := s.prompts.CompileChiefAdvice(ctx, run.ProjectID, revision)
	if err != nil {
		return Advice{}, err
	}
	advice, usage, err := capability.AdviseRepair(ctx, binding, compiled, run.ProjectID, runID, input)
	if err != nil {
		return Advice{}, err
	}
	result.Chapter, result.Advice, result.Model, result.Usage = input.Chapter, &advice, binding.Model, &usage
	return result, nil
}

func repairCase(held *novel.RepairHold) capability.RepairCase {
	paragraphs := make([]string, len(held.Chapter.Blocks))
	for i, block := range held.Chapter.Blocks {
		paragraphs[i] = block.Text
	}
	input := capability.RepairCase{
		Chapter: held.Chapter.Number, Title: held.Plan.Title, Summary: held.Plan.Summary, Turn: held.Plan.Turn,
		Text: strings.Join(paragraphs, "\n"), Findings: held.Findings,
	}
	for _, req := range held.Requirements {
		text := req.Text
		if req.Forbidden {
			text = "禁止：" + text
		}
		input.Requirements = append(input.Requirements, text)
	}
	return input
}
