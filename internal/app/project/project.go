package project

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/voocel/ainovel-cli/internal/domain/change"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/store"
)

type PackResolver interface {
	DefaultPacks() []model.ProjectPackRef
	PinPacks(context.Context, []model.ProjectPackRef, string, time.Time) ([]model.ProjectPackRef, error)
}

type Repository struct {
	store   *store.Store
	changes *change.Engine
	packs   PackResolver
}

func New(s *store.Store, changes *change.Engine, packs PackResolver) *Repository {
	return &Repository{store: s, changes: changes, packs: packs}
}

type ProjectDraft struct {
	Packs      []model.ProjectPackRef `json:"packs"` // 省略使用默认包，空数组表示不启用任何包。
	Intent     model.Intent           `json:"intent"`
	Plan       []model.PlanNode       `json:"plan"`
	Entities   []model.Entity         `json:"entities,omitempty"`
	Canon      []model.CanonFact      `json:"canon"`
	Ownership  []model.OwnershipRule  `json:"ownership"`
	Directives []model.Directive      `json:"directives,omitempty"`
	// Approval 是初始化事务写入权威的审批策略（§6.3）；留空即 auto，建书总会写入。
	Approval model.ApprovalPolicy `json:"approval,omitempty"`
}

type CreateProjectCommand struct {
	ProjectID      string
	ChangeID       string
	UserID         string
	Reason         string
	Draft          ProjectDraft
	PinnedProfiles []model.ProjectProfileRef
	CreatedAt      time.Time
}

type Snapshot struct {
	ID       string            `json:"id"`
	Revision model.Revision    `json:"revision"`
	Intent   model.Intent      `json:"intent"`
	Compass  *model.Compass    `json:"compass,omitempty"` // 故事罗盘（D63），尚未给出为 nil
	Plan     []model.PlanNode  `json:"plan"`
	Entities []model.Entity    `json:"entities,omitempty"`
	Canon    []model.CanonFact `json:"canon"`
	// CanonRecorded 是按历史来源记录重建的最近入账版本；状态转移到后章不会抹除旧章记录。
	CanonRecorded map[string]model.Revision `json:"-"`
	Manuscript    []model.ManuscriptChapter `json:"manuscript"`
	Ownership     []model.OwnershipRule     `json:"ownership"`
	Directives    []model.Directive         `json:"directives,omitempty"`
	Attachments   []model.Attachment        `json:"attachments,omitempty"`
	// Adjudications 是全部用户裁决记录（含撤回，D43）；有效性由证据层按基线判定。
	Adjudications []model.Adjudication    `json:"adjudications,omitempty"`
	Approval      model.ApprovalPolicy    `json:"approval,omitempty"`
	Overlay       []string                `json:"overlay,omitempty"`
	Assets        *model.ProjectAssetRefs `json:"assets,omitempty"`
	// Index 是快照内每份文档的最后变化 revision 与结构依赖，供证据基线构造与失效判定（D48）。
	Index DocumentIndex `json:"-"`
}

type DocumentIndex map[string]DocumentEntry

type DocumentEntry struct {
	Ref          model.DocumentRef
	Revision     model.Revision
	Dependencies []model.DocumentRef
}

func (index DocumentIndex) Add(document model.DocumentVersion) error {
	dependencies, err := model.DocumentDependencies(document.Document, document.Content)
	if err != nil {
		return fmt.Errorf("index %s: %w", document.Document.Key(), err)
	}
	index[document.Document.Key()] = DocumentEntry{
		Ref: document.Document, Revision: document.Revision, Dependencies: dependencies,
	}
	return nil
}

// DeleteProject 永久删除一部作品的全部数据；进行中（running）的创作需先取消。
func (s *Repository) DeleteProject(ctx context.Context, projectID string) error {
	return s.store.DeleteProject(ctx, projectID)
}

// PinPacks 冻结单次创作明确选择的版本，整轮沿用。
func (s *Repository) PinPacks(ctx context.Context, refs []model.ProjectPackRef, user string, at time.Time) ([]model.ProjectPackRef, error) {
	return s.packs.PinPacks(ctx, refs, user, at)
}

func (s *Repository) CreateProject(ctx context.Context, command CreateProjectCommand) (Snapshot, error) {
	target := model.AuthorityTarget{Kind: model.AuthorityProject, ID: command.ProjectID}
	selection := command.Draft.Packs
	if selection == nil {
		selection = s.packs.DefaultPacks()
	}
	packs, err := s.packs.PinPacks(ctx, selection, command.UserID, command.CreatedAt)
	if err != nil {
		return Snapshot{}, fmt.Errorf("pin project packs: %w", err)
	}
	patches, err := projectDraftPatches(command.Draft, model.ProjectAssetRefs{Packs: packs, CreatorProfiles: command.PinnedProfiles})
	if err != nil {
		return Snapshot{}, err
	}
	proposal := model.Proposal{
		ID: command.ChangeID, Target: target, BaseRevision: model.InitialRevision,
		Author: model.Author{Kind: model.AuthorUser, ID: command.UserID},
		Reason: command.Reason, Patches: patches,
		ApprovalState: model.ApprovalPending, CreatedAt: command.CreatedAt,
	}
	committed, err := s.changes.CommitUser(ctx, proposal)
	if err != nil {
		return Snapshot{}, err
	}
	return s.Project(ctx, command.ProjectID, committed.NewRevision)
}

func (s *Repository) Project(ctx context.Context, projectID string, revision model.Revision) (Snapshot, error) {
	target := model.AuthorityTarget{Kind: model.AuthorityProject, ID: projectID}
	if revision == model.InitialRevision {
		var err error
		revision, err = s.store.CurrentRevision(ctx, target)
		if err != nil {
			return Snapshot{}, err
		}
	}
	result := Snapshot{ID: projectID, Revision: revision, Index: DocumentIndex{}}
	intent, err := s.store.GetDocument(ctx, target, model.DocumentRef{Kind: model.DocumentIntent, ID: model.SingletonDocumentID}, revision)
	if err != nil {
		return Snapshot{}, err
	}
	if err := json.Unmarshal(intent.Content, &result.Intent); err != nil {
		return Snapshot{}, fmt.Errorf("decode project intent: %w", err)
	}
	if err := result.Index.Add(intent); err != nil {
		return Snapshot{}, err
	}
	compass, err := loadIndexedDocuments[model.Compass](ctx, s.store, target, model.DocumentCompass, revision, result.Index)
	if err != nil {
		return Snapshot{}, err
	}
	if len(compass) > 0 {
		result.Compass = &compass[0]
	}
	if result.Plan, err = loadIndexedDocuments[model.PlanNode](ctx, s.store, target, model.DocumentPlan, revision, result.Index); err != nil {
		return Snapshot{}, err
	}
	if result.Entities, err = loadIndexedDocuments[model.Entity](ctx, s.store, target, model.DocumentEntity, revision, result.Index); err != nil {
		return Snapshot{}, err
	}
	if result.Canon, err = loadIndexedDocuments[model.CanonFact](ctx, s.store, target, model.DocumentCanon, revision, result.Index); err != nil {
		return Snapshot{}, err
	}
	if result.CanonRecorded, err = s.canonRecorded(ctx, target, revision); err != nil {
		return Snapshot{}, err
	}
	if result.Manuscript, err = loadIndexedDocuments[model.ManuscriptChapter](ctx, s.store, target, model.DocumentManuscript, revision, result.Index); err != nil {
		return Snapshot{}, err
	}
	if result.Ownership, err = loadIndexedDocuments[model.OwnershipRule](ctx, s.store, target, model.DocumentOwnership, revision, result.Index); err != nil {
		return Snapshot{}, err
	}
	if result.Directives, err = loadIndexedDocuments[model.Directive](ctx, s.store, target, model.DocumentDirective, revision, result.Index); err != nil {
		return Snapshot{}, err
	}
	if result.Attachments, err = loadIndexedDocuments[model.Attachment](ctx, s.store, target, model.DocumentAttachment, revision, result.Index); err != nil {
		return Snapshot{}, err
	}
	if result.Adjudications, err = loadIndexedDocuments[model.Adjudication](ctx, s.store, target, model.DocumentAdjudication, revision, result.Index); err != nil {
		return Snapshot{}, err
	}
	settings, err := loadIndexedDocuments[model.ApprovalSetting](ctx, s.store, target, model.DocumentApproval, revision, result.Index)
	if err != nil {
		return Snapshot{}, err
	}
	if len(settings) > 0 {
		result.Approval = settings[0].Policy
	}
	overlays, err := loadIndexedDocuments[model.ProjectOverlay](ctx, s.store, target, model.DocumentOverlay, revision, result.Index)
	if err != nil {
		return Snapshot{}, err
	}
	if len(overlays) > 0 {
		result.Overlay = overlays[0].Rules
	}
	assets, err := loadIndexedDocuments[model.ProjectAssetRefs](ctx, s.store, target, model.DocumentAssets, revision, result.Index)
	if err != nil {
		return Snapshot{}, err
	}
	if len(assets) > 0 {
		refs := assets[0]
		result.Assets = &refs
	}
	return result, nil
}

func (s *Repository) DerivedDocuments(
	ctx context.Context,
	projectID string,
	revision model.Revision,
) ([]model.DerivedDocument, error) {
	if revision == model.InitialRevision {
		var err error
		revision, err = s.store.CurrentRevision(ctx, model.AuthorityTarget{Kind: model.AuthorityProject, ID: projectID})
		if err != nil {
			return nil, err
		}
	}
	return s.store.ListDerivedDocuments(ctx, projectID, revision)
}

// projectDraftPatches 是建书的补丁：与导入同一份投影→文档映射，按文档键排序。审批策略
// 总会写入，作品快照因此总有确定的策略。
func projectDraftPatches(draft ProjectDraft, refs model.ProjectAssetRefs) ([]model.Patch, error) {
	var assets *model.ProjectAssetRefs
	if len(refs.Packs) > 0 || len(refs.CreatorProfiles) > 0 {
		if err := refs.Validate(); err != nil {
			return nil, err
		}
		assets = &refs
	}
	if draft.Approval == "" {
		draft.Approval = model.ApprovalAuto
	}
	documents, err := projectionDocuments(ProjectProjection{
		Intent: draft.Intent, Plan: draft.Plan, Entities: draft.Entities, Canon: draft.Canon,
		Ownership: draft.Ownership, Directives: draft.Directives, Approval: draft.Approval, Assets: assets,
	})
	if err != nil {
		return nil, err
	}
	keys := slices.Sorted(maps.Keys(documents))
	patches := make([]model.Patch, len(keys))
	for i, key := range keys {
		patches[i] = model.Patch{Document: documents[key].Document, Operation: model.PatchPut, Content: documents[key].Content}
	}
	return patches, nil
}

func LoadDocuments[T any](
	ctx context.Context,
	authorityStore *store.Store,
	target model.AuthorityTarget,
	kind model.DocumentKind,
	revision model.Revision,
) ([]T, error) {
	return loadIndexedDocuments[T](ctx, authorityStore, target, kind, revision, nil)
}

// loadIndexedDocuments 解码一类文档并把版本与依赖登记进 index（nil 表示不登记）。
func loadIndexedDocuments[T any](
	ctx context.Context,
	authorityStore *store.Store,
	target model.AuthorityTarget,
	kind model.DocumentKind,
	revision model.Revision,
	index DocumentIndex,
) ([]T, error) {
	documents, err := authorityStore.ListDocuments(ctx, target, kind, revision)
	if err != nil {
		return nil, err
	}
	values := make([]T, 0, len(documents))
	for _, document := range documents {
		var value T
		if err := json.Unmarshal(document.Content, &value); err != nil {
			return nil, fmt.Errorf("decode %s document %q: %w", kind, document.Document.ID, err)
		}
		if index != nil {
			if err := index.Add(document); err != nil {
				return nil, err
			}
		}
		values = append(values, value)
	}
	return values, nil
}

func IsNotFound(err error) bool { return errors.Is(err, model.ErrNotFound) }
