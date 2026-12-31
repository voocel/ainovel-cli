package profile

import (
	"context"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
)

// CompileChief 按这本书此刻固定的 Pack 与 Creator Profile 编译主编的稳定前缀（D74）。
// 前缀在回合内冻结，工作台切包后在下一回合重编。书级创作规则
// （Project Overlay）是写作方法，主编不写正文，不叠加。
func (s *Compiler) CompileChief(ctx context.Context, projectID string, tools []prompt.ToolSchema) (prompt.ChiefPrompt, error) {
	target := model.AuthorityTarget{Kind: model.AuthorityProject, ID: projectID}
	revision, err := s.store.CurrentRevision(ctx, target)
	if err != nil {
		return prompt.ChiefPrompt{}, err
	}
	request, err := s.chiefRequest(ctx, target, revision)
	if err != nil {
		return prompt.ChiefPrompt{}, err
	}
	request.Tools = tools
	return prompt.CompileChief(request)
}

func (s *Compiler) CompileChiefAdvice(ctx context.Context, projectID string, revision model.Revision) (prompt.ChiefPrompt, error) {
	request, err := s.chiefRequest(ctx, model.AuthorityTarget{Kind: model.AuthorityProject, ID: projectID}, revision)
	if err != nil {
		return prompt.ChiefPrompt{}, err
	}
	return prompt.CompileChiefAdvice(request)
}

func (s *Compiler) chiefRequest(ctx context.Context, target model.AuthorityTarget, revision model.Revision) (prompt.ChiefRequest, error) {
	packRefs, profileRefs, err := s.pinnedAssets(ctx, target, revision)
	if err != nil {
		return prompt.ChiefRequest{}, err
	}
	packs, profiles, err := s.loadAssets(ctx, packRefs, profileRefs)
	if err != nil {
		return prompt.ChiefRequest{}, err
	}
	return prompt.ChiefRequest{ProjectID: target.ID, Packs: packs, CreatorProfiles: profiles}, nil
}
