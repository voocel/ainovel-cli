package profile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/app/resource"
	"github.com/voocel/ainovel-cli/internal/domain/derive"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
)

type CompileCommand struct {
	ProjectID       string
	Revision        model.Revision
	Kind            model.OperationKind
	Input           json.RawMessage
	Packs           []resource.PackRef
	CreatorProfiles []resource.CreatorProfileRef
	CreatedAt       time.Time
}

func (s *Compiler) Compile(ctx context.Context, command CompileCommand) (prompt.Compiled, error) {
	target := model.AuthorityTarget{Kind: model.AuthorityProject, ID: command.ProjectID}
	revision := command.Revision
	capability, err := prompt.BuiltinCapability(command.Kind)
	if err != nil {
		return prompt.Compiled{}, err
	}
	// 资产自动装配（D31）：命令未显式指定时，按 Project 的固定引用加载已启用的
	// Pack 与 Creator Profile——给这本书固定一套风格与方法，此后自动沿用。
	if slices.ContainsFunc(command.Packs, func(ref resource.PackRef) bool { return ref.Revision == 0 }) {
		command.Packs, err = s.projects.PinPacks(ctx, command.Packs, "system", command.CreatedAt)
		if err != nil {
			return prompt.Compiled{}, err
		}
	}
	var overlayRules []string
	if revision > model.InitialRevision {
		packs, profiles, err := s.pinnedAssets(ctx, target, revision)
		if err != nil {
			return prompt.Compiled{}, err
		}
		if command.Packs == nil {
			command.Packs = packs
		}
		if len(command.CreatorProfiles) == 0 {
			command.CreatorProfiles = profiles
		}
		overlays, err := projectdoc.LoadDocuments[model.ProjectOverlay](ctx, s.store, target, model.DocumentOverlay, revision)
		if err != nil {
			return prompt.Compiled{}, err
		}
		if len(overlays) > 0 {
			overlayRules = overlays[0].Rules
		}
	}
	packs, creatorProfiles, err := s.loadAssets(ctx, command.Packs, command.CreatorProfiles)
	if err != nil {
		return prompt.Compiled{}, err
	}
	policy := derive.WithContext(prompt.PackStack(packs).Context())
	viewKey, err := policy.ViewKey(command.Kind, command.Input)
	if err != nil {
		return prompt.Compiled{}, err
	}
	var intent model.Intent
	var view derive.ModelView
	cached, err := s.store.GetDerivedDocument(ctx, command.ProjectID, revision, derive.ViewKind, viewKey)
	switch {
	case err == nil:
		intentDocument, err := s.store.GetDocument(ctx, target, model.DocumentRef{Kind: model.DocumentIntent, ID: model.SingletonDocumentID}, revision)
		if err != nil {
			return prompt.Compiled{}, err
		}
		if err := json.Unmarshal(intentDocument.Content, &intent); err != nil {
			return prompt.Compiled{}, fmt.Errorf("decode project intent: %w", err)
		}
		if err := json.Unmarshal(cached.Content, &view); err != nil {
			return prompt.Compiled{}, fmt.Errorf("decode cached model view: %w", err)
		}
	case errors.Is(err, model.ErrNotFound):
		project, err := s.projects.Project(ctx, command.ProjectID, revision)
		if err != nil {
			return prompt.Compiled{}, err
		}
		intent = project.Intent
		content := contentOf(project)
		epoch, err := s.epoch(ctx, target, content, command.Kind, command.Input)
		if err != nil {
			return prompt.Compiled{}, err
		}
		view, err = policy.BuildModelView(content, epoch, command.Kind, command.Input)
		if err != nil {
			return prompt.Compiled{}, err
		}
		payload, err := json.Marshal(view)
		if err != nil {
			return prompt.Compiled{}, fmt.Errorf("encode model view: %w", err)
		}
		// 以落库的那份为准：并发编译同一任务时，所有人拿到同一份视图。
		stored, err := s.store.SaveDerivedDocument(ctx, model.DerivedDocument{
			ProjectID: command.ProjectID, Revision: revision, Kind: derive.ViewKind,
			Key: viewKey, Content: payload, CreatedAt: command.CreatedAt,
		})
		if err != nil {
			return prompt.Compiled{}, err
		}
		if err := json.Unmarshal(stored.Content, &view); err != nil {
			return prompt.Compiled{}, fmt.Errorf("decode model view: %w", err)
		}
	default:
		return prompt.Compiled{}, err
	}
	ownership, err := json.Marshal(view.Ownership)
	if err != nil {
		return prompt.Compiled{}, fmt.Errorf("encode ownership view: %w", err)
	}
	storyContext, err := json.Marshal(view.Context)
	if err != nil {
		return prompt.Compiled{}, fmt.Errorf("encode story context: %w", err)
	}
	var book json.RawMessage
	if view.Book != nil {
		if book, err = json.Marshal(view.Book); err != nil {
			return prompt.Compiled{}, fmt.Errorf("encode story book: %w", err)
		}
	}
	records := make([]json.RawMessage, len(view.Records))
	for i, record := range view.Records {
		if records[i], err = json.Marshal(record); err != nil {
			return prompt.Compiled{}, fmt.Errorf("encode story record: %w", err)
		}
	}
	return s.prompts.Reload(ctx, prompt.CompileRequest{
		ProjectID: command.ProjectID,
		Worker:    capability.Worker, Packs: packs, CreatorProfiles: creatorProfiles,
		Intent: intent, Ownership: ownership, OverlayRules: overlayRules,
		StoryBook: book, StoryRecords: records, StoryContext: storyContext, Task: view.Task,
		BaseRevision: revision, ProjectOverlayRevision: revision,
	}, command.CreatedAt)
}

func contentOf(project projectdoc.Snapshot) derive.ProjectContent {
	return derive.ProjectContent{
		ID: project.ID, Revision: project.Revision, Intent: project.Intent, Compass: project.Compass, Plan: project.Plan, Entities: project.Entities, Canon: project.Canon,
		Manuscript: project.Manuscript, Ownership: project.Ownership,
	}
}

// epoch 往回找分层任务的纪元（D100）：同一故事弧里连续的写章提交，按弧层的体量上限截出
// 最后一段；纪元起点的作品内容是全书层的来源。规划任务不分层，返回 nil。
func (s *Compiler) epoch(ctx context.Context, target model.AuthorityTarget, content derive.ProjectContent, kind model.OperationKind, task json.RawMessage) (*derive.Epoch, error) {
	arc, layered, err := derive.EpochArc(content, kind, task)
	if err != nil || !layered {
		return nil, err
	}
	var changes []model.ChangeSet
	for revision := content.Revision; revision > model.InitialRevision; revision-- {
		change, err := s.store.GetChangeSetByRevision(ctx, target, revision)
		if err != nil {
			return nil, err
		}
		continues, err := derive.Continues(change, arc, content.Plan)
		if err != nil {
			return nil, err
		}
		if !continues {
			break
		}
		changes = append(changes, change)
	}
	slices.Reverse(changes)
	changes = changes[derive.EpochStart(changes):]
	base := content
	if len(changes) > 0 {
		project, err := s.projects.Project(ctx, content.ID, changes[0].NewRevision-1)
		if err != nil {
			return nil, err
		}
		base = contentOf(project)
	}
	return &derive.Epoch{Base: base, Changes: changes}, nil
}

// pinnedAssets 是作品在 revision 上固定的 Pack 与 Creator Profile 引用（D31）。
func (s *Compiler) pinnedAssets(ctx context.Context, target model.AuthorityTarget, revision model.Revision) ([]resource.PackRef, []resource.CreatorProfileRef, error) {
	assets, err := projectdoc.LoadDocuments[model.ProjectAssetRefs](ctx, s.store, target, model.DocumentAssets, revision)
	if err != nil || len(assets) == 0 {
		return nil, nil, err
	}
	var packs []resource.PackRef
	for _, ref := range assets[0].Packs {
		packs = append(packs, resource.PackRef{ID: ref.ID, Revision: ref.Revision})
	}
	var profiles []resource.CreatorProfileRef
	for _, ref := range assets[0].CreatorProfiles {
		profiles = append(profiles, resource.CreatorProfileRef{ID: ref.ID, Scope: ref.Scope, Revision: ref.Revision})
	}
	return packs, profiles, nil
}

// loadAssets 按引用读出 Pack 与 Creator Profile 的内容。
func (s *Compiler) loadAssets(ctx context.Context, packRefs []resource.PackRef, profileRefs []resource.CreatorProfileRef) ([]prompt.VersionedPack, []prompt.VersionedCreatorProfile, error) {
	packs := make([]prompt.VersionedPack, len(packRefs))
	for i, ref := range packRefs {
		pack, err := resource.LoadPack(ctx, s.store, ref)
		if err != nil {
			return nil, nil, err
		}
		packs[i] = pack
	}
	profiles := make([]prompt.VersionedCreatorProfile, len(profileRefs))
	for i, ref := range profileRefs {
		profile, err := resource.LoadCreatorProfile(ctx, s.store, ref)
		if err != nil {
			return nil, nil, err
		}
		profiles[i] = profile
	}
	return packs, profiles, nil
}
