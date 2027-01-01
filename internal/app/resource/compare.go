package resource

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	packloader "github.com/voocel/ainovel-cli/internal/infra/capability/pack"
	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
)

type ComparePackCommand struct {
	Task            string
	Base, Candidate []PackRef
	Dir             string
}

type PackTrial struct {
	model.PackSample
	Packs []PackRef                        `json:"packs"`
	Runes int                              `json:"runes"`
	Evals map[string]packloader.EvalResult `json:"evals"`
}

type PackComparison struct {
	Task      string    `json:"task"`
	Base      PackTrial `json:"base"`
	Candidate PackTrial `json:"candidate"`
}

func (s *Catalog) ComparePacks(ctx context.Context, cmd ComparePackCommand) (PackComparison, error) {
	var result PackComparison
	result.Task = strings.TrimSpace(cmd.Task)
	if result.Task == "" {
		return result, fmt.Errorf("请填写试写任务: %w", model.ErrInvalid)
	}
	if s.designer == nil {
		return result, fmt.Errorf("当前执行器不支持试写: %w", model.ErrInvalid)
	}
	base, err := s.packStack(ctx, cmd.Base, "")
	if err != nil {
		return result, fmt.Errorf("基准组: %w", err)
	}
	candidate, err := s.packStack(ctx, cmd.Candidate, cmd.Dir)
	if err != nil {
		return result, fmt.Errorf("候选组: %w", err)
	}
	var previews [2]prompt.PackPreview
	trials := [2]*PackTrial{&result.Base, &result.Candidate}
	for i, stack := range []prompt.PackStack{base, candidate} {
		previews[i], err = stack.Preview("writer.compose")
		if err != nil {
			return result, err
		}
		trials[i].Packs = make([]PackRef, 0, len(stack))
		for _, p := range stack {
			trials[i].Packs = append(trials[i].Packs, PackRef{ID: p.Manifest.ID, Revision: p.Revision})
		}
	}
	// 模型调用前校验候选组的检查项，两篇正文共用同一份规则。
	plans := make(map[string]packloader.EvalPlan)
	for _, p := range candidate {
		if len(p.Manifest.EvalData) == 0 {
			continue
		}
		plan, err := packloader.ParseEvals(p.Manifest)
		if err != nil {
			return result, fmt.Errorf("候选包 %q: %w", p.Manifest.ID, err)
		}
		plans[p.Manifest.ID] = plan
	}
	samples, err := s.designer.SamplePacks(ctx, result.Task, previews)
	if err != nil {
		return result, err
	}
	for i, trial := range trials {
		trial.PackSample = samples[i]
		trial.Runes = utf8.RuneCountInString(trial.Text)
		trial.Evals = make(map[string]packloader.EvalResult, len(plans))
		for id, plan := range plans {
			trial.Evals[id] = plan.Evaluate(trial.Text)
		}
	}
	return result, nil
}
