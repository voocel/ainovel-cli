package bootstrap_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	decisions "github.com/voocel/ainovel-cli/internal/app/decision"
	"github.com/voocel/ainovel-cli/internal/app/novel"
	profiles "github.com/voocel/ainovel-cli/internal/app/profile"
	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	resources "github.com/voocel/ainovel-cli/internal/app/resource"
	tasks "github.com/voocel/ainovel-cli/internal/app/task"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
	"github.com/voocel/ainovel-cli/internal/infra/store"
)

func TestCreateProjectAndStartOperationFreezeExecutionProfile(t *testing.T) {
	ctx := context.Background()
	authorityStore := openTestStore(t)
	service := newTestApp(authorityStore)
	now := testTime()
	project, err := service.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-1", ChangeID: "create-book-1", UserID: "user-1",
		Reason: "按详细大纲创建作品", Draft: testProjectDraft(), CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	if project.Revision != 1 || len(project.Plan) != 4 || len(project.Ownership) != 2 {
		t.Fatalf("project = %#v", project)
	}
	repeated, err := service.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-1", ChangeID: "create-book-1", UserID: "user-1",
		Reason: "按详细大纲创建作品", Draft: testProjectDraft(), CreatedAt: now.Add(time.Minute),
	})
	if err != nil || repeated.Revision != 1 {
		t.Fatalf("idempotent create = revision %d, %v", repeated.Revision, err)
	}

	first, err := service.Tasks.StartOperation(ctx, tasks.StartOperationCommand{
		OperationID: "write-1", ProjectID: project.ID,
		RunID:          ensureTestRun(t, ctx, authorityStore, project.ID, now),
		Kind:           model.OperationWriteChapter,
		Input:          json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`),
		ApprovalPolicy: model.ApprovalManual, CreatedAt: now.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("start first operation: %v", err)
	}
	if first.Snapshot.ConfigDigest == "" {
		t.Fatal("operation did not freeze an execution profile")
	}

	profile := model.CreatorProfile{ID: "user-1", Scope: "global", ExplicitRules: []string{"避免长段说教"}}
	if _, err := service.Resources.SaveCreatorProfile(ctx, "profile-1", "user-1", "保存全局偏好", profile, now.Add(90*time.Second)); err != nil {
		t.Fatalf("save creator profile: %v", err)
	}
	second, err := service.Tasks.StartOperation(ctx, tasks.StartOperationCommand{
		OperationID: "write-2", ProjectID: project.ID,
		RunID:           ensureTestRun(t, ctx, authorityStore, project.ID, now),
		Kind:            model.OperationWriteChapter,
		Input:           json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`),
		CreatorProfiles: []resources.CreatorProfileRef{{ID: "user-1", Scope: "global"}},
		ApprovalPolicy:  model.ApprovalManual, CreatedAt: now.Add(2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("start second operation: %v", err)
	}
	if second.Snapshot.ConfigDigest == first.Snapshot.ConfigDigest {
		t.Fatal("new profile did not affect the new operation")
	}
	derived, err := service.Projects.DerivedDocuments(ctx, project.ID, project.Revision)
	if err != nil || len(derived) != 1 {
		t.Fatalf("derived context cache = %#v, %v", derived, err)
	}
	storedFirst, err := authorityStore.GetOperation(ctx, first.ID)
	if err != nil {
		t.Fatalf("get first operation: %v", err)
	}
	if storedFirst.Snapshot.ConfigDigest != first.Snapshot.ConfigDigest {
		t.Fatal("later profile change mutated a running operation snapshot")
	}
	promptText, sources, err := service.Prompts.Prompt(ctx, first.Snapshot.ConfigDigest)
	if err != nil {
		t.Fatalf("show prompt: %v", err)
	}
	if promptText == "" || len(sources) == 0 {
		t.Fatalf("prompt text or sources missing: %q %#v", promptText, sources)
	}
}

func TestPackLibraryLifecycle(t *testing.T) {
	ctx, now := t.Context(), testTime()
	app := newTestApp(openTestStore(t))
	catalog := app.Resources
	library, err := catalog.ListPacks(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, preset := range library.Presets {
		refs, err := resources.ParsePackRefs(preset.IDs)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := catalog.PreviewPack(ctx, refs, "", "writer.compose"); err != nil {
			t.Fatalf("%s: %v", preset.Name, err)
		}
	}
	makeBook := func(id string, selection []model.ProjectPackRef) projectdoc.Snapshot {
		t.Helper()
		book, err := app.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
			ProjectID: id, ChangeID: "create-" + id, UserID: "author", CreatedAt: now, Reason: "创建",
			Draft: projectdoc.ProjectDraft{Intent: model.Intent{Premise: "悬疑短剧"}, Packs: selection},
		})
		if err != nil {
			t.Fatal(err)
		}
		return book
	}
	if book := makeBook("empty", []model.ProjectPackRef{}); book.Assets != nil {
		t.Fatalf("unexpected defaults: %+v", book.Assets)
	}
	copyPack, err := catalog.InitPack(ctx, filepath.Join(t.TempDir(), "copy"), "mine", "个人短剧", "official-drama")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.InstallPackDirectory(ctx, copyPack.Root, "copy", "author", "安装", now); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.ReadPack(ctx, resources.PackRef{ID: "mine", Revision: 2}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown revision: %v", err)
	}
	book := makeBook("custom", []model.ProjectPackRef{{ID: "mine"}, {ID: "official-mystery"}})
	if book.Revision != 1 || book.Assets == nil || len(book.Assets.Packs) != 2 || book.Assets.Packs[0].ID != "mine" {
		t.Fatalf("initial binding: %+v", book.Assets)
	}
	if err := catalog.UninstallPack(ctx, "mine", "author", now); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.ReadPack(ctx, resources.PackRef{ID: "mine"}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("still installed: %v", err)
	}
	if _, err := catalog.ReadPack(ctx, book.Assets.Packs[0]); err != nil {
		t.Fatal(err)
	}
	if err := catalog.PurgePack(ctx, "mine"); !errors.Is(err, model.ErrStateConflict) {
		t.Fatalf("lost history: %v", err)
	}
}

// 新书默认启用官方包（D65）：写手提示词带写作标准，不带其他 Worker 的 Slot 文本。
func TestNewBookCompilesOfficialPackIntoWorkerPrompt(t *testing.T) {
	ctx := context.Background()
	authorityStore := openTestStore(t)
	service := newTestApp(authorityStore)
	now := testTime()
	project, err := service.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-1", ChangeID: "create-book-1", UserID: "user-1",
		Reason: "创建作品", Draft: testProjectDraft(), CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	operation, err := service.Tasks.StartOperation(ctx, tasks.StartOperationCommand{
		OperationID: "write-1", ProjectID: project.ID,
		RunID:          ensureTestRun(t, ctx, authorityStore, project.ID, now),
		Kind:           model.OperationWriteChapter,
		Input:          json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`),
		ApprovalPolicy: model.ApprovalManual, CreatedAt: now.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("start operation: %v", err)
	}
	text, sources, err := service.Prompts.Prompt(ctx, operation.Snapshot.ConfigDigest)
	if err != nil {
		t.Fatalf("show prompt: %v", err)
	}
	if !strings.Contains(text, "前情不复述") || strings.Contains(text, "审阅要回答的是") {
		t.Fatalf("writer prompt does not carry exactly the writer slots:\n%s", text)
	}
	if !slices.ContainsFunc(sources, func(source prompt.Source) bool {
		return source.Layer == "pack_defaults" && source.ID == "official@15"
	}) {
		t.Fatalf("sources = %#v", sources)
	}
}

func TestLockedAIProposalRequiresServiceApproval(t *testing.T) {
	ctx := context.Background()
	authorityStore := openTestStore(t)
	service := newTestApp(authorityStore)
	now := testTime()
	if _, err := service.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-1", ChangeID: "create-book-1", UserID: "user-1",
		Reason: "创建作品", Draft: testProjectDraft(), CreatedAt: now,
	}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	fact, err := json.Marshal(model.CanonFact{
		ID: "hero-bottom-line", Kind: model.CanonWorldRule, SubjectID: "hero", Predicate: "rule.bottom_line",
		PreviousValue: json.RawMessage(`"绝不滥杀"`), Value: json.RawMessage(`"绝不滥杀"`),
	})
	if err != nil {
		t.Fatalf("encode fact: %v", err)
	}
	proposal, err := service.changes.Prepare(ctx, model.Proposal{
		ID: "change-bottom-line", Target: model.AuthorityTarget{Kind: model.AuthorityProject, ID: "book-1"},
		BaseRevision: 1, Author: model.Author{Kind: model.AuthorAI, ID: "writer.compose"},
		Reason: "剧情需要改变底线", Patches: []model.Patch{{
			Document:  model.DocumentRef{Kind: model.DocumentCanon, ID: "hero-bottom-line"},
			Operation: model.PatchPut, Content: fact,
		}}, ApprovalState: model.ApprovalPending, CreatedAt: now.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("prepare proposal: %v", err)
	}
	if proposal.ApprovalState != model.ApprovalPending {
		t.Fatalf("proposal state = %s", proposal.ApprovalState)
	}
	committed, err := service.Decisions.Approve(ctx, proposal.ID, "user-1", now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("approve proposal: %v", err)
	}
	if committed.NewRevision != 2 {
		t.Fatalf("revision = %d, want 2", committed.NewRevision)
	}
}

func TestPackDirectoryUpdateOnlyAffectsNewOperations(t *testing.T) {
	ctx := context.Background()
	authorityStore := openTestStore(t)
	service := newTestApp(authorityStore)
	now := testTime()
	if _, err := service.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-1", ChangeID: "create-book-1", UserID: "user-1",
		Reason: "创建作品", Draft: testProjectDraft(), CreatedAt: now,
	}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	packDir := filepath.Join(t.TempDir(), "my-pack")
	if err := os.MkdirAll(filepath.Join(packDir, "prompts"), 0o755); err != nil {
		t.Fatalf("create pack directory: %v", err)
	}
	manifest := `{
		// 用户直接编辑这个目录
		"id":"my-style","version":"1","name":"我的文风",
		"prompts":{"writer.chapter_draft":"prompts/chapter.md"},
	}`
	if err := os.WriteFile(filepath.Join(packDir, "pack.jsonc"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	promptPath := filepath.Join(packDir, "prompts", "chapter.md")
	if err := os.WriteFile(promptPath, []byte("多用短句"), 0o644); err != nil {
		t.Fatalf("write prompt: %v", err)
	}
	// 槽位写错的包不会装配进任何任务：安装时明确失败（S6），不留一个看似装上却不生效的包。
	if err := os.WriteFile(filepath.Join(packDir, "pack.jsonc"), []byte(`{"id":"my-style","version":"1","name":"我的文风","prompts":{"writer.chapter_drafts":"prompts/chapter.md"}}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if _, err := service.Resources.InstallPackDirectory(ctx, packDir, "pack-typo", "user-1", "安装我的文风", now.Add(time.Minute)); !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), `"writer.chapter_drafts"`) {
		t.Fatalf("install with a mistyped slot: %v", err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "pack.jsonc"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	installed, err := service.Resources.InstallPackDirectory(ctx, packDir, "pack-v1", "user-1", "安装我的文风", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("install pack: %v", err)
	}
	first, err := service.Tasks.StartOperation(ctx, tasks.StartOperationCommand{
		OperationID: "write-with-pack-v1", ProjectID: "book-1",
		RunID: ensureTestRun(t, ctx, authorityStore, "book-1", now),
		Kind:  model.OperationWriteChapter,
		Input: json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`), Packs: []resources.PackRef{{ID: installed.Manifest.ID}},
		ApprovalPolicy: model.ApprovalManual, CreatedAt: now.Add(2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("start first operation: %v", err)
	}
	firstPrompt, _, err := service.Prompts.Prompt(ctx, first.Snapshot.ConfigDigest)
	if err != nil || !strings.Contains(firstPrompt, "多用短句") {
		t.Fatalf("first prompt = %q, %v", firstPrompt, err)
	}

	if err := os.WriteFile(promptPath, []byte("多用留白和潜台词"), 0o644); err != nil {
		t.Fatalf("update prompt: %v", err)
	}
	installed, err = service.Resources.InstallPackDirectory(ctx, packDir, "pack-v2", "user-1", "更新我的文风", now.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("update pack: %v", err)
	}
	if installed.Revision != 2 {
		t.Fatalf("pack revision = %d, want 2", installed.Revision)
	}
	stillFrozen, _, err := service.Prompts.Prompt(ctx, first.Snapshot.ConfigDigest)
	if err != nil || !strings.Contains(stillFrozen, "多用短句") || strings.Contains(stillFrozen, "潜台词") {
		t.Fatalf("old operation prompt changed: %q, %v", stillFrozen, err)
	}
	second, err := service.Tasks.StartOperation(ctx, tasks.StartOperationCommand{
		OperationID: "write-with-pack-v2", ProjectID: "book-1",
		RunID: ensureTestRun(t, ctx, authorityStore, "book-1", now),
		Kind:  model.OperationWriteChapter,
		Input: json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`), Packs: []resources.PackRef{{ID: installed.Manifest.ID}},
		ApprovalPolicy: model.ApprovalManual, CreatedAt: now.Add(4 * time.Minute),
	})
	if err != nil {
		t.Fatalf("start second operation: %v", err)
	}
	secondPrompt, _, err := service.Prompts.Prompt(ctx, second.Snapshot.ConfigDigest)
	if err != nil || !strings.Contains(secondPrompt, "多用留白和潜台词") {
		t.Fatalf("second prompt = %q, %v", secondPrompt, err)
	}
}

func TestProjectAssetsAndOverlayAutoAssembleIntoOperations(t *testing.T) {
	// D31 + §7.1：给这本书固定一套 Pack/Profile 与书级规则后，Operation 不再
	// 按命令传参，自动装配已启用资产；固定版本不随资产升级漂移，直到用户重新启用。
	ctx := context.Background()
	authorityStore := openTestStore(t)
	service := newTestApp(authorityStore)
	now := testTime()
	if _, err := service.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-assets", ChangeID: "create-book-assets", UserID: "user-1",
		Reason: "创建作品", Draft: testProjectDraft(), CreatedAt: now,
	}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	packDir := filepath.Join(t.TempDir(), "my-pack")
	if err := os.MkdirAll(filepath.Join(packDir, "prompts"), 0o755); err != nil {
		t.Fatalf("create pack directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "pack.jsonc"), []byte(`{
		"id":"my-style","version":"1","name":"我的文风",
		"prompts":{"writer.chapter_draft":"prompts/chapter.md","chief.converse":"prompts/chief.md"},
	}`), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "prompts", "chief.md"), []byte("优先核对人物动机"), 0o644); err != nil {
		t.Fatal(err)
	}
	promptPath := filepath.Join(packDir, "prompts", "chapter.md")
	if err := os.WriteFile(promptPath, []byte("多用短句"), 0o644); err != nil {
		t.Fatalf("write prompt: %v", err)
	}
	if _, err := service.Resources.InstallPackDirectory(ctx, packDir, "pack-v1", "user-1", "安装我的文风", now.Add(time.Minute)); err != nil {
		t.Fatalf("install pack: %v", err)
	}
	if _, err := service.Resources.SaveCreatorProfile(ctx, "profile-assets", "user-1", "保存全局偏好", model.CreatorProfile{
		ID: "user-1", Scope: "global", ExplicitRules: []string{"用动作与潜台词表达情绪"},
	}, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("save creator profile: %v", err)
	}
	if _, err := service.Resources.SetProjectOverlay(ctx, resources.SetProjectOverlayCommand{
		ProjectID: "book-assets", ChangeID: "overlay-1", UserID: "user-1",
		Rules: []string{"本书禁止旁白抒情"}, Reason: "确立书级规则", CreatedAt: now.Add(3 * time.Minute),
	}); err != nil {
		t.Fatalf("set project overlay: %v", err)
	}
	if _, err := service.Resources.SetProjectAssets(ctx, resources.SetProjectAssetsCommand{
		ProjectID: "book-assets", ChangeID: "assets-1", UserID: "user-1",
		Packs:           []resources.PackRef{{ID: "my-style"}},
		CreatorProfiles: []resources.CreatorProfileRef{{ID: "user-1", Scope: "global"}},
		Reason:          "固定本书资产", CreatedAt: now.Add(4 * time.Minute),
	}); err != nil {
		t.Fatalf("set project assets: %v", err)
	}

	operation, err := service.Tasks.StartOperation(ctx, tasks.StartOperationCommand{
		OperationID: "write-auto-assemble", ProjectID: "book-assets",
		RunID:          ensureTestRun(t, ctx, authorityStore, "book-assets", now),
		Kind:           model.OperationWriteChapter,
		Input:          json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`),
		ApprovalPolicy: model.ApprovalManual, CreatedAt: now.Add(5 * time.Minute),
	})
	if err != nil {
		t.Fatalf("start operation without asset params: %v", err)
	}
	text, _, err := service.Prompts.Prompt(ctx, operation.Snapshot.ConfigDigest)
	if err != nil {
		t.Fatalf("read compiled prompt: %v", err)
	}
	for _, want := range []string{"多用短句", "用动作与潜台词表达情绪", "本书禁止旁白抒情"} {
		if !strings.Contains(text, want) {
			t.Fatalf("auto-assembled prompt missing %q: %q", want, text)
		}
	}

	// 资产升级不影响已固定的引用：新 Operation 仍用启用时确认的版本（D31）。
	if err := os.WriteFile(promptPath, []byte("多用留白和潜台词"), 0o644); err != nil {
		t.Fatalf("update prompt: %v", err)
	}
	if _, err := service.Resources.InstallPackDirectory(ctx, packDir, "pack-v2", "user-1", "升级文风", now.Add(6*time.Minute)); err != nil {
		t.Fatalf("upgrade pack: %v", err)
	}
	pinned, err := service.Tasks.StartOperation(ctx, tasks.StartOperationCommand{
		OperationID: "write-after-upgrade", ProjectID: "book-assets",
		RunID:          ensureTestRun(t, ctx, authorityStore, "book-assets", now),
		Kind:           model.OperationWriteChapter,
		Input:          json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`),
		ApprovalPolicy: model.ApprovalManual, CreatedAt: now.Add(7 * time.Minute),
	})
	if err != nil {
		t.Fatalf("start pinned operation: %v", err)
	}
	pinnedPrompt, _, err := service.Prompts.Prompt(ctx, pinned.Snapshot.ConfigDigest)
	if err != nil || !strings.Contains(pinnedPrompt, "多用短句") || strings.Contains(pinnedPrompt, "潜台词表达情绪的新版") {
		t.Fatalf("pinned prompt drifted: %q, %v", pinnedPrompt, err)
	}
	cleared, err := service.Resources.SetProjectAssets(ctx, resources.SetProjectAssetsCommand{
		ProjectID: "book-assets", ChangeID: "clear-packs", UserID: "user-1", KeepCreatorProfiles: true,
		Reason: "只清空创作包", CreatedAt: now.Add(8 * time.Minute),
	})
	if err != nil || len(cleared.Assets.Packs) != 0 || len(cleared.Assets.CreatorProfiles) != 1 || cleared.Assets.CreatorProfiles[0].Revision != 1 {
		t.Fatalf("clear packs did not preserve profile: %+v %v", cleared, err)
	}
	if strings.Contains(pinnedPrompt, "多用留白和潜台词") {
		t.Fatalf("pinned pack reference floated to the upgraded version: %q", pinnedPrompt)
	}
	// 切包后仍能按正文版本分析旧稿，主编与写手的槽位不能串用。
	before, err := service.Prompts.CompileChiefAdvice(ctx, "book-assets", operation.Snapshot.BaseRevision)
	if err != nil || len(before.Tools) != 0 || !strings.Contains(before.System, "优先核对人物动机") ||
		!strings.Contains(before.System, "用动作与潜台词表达情绪") || strings.Contains(before.System, "多用短句") {
		t.Fatalf("旧稿主编规则不符: %+v %v", before, err)
	}
	after, err := service.Prompts.CompileChiefAdvice(ctx, "book-assets", cleared.Revision)
	if err != nil || after.Digest == before.Digest || strings.Contains(after.System, "优先核对人物动机") ||
		!strings.Contains(after.System, "用动作与潜台词表达情绪") {
		t.Fatalf("移除 Pack 后应只保留用户偏好: %+v %v", after, err)
	}
}

func TestConfirmedPreferenceCarriesToAnotherBook(t *testing.T) {
	ctx := context.Background()
	authorityStore := openTestStore(t)
	service := newTestApp(authorityStore)
	now := testTime()
	for i, projectID := range []string{"book-1", "book-2"} {
		if _, err := service.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
			ProjectID: projectID, ChangeID: "create-" + projectID, UserID: "user-1",
			Reason: "创建作品", Draft: testProjectDraft(), CreatedAt: now.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("create %s: %v", projectID, err)
		}
	}
	profile := model.CreatorProfile{
		ID: "user-1", Scope: "global",
		PreferenceCandidates: []model.PreferenceCandidate{{
			ID: "prefer-restraint", Summary: "偏好克制表达", Evidence: []string{"用户删掉了直白解释"},
			ProposedRules:   []string{"用动作和潜台词表达情绪，避免直接解释"},
			SourceProjectID: "book-1", SourceRevision: 1,
		}},
	}
	if _, err := service.Resources.SaveCreatorProfile(ctx, "profile-candidate", "user-1", "保存偏好候选", profile, now.Add(time.Minute)); err != nil {
		t.Fatalf("save candidate: %v", err)
	}
	before, err := service.Tasks.StartOperation(ctx, tasks.StartOperationCommand{
		OperationID: "book-2-before-confirm", ProjectID: "book-2",
		RunID:           ensureTestRun(t, ctx, authorityStore, "book-2", now),
		Kind:            model.OperationWriteChapter,
		Input:           json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`),
		CreatorProfiles: []resources.CreatorProfileRef{{ID: "user-1", Scope: "global"}},
		ApprovalPolicy:  model.ApprovalManual, CreatedAt: now.Add(2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("start before confirmation: %v", err)
	}
	beforePrompt, _, err := service.Prompts.Prompt(ctx, before.Snapshot.ConfigDigest)
	if err != nil {
		t.Fatalf("show before prompt: %v", err)
	}
	if strings.Contains(beforePrompt, "用动作和潜台词表达情绪") {
		t.Fatal("unconfirmed candidate affected another book")
	}
	if _, err := service.Resources.ConfirmPreferenceCandidate(
		ctx, "profile-confirm", "user-1", "确认全局偏好",
		"user-1", "global", "prefer-restraint", now.Add(3*time.Minute),
	); err != nil {
		t.Fatalf("confirm preference: %v", err)
	}
	after, err := service.Tasks.StartOperation(ctx, tasks.StartOperationCommand{
		OperationID: "book-2-after-confirm", ProjectID: "book-2",
		RunID:           ensureTestRun(t, ctx, authorityStore, "book-2", now),
		Kind:            model.OperationWriteChapter,
		Input:           json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`),
		CreatorProfiles: []resources.CreatorProfileRef{{ID: "user-1", Scope: "global"}},
		ApprovalPolicy:  model.ApprovalManual, CreatedAt: now.Add(4 * time.Minute),
	})
	if err != nil {
		t.Fatalf("start after confirmation: %v", err)
	}
	afterPrompt, _, err := service.Prompts.Prompt(ctx, after.Snapshot.ConfigDigest)
	if err != nil || !strings.Contains(afterPrompt, "用动作和潜台词表达情绪") {
		t.Fatalf("confirmed preference missing from second book: %q, %v", afterPrompt, err)
	}
}

func TestLearnsPreferenceCandidateFromUserManuscriptEditsBeforeConfirmation(t *testing.T) {
	ctx := context.Background()
	authorityStore := openTestStore(t)
	api := newTestAppWithExecutor(authorityStore, preferenceTestExecutor{})
	now := testTime()
	if _, err := api.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-learning", ChangeID: "create-book-learning", UserID: "user-1",
		Reason: "创建作品", Draft: testProjectDraft(), CreatedAt: now,
	}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	projection, err := api.Projects.ExportProject(ctx, "book-learning", 1)
	if err != nil {
		t.Fatalf("export revision 1: %v", err)
	}
	projection.Manuscript = []model.ManuscriptChapter{{
		ID: "chapter-1", PlanNodeID: "chapter-plan-1", Number: 1, Author: model.AuthorUser,
		Blocks: []model.ManuscriptBlock{{ID: "block-1", Text: "他感到非常悲伤，于是哭了。"}},
	}}
	proposal, err := api.Projects.ImportProject(ctx, "add-manuscript", "user-1", "加入正文", projection, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("import revision 2: %v", err)
	}
	if _, err := api.Decisions.Approve(ctx, proposal.ID, "user-1", now.Add(2*time.Minute)); err != nil {
		t.Fatalf("approve revision 2: %v", err)
	}
	projection, err = api.Projects.ExportProject(ctx, "book-learning", 2)
	if err != nil {
		t.Fatalf("export revision 2: %v", err)
	}
	projection.Manuscript[0].Blocks[0].Text = "他捏皱袖口，半晌没有抬头。"
	proposal, err = api.Projects.ImportProject(ctx, "edit-manuscript", "user-1", "改为克制表达", projection, now.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("import revision 3: %v", err)
	}
	if _, err := api.Decisions.Approve(ctx, proposal.ID, "user-1", now.Add(4*time.Minute)); err != nil {
		t.Fatalf("approve revision 3: %v", err)
	}
	record, err := api.Resources.LearnPreference(ctx, resources.LearnPreferenceCommand{
		CandidateID: "restraint", ProfileID: "user-1", Scope: "global", ProjectID: "book-learning",
		FromRevision: 2, ToRevision: 3, CreatedAt: now.Add(5 * time.Minute),
	})
	if err != nil {
		t.Fatalf("learn preference: %v", err)
	}
	if record.State != "pending" || len(record.Candidate.Evidence) == 0 {
		t.Fatalf("candidate = %#v", record)
	}
	if _, _, err := api.Resources.CreatorProfile(ctx, "user-1", "global", 0); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unconfirmed candidate became active: %v", err)
	}
	if _, err := api.Resources.ConfirmPreferenceCandidate(
		ctx, "confirm-learned", "user-1", "确认克制表达", "user-1", "global", "restraint", now.Add(6*time.Minute),
	); err != nil {
		t.Fatalf("confirm learned preference: %v", err)
	}
	profile, _, err := api.Resources.CreatorProfile(ctx, "user-1", "global", 0)
	if err != nil {
		t.Fatalf("load confirmed profile: %v", err)
	}
	if !slices.Contains(profile.ExplicitRules, "用动作代替直接情绪解释") {
		t.Fatalf("confirmed profile = %#v", profile)
	}
	pending, err := api.Resources.PreferenceCandidates(ctx, "user-1", "global")
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending candidates = %#v, %v", pending, err)
	}
}

type preferenceTestExecutor struct{}

func (preferenceTestExecutor) Identity() string { return prompt.ExecutorIdentity }

func (preferenceTestExecutor) Execute(context.Context, model.Operation) (model.OperationOutcome, error) {
	return model.OperationOutcome{}, errors.New("story execution is not used in preference test")
}

func (preferenceTestExecutor) AnalyzePreference(
	_ context.Context,
	input model.PreferenceLearningInput,
) (model.PreferenceCandidate, error) {
	if len(input.ManuscriptEdits) != 1 || input.ManuscriptEdits[0].Before == input.ManuscriptEdits[0].After {
		return model.PreferenceCandidate{}, errors.New("missing manuscript edit evidence")
	}
	return model.PreferenceCandidate{
		Summary: "偏好克制地表现情绪", Evidence: []string{"将直接情绪解释改成动作细节"},
		ProposedRules: []string{"用动作代替直接情绪解释"},
	}, nil
}

func (preferenceTestExecutor) Analyze(
	_ context.Context,
	_ model.Proposal,
	_ model.StructuralImpact,
) (json.RawMessage, error) {
	return json.Marshal(model.SemanticImpactReport{
		Status: model.SemanticImpactConflict,
		Findings: []model.SemanticImpactFinding{{
			Document:    &model.DocumentRef{Kind: model.DocumentManuscript, ID: "chapter-1"},
			Explanation: "第一章已经用行动落实了旧底线",
		}},
		Options: []model.ResolutionOption{
			{Strategy: model.ResolutionRewriteAffected, ChapterIDs: []string{"chapter-1"}, Explanation: "同步重写第一章"},
			{Strategy: model.ResolutionReinterpretFuture, Explanation: "保留旧章并在后文解释变化"},
			{Strategy: model.ResolutionAbandon, Explanation: "放弃本次事实变更"},
		},
	})
}

// S4 选重写受影响的章：修改生效后那几章记为返工要求，由推导按返工缺口重写（D86）。
func TestSemanticConflictResolutionNotesAffectedChaptersForRework(t *testing.T) {
	ctx := context.Background()
	authorityStore := openTestStore(t)
	api := newTestAppWithExecutor(authorityStore, preferenceTestExecutor{})
	now := testTime()
	if _, err := api.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "semantic-book", ChangeID: "create-semantic-book", UserID: "user-1",
		Reason: "创建作品", Draft: testProjectDraft(), CreatedAt: now,
	}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	projection, err := api.Projects.ExportProject(ctx, "semantic-book", 0)
	if err != nil {
		t.Fatalf("export project: %v", err)
	}
	projection.Manuscript = append(projection.Manuscript, model.ManuscriptChapter{
		ID: "chapter-1", PlanNodeID: "chapter-plan-1", Number: 1, Author: model.AuthorUser,
		Blocks: []model.ManuscriptBlock{{ID: "block-1", Text: "他在山门前放下了刀。"}},
	})
	manuscriptProposal, err := api.Projects.ImportProject(
		ctx, "add-semantic-manuscript", "user-1", "写入既有第一章", projection, now.Add(time.Minute),
	)
	if err != nil {
		t.Fatalf("prepare manuscript: %v", err)
	}
	if _, err := api.Decisions.Approve(ctx, manuscriptProposal.ID, "user-1", now.Add(2*time.Minute)); err != nil {
		t.Fatalf("approve manuscript: %v", err)
	}

	projection, err = api.Projects.ExportProject(ctx, "semantic-book", 0)
	if err != nil {
		t.Fatalf("export changed project: %v", err)
	}
	projection.Canon[0].Value = json.RawMessage(`"可以为目的伤害无辜"`)
	proposal, err := api.Projects.ImportProjectWithSemantic(
		ctx, "change-bottom-line", "user-1", "改变角色底线", projection, now.Add(3*time.Minute),
	)
	if err != nil {
		t.Fatalf("prepare semantic change: %v", err)
	}
	if report := proposal.Impact.Semantic; report == nil || report.Status != model.SemanticImpactConflict {
		t.Fatalf("semantic impact = %#v", report)
	}
	resolved, err := api.Decisions.ResolveProposal(ctx, decisions.ResolveProposalCommand{
		ProposalID: proposal.ID, UserID: "user-1", Strategy: string(model.ResolutionRewriteAffected),
		CreatedAt: now.Add(4 * time.Minute),
	})
	if err != nil {
		t.Fatalf("resolve semantic conflict: %v", err)
	}
	if resolved.ChangeSet == nil || resolved.ChangeSet.NewRevision != 3 || len(resolved.Reworks) != 1 {
		t.Fatalf("resolution = %#v", resolved)
	}
	snapshot, err := api.Projects.Project(ctx, "semantic-book", 0)
	if err != nil {
		t.Fatal(err)
	}
	due := novel.ReworksDue(snapshot)
	if rework, ok := due["chapter-1"]; len(due) != 1 || !ok || rework.Directives[0].Text != "同步重写第一章" {
		t.Fatalf("reworks due = %#v", due)
	}
}

func TestEditableProjectProjectionProducesVersionedProposal(t *testing.T) {
	ctx := context.Background()
	authorityStore := openTestStore(t)
	service := newTestApp(authorityStore)
	now := testTime()
	if _, err := service.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-1", ChangeID: "create-book-1", UserID: "user-1",
		Reason: "创建作品", Draft: testProjectDraft(), CreatedAt: now,
	}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	projection, err := service.Projects.ExportProject(ctx, "book-1", 0)
	if err != nil {
		t.Fatalf("export project: %v", err)
	}
	for i := range projection.Plan {
		if projection.Plan[i].ID == "chapter-plan-1" {
			projection.Plan[i].Summary = "主角在暴雨中抵达山门"
		}
	}
	projection.Canon[0].Value = json.RawMessage(`"绝不主动伤害无辜"`)
	proposal, err := service.Projects.ImportProject(
		ctx, "projection-edit", "user-1", "调整第一章大纲和角色底线", projection, now.Add(time.Minute),
	)
	if err != nil {
		t.Fatalf("import project: %v", err)
	}
	if len(proposal.Patches) != 2 || proposal.Impact.Structural == nil {
		t.Fatalf("proposal = %#v", proposal)
	}
	if _, err := service.Decisions.Approve(ctx, proposal.ID, "user-1", now.Add(2*time.Minute)); err != nil {
		t.Fatalf("approve imported projection: %v", err)
	}
	updated, err := service.Projects.Project(ctx, "book-1", 0)
	if err != nil {
		t.Fatalf("read updated project: %v", err)
	}
	var chapterSummary string
	for _, node := range updated.Plan {
		if node.ID == "chapter-plan-1" {
			chapterSummary = node.Summary
		}
	}
	if updated.Revision != 2 || chapterSummary != "主角在暴雨中抵达山门" {
		t.Fatalf("updated project = %#v", updated)
	}
	if _, err := service.Projects.ImportProject(
		ctx, "stale-projection", "user-1", "重复导入旧基线", projection, now.Add(3*time.Minute),
	); !errors.Is(err, model.ErrRevisionConflict) {
		t.Fatalf("stale import error = %v, want ErrRevisionConflict", err)
	}
}

func TestOperationLifecycleKeepsExplicitState(t *testing.T) {
	ctx := context.Background()
	authorityStore := openTestStore(t)
	api := newTestApp(authorityStore)
	now := testTime()
	if _, err := api.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-lifecycle", ChangeID: "create-book-lifecycle", UserID: "user-1",
		Reason: "创建作品", Draft: testProjectDraft(), CreatedAt: now,
	}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	started, err := api.Tasks.StartOperation(ctx, tasks.StartOperationCommand{
		OperationID: "write-lifecycle", ProjectID: "book-lifecycle",
		RunID:          ensureTestRun(t, ctx, authorityStore, "book-lifecycle", now),
		Kind:           model.OperationWriteChapter,
		Input:          json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`),
		ApprovalPolicy: model.ApprovalManual, CreatedAt: now.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("start operation: %v", err)
	}
	paused, err := api.Tasks.PauseOperation(ctx, started.ID, now.Add(2*time.Minute))
	if err != nil || paused.State != model.OperationPaused {
		t.Fatalf("pause = %s, %v", paused.State, err)
	}
	reprioritized, err := api.Tasks.ReprioritizeOperation(ctx, started.ID, 42, now.Add(3*time.Minute))
	if err != nil || reprioritized.Priority != 42 {
		t.Fatalf("reprioritize = %d, %v", reprioritized.Priority, err)
	}
	resumed, err := api.Tasks.ResumeOperation(ctx, started.ID, now.Add(4*time.Minute))
	if err != nil || resumed.State != model.OperationQueued {
		t.Fatalf("resume = %s, %v", resumed.State, err)
	}
	cancelled, err := api.Tasks.CancelOperation(ctx, started.ID, now.Add(5*time.Minute))
	if err != nil || cancelled.State != model.OperationCancelled || !strings.Contains(cancelled.Error, "workspace retained") {
		t.Fatalf("cancel = %#v, %v", cancelled, err)
	}
}

func TestRestartOperationFreezesNewSnapshotAndSeedsWorkspace(t *testing.T) {
	ctx := context.Background()
	authorityStore := openTestStore(t)
	api := newTestApp(authorityStore)
	now := testTime()
	if _, err := api.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-restart", ChangeID: "create-book-restart", UserID: "user-1",
		Reason: "创建作品", Draft: testProjectDraft(), CreatedAt: now,
	}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	started, err := api.Tasks.StartOperation(ctx, tasks.StartOperationCommand{
		OperationID: "write-before-restart", ProjectID: "book-restart",
		RunID:          ensureTestRun(t, ctx, authorityStore, "book-restart", now),
		Kind:           model.OperationWriteChapter,
		Input:          json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`),
		ApprovalPolicy: model.ApprovalManual, CreatedAt: now.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("start operation: %v", err)
	}
	running, err := authorityStore.ClaimOperationForExecutor(
		ctx, started.ID, "worker-1", prompt.ExecutorIdentity, time.Minute, now.Add(2*time.Minute),
	)
	if err != nil {
		t.Fatalf("claim operation: %v", err)
	}
	if _, err := authorityStore.PutWorkspaceArtifact(ctx, model.WorkspaceArtifact{
		OperationID: running.ID, Key: "chapter/chapter-1", MediaType: "text/plain",
		Content: []byte("保留的工作稿"), UpdatedAt: now.Add(3 * time.Minute),
	}, nil, running.Attempt); err != nil {
		t.Fatalf("write workspace: %v", err)
	}
	if _, err := authorityStore.TransitionOperation(
		ctx, running.ID, model.OperationRunning, model.OperationFailed, "provider failed", now.Add(4*time.Minute),
	); err != nil {
		t.Fatalf("fail operation: %v", err)
	}
	restarted, err := api.Tasks.RestartOperation(ctx, tasks.RestartOperationCommand{
		FromOperationID: running.ID, OperationID: "write-after-restart", CreatedAt: now.Add(5 * time.Minute),
	})
	if err != nil {
		t.Fatalf("restart operation: %v", err)
	}
	if restarted.State != model.OperationQueued || restarted.Snapshot != started.Snapshot {
		t.Fatalf("restarted = %#v", restarted)
	}
	artifacts, err := authorityStore.ListWorkspaceArtifacts(ctx, restarted.ID)
	if err != nil {
		t.Fatalf("list seeded workspace: %v", err)
	}
	if len(artifacts) != 1 || string(artifacts[0].Content) != "保留的工作稿" {
		t.Fatalf("seeded artifacts = %#v", artifacts)
	}
	if _, err := api.Tasks.RestartOperation(ctx, tasks.RestartOperationCommand{
		FromOperationID: running.ID, OperationID: restarted.ID, CreatedAt: now.Add(6 * time.Minute),
	}); err != nil {
		t.Fatalf("idempotent restart: %v", err)
	}
	fresh := json.RawMessage(`{"chapter_plan_id":"chapter-plan-1","directives":[{"id":"d-1","scope":"project","text":"多写雨","status":"active"}]}`)
	if _, err := api.Tasks.RestartOperation(ctx, tasks.RestartOperationCommand{
		FromOperationID: running.ID, OperationID: restarted.ID, Input: fresh, CreatedAt: now.Add(6 * time.Minute),
	}); !errors.Is(err, model.ErrIdempotencyConflict) {
		t.Fatalf("restart with different input must conflict, got %v", err)
	}
	overridden, err := api.Tasks.RestartOperation(ctx, tasks.RestartOperationCommand{
		FromOperationID: running.ID, OperationID: "write-after-restart-2", Input: fresh, CreatedAt: now.Add(7 * time.Minute),
	})
	if err != nil {
		t.Fatalf("restart with fresh input: %v", err)
	}
	if string(overridden.Input) != string(fresh) {
		t.Fatalf("successor input = %s, want %s", overridden.Input, fresh)
	}
}

func TestReloadPromptAppliesCreatorProfileWithoutCreatingOperation(t *testing.T) {
	ctx := context.Background()
	authorityStore := openTestStore(t)
	api := newTestApp(authorityStore)
	now := testTime()
	if _, err := api.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-prompt", ChangeID: "create-book-prompt", UserID: "user-1",
		Reason: "创建作品", Draft: testProjectDraft(), CreatedAt: now,
	}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	if _, err := api.Resources.SaveCreatorProfile(ctx, "profile-prompt", "user-1", "保存文风", model.CreatorProfile{
		ID: "user-1", Scope: "global", ExplicitRules: []string{"对白避免解释已知信息"},
	}, now.Add(time.Minute)); err != nil {
		t.Fatalf("save profile: %v", err)
	}
	result, err := api.Prompts.ReloadPrompt(ctx, profiles.ReloadPromptCommand{
		ProjectID: "book-prompt", Kind: model.OperationWriteChapter,
		Input:           json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`),
		CreatorProfiles: []resources.CreatorProfileRef{{ID: "user-1", Scope: "global"}},
		CreatedAt:       now.Add(2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("reload prompt: %v", err)
	}
	text, _, err := api.Prompts.Prompt(ctx, result.ExecutionProfileDigest)
	if err != nil || !strings.Contains(text, "对白避免解释已知信息") {
		t.Fatalf("reloaded prompt = %q, %v", text, err)
	}
	if _, err := api.Tasks.Operation(ctx, "book-prompt"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("prompt reload created an operation: %v", err)
	}
}

func testProjectDraft() projectdoc.ProjectDraft {
	bottomLine := model.DocumentRef{Kind: model.DocumentCanon, ID: "hero-bottom-line"}
	ending := model.DocumentRef{Kind: model.DocumentPlan, ID: "ending-beat"}
	return projectdoc.ProjectDraft{
		Intent: model.Intent{Premise: "一个凡人进入修仙宗门", EndingDirection: "守住本心后归乡"},
		Plan: []model.PlanNode{
			{ID: "volume-1", Kind: model.PlanVolume, Title: "入道", Summary: "进入修行世界"},
			{ID: "arc-1", Kind: model.PlanArc, ParentID: "volume-1", Title: "山门", Summary: "通过山门考验"},
			{ID: "chapter-plan-1", Kind: model.PlanChapter, Turn: "转折", ParentID: "arc-1", Title: "第一章", Summary: "抵达山门"},
			{ID: "ending-beat", Kind: model.PlanBeat, ParentID: "chapter-plan-1", Title: "结局锚点", Summary: "守住本心"},
		},
		Entities: []model.Entity{{ID: "hero", Kind: model.EntityCharacter, Name: "主角"}},
		Canon: []model.CanonFact{{
			ID: bottomLine.ID, Kind: model.CanonWorldRule, SubjectID: "hero", Predicate: "rule.bottom_line", Value: json.RawMessage(`"绝不滥杀"`),
		}},
		Ownership: []model.OwnershipRule{
			{Target: bottomLine, Control: model.ControlLocked},
			{Target: ending, Control: model.ControlLocked},
		},
	}
}

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	authorityStore, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "ainovel.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if err := authorityStore.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	return authorityStore
}

func ensureTestRun(
	t *testing.T,
	ctx context.Context,
	authorityStore *store.Store,
	projectID string,
	now time.Time,
) string {
	t.Helper()
	if active, err := authorityStore.ActiveCreationRun(ctx, projectID); err == nil {
		return active.ID
	} else if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("read service test run: %v", err)
	}
	run := model.CreationRun{
		ID: "run:" + projectID, ProjectID: projectID,
		Goal: model.NovelGoal{TargetChapters: 3}.Goal(),
		Strategy: model.CreationRunStrategy{
			AutoRepairBudget: 3,
		},
		Preset: model.CreationRunPreset{
			Source: "test", Digest: "test-preset", Approval: model.ApprovalAuto,
		},
		State: model.RunRunning, CreatedAt: now, UpdatedAt: now,
	}
	if _, err := authorityStore.CreateCreationRun(ctx, run); err != nil {
		t.Fatalf("create service test run: %v", err)
	}
	return run.ID
}

func testTime() time.Time {
	return time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC)
}

func TestPackStackPreviewAndBoundOperation(t *testing.T) {
	ctx, now := t.Context(), testTime()
	db := openTestStore(t)
	app := newTestApp(db)
	if _, err := app.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "show", ChangeID: "new-show", UserID: "author", Draft: testProjectDraft(), Reason: "新剧", CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	refs := []resources.PackRef{{ID: "official"}}
	for _, id := range []string{"short-drama", "clue-craft"} {
		dir := filepath.Join("..", "..", "examples", "packs", id)
		if _, err := app.Resources.InstallPackDirectory(ctx, dir, id, "author", "安装", now); err != nil {
			t.Fatal(err)
		}
		refs = append(refs, resources.PackRef{ID: id})
	}
	preview := func(worker string) string {
		p, err := app.Resources.PreviewPack(ctx, refs, "", worker)
		if err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(p.Blocks)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	writer, editor, chief := preview("writer.compose"), preview("editor.review"), preview("chief")
	if strings.Contains(writer, "official@") || !strings.Contains(writer, "scene.md") || strings.Contains(writer, "notes.md") || strings.Contains(writer, "review_focus") ||
		!strings.Contains(editor, "notes.md") || !strings.Contains(editor, "review_focus") || strings.Contains(chief, "scene.md") || strings.Contains(chief, "notes.md") {
		t.Fatal("pack slot replacement, data scope or review focus mismatch")
	}
	if _, err := app.Resources.SetProjectAssets(ctx, resources.SetProjectAssetsCommand{
		ProjectID: "show", ChangeID: "bind", UserID: "author", Packs: refs, Reason: "试写", CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	op, err := app.Tasks.StartOperation(ctx, tasks.StartOperationCommand{
		OperationID: "episode-1", ProjectID: "show", RunID: ensureTestRun(t, ctx, db, "show", now), Kind: model.OperationWriteChapter,
		Input: json.RawMessage(`{"chapter_plan_id":"chapter-plan-1"}`), ApprovalPolicy: model.ApprovalManual, CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	text, _, err := app.Prompts.Prompt(ctx, op.Snapshot.ConfigDigest)
	if err != nil || !strings.Contains(text, "short-drama@1") || !strings.Contains(text, "单集剧本") || strings.Contains(text, "notes.md") || !strings.Contains(text, "scene.md") ||
		strings.Index(text, "short-drama@1") >= strings.Index(text, "clue-craft@1") {
		t.Fatalf("bound prompt did not preserve pack order and scope: %v", err)
	}
	slices.Reverse(refs)
	if !strings.Contains(preview("writer.compose"), "official@") {
		t.Fatal("replace must only affect preceding packs")
	}
}
