package headless

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/voocel/ainovel-cli/internal/app/binding"
	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/app/task"
	"github.com/voocel/ainovel-cli/internal/bootstrap"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	appconfig "github.com/voocel/ainovel-cli/internal/infra/config"
	"github.com/voocel/ainovel-cli/internal/infra/llm/models"
	"github.com/voocel/ainovel-cli/internal/infra/store"
)

func TestProjectCreateAndShowCommands(t *testing.T) {
	ctx := context.Background()
	authorityStore, err := store.Open(ctx, filepath.Join(t.TempDir(), "ainovel.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer authorityStore.Close()
	api := bootstrap.New(authorityStore, bootstrap.Options{})
	draftPath := filepath.Join(t.TempDir(), "draft.json")
	draft, _ := json.Marshal(projectdoc.ProjectDraft{
		Intent: model.Intent{Premise: "凡人修仙"},
		Plan: []model.PlanNode{
			{ID: "volume-1", Kind: model.PlanVolume, Title: "第一卷", Summary: "入道"},
			{ID: "arc-1", Kind: model.PlanArc, ParentID: "volume-1", Title: "山门", Summary: "入门"},
			{ID: "chapter-plan-1", Kind: model.PlanChapter, Turn: "转折", ParentID: "arc-1", Title: "第一章", Summary: "抵达"},
		},
	})
	if err := os.WriteFile(draftPath, draft, 0o644); err != nil {
		t.Fatalf("write draft: %v", err)
	}
	var output bytes.Buffer
	var errorsOutput bytes.Buffer
	if err := Run(ctx, api, []string{
		"project", "create", "--project", "book-1", "--change", "create-book-1",
		"--user", "user-1", "--reason", "创建作品", "--draft", draftPath,
	}, &output, &errorsOutput); err != nil {
		t.Fatalf("project create: %v; stderr=%s", err, errorsOutput.String())
	}
	var created projectdoc.Snapshot
	if err := json.Unmarshal(output.Bytes(), &created); err != nil {
		t.Fatalf("decode create output: %v", err)
	}
	if created.ID != "book-1" || created.Revision != 1 {
		t.Fatalf("created project = %#v", created)
	}

	output.Reset()
	if err := Run(ctx, api, []string{"project", "show", "--project", "book-1"}, &output, &errorsOutput); err != nil {
		t.Fatalf("project show: %v", err)
	}
	var shown projectdoc.Snapshot
	if err := json.Unmarshal(output.Bytes(), &shown); err != nil {
		t.Fatalf("decode show output: %v", err)
	}
	if shown.Revision != created.Revision || shown.Intent.Premise != "凡人修仙" {
		t.Fatalf("shown project = %#v", shown)
	}
}

func TestProjectDirectiveCommands(t *testing.T) {
	ctx := context.Background()
	authorityStore, err := store.Open(ctx, filepath.Join(t.TempDir(), "ainovel.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer authorityStore.Close()
	api := bootstrap.New(authorityStore, bootstrap.Options{})
	if _, err := api.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-1", ChangeID: "create-book-1", UserID: "user-1", Reason: "创建作品",
		Draft: projectdoc.ProjectDraft{Intent: model.Intent{Premise: "凡人修仙"}}, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	var output, errorsOutput bytes.Buffer
	if err := Run(ctx, api, []string{
		"project", "directive", "add", "--project", "book-1", "--reason", "提要求",
		"--scope", "from_chapter:1", "--text", "每章结尾留钩子",
	}, &output, &errorsOutput); err == nil {
		t.Fatal("directive add without --user must fail")
	}
	output.Reset()
	if err := Run(ctx, api, []string{
		"project", "directive", "add", "--project", "book-1", "--user", "user-1", "--reason", "提要求",
		"--scope", "from_chapter:1", "--text", "每章结尾留钩子", "--target-words", "3000",
	}, &output, &errorsOutput); err != nil {
		t.Fatalf("directive add: %v; stderr=%s", err, errorsOutput.String())
	}
	var added projectdoc.DirectiveResult
	if err := json.Unmarshal(output.Bytes(), &added); err != nil {
		t.Fatalf("decode add output: %v", err)
	}
	if added.Revision != 2 || added.Directive.Scope != "from_chapter:1" ||
		added.Directive.Constraints == nil || added.Directive.Constraints.TargetWords != 3000 {
		t.Fatalf("added = %#v", added)
	}
	output.Reset()
	if err := Run(ctx, api, []string{"project", "show", "--project", "book-1"}, &output, &errorsOutput); err != nil {
		t.Fatalf("project show: %v", err)
	}
	var shown projectdoc.Snapshot
	if err := json.Unmarshal(output.Bytes(), &shown); err != nil {
		t.Fatalf("decode show output: %v", err)
	}
	if len(shown.Directives) != 1 || shown.Directives[0].Text != "每章结尾留钩子" {
		t.Fatalf("shown directives = %#v", shown.Directives)
	}
	output.Reset()
	if err := Run(ctx, api, []string{
		"project", "directive", "retire", "--project", "book-1", "--user", "user-1",
		"--reason", "不再需要", "--id", added.Directive.ID,
	}, &output, &errorsOutput); err != nil {
		t.Fatalf("directive retire: %v", err)
	}
	output.Reset()
	if err := Run(ctx, api, []string{"project", "directive", "list", "--project", "book-1"}, &output, &errorsOutput); err != nil {
		t.Fatalf("directive list: %v", err)
	}
	var listed []model.Directive
	if err := json.Unmarshal(output.Bytes(), &listed); err != nil {
		t.Fatalf("decode list output: %v", err)
	}
	if len(listed) != 1 || listed[0].Status != model.DirectiveRetired {
		t.Fatalf("listed = %#v", listed)
	}
}

func TestProjectAdjudicationCommands(t *testing.T) {
	ctx := context.Background()
	authorityStore, err := store.Open(ctx, filepath.Join(t.TempDir(), "ainovel.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer authorityStore.Close()
	api := bootstrap.New(authorityStore, bootstrap.Options{})
	if _, err := api.Projects.CreateProject(ctx, projectdoc.CreateProjectCommand{
		ProjectID: "book-1", ChangeID: "create-book-1", UserID: "user-1", Reason: "创建作品",
		Draft: projectdoc.ProjectDraft{Intent: model.Intent{Premise: "凡人修仙"}}, CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("create project: %v", err)
	}
	var output, errorsOutput bytes.Buffer
	if err := Run(ctx, api, []string{"project", "adjudication", "list", "--project", "book-1"}, &output, &errorsOutput); err != nil {
		t.Fatalf("adjudication list: %v", err)
	}
	if strings.TrimSpace(output.String()) != "[]" {
		t.Fatalf("empty list output = %q", output.String())
	}
	if err := Run(ctx, api, []string{
		"project", "adjudication", "add", "--project", "book-1", "--reason", "接受", "--finding", "review/0",
	}, &output, &errorsOutput); err == nil {
		t.Fatal("adjudication add without --user must fail")
	}
	if err := Run(ctx, api, []string{
		"project", "adjudication", "add", "--project", "book-1", "--user", "user-1", "--reason", "接受", "--finding", "review/0",
	}, &output, &errorsOutput); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("adjudication add for an unknown verdict err = %v", err)
	}
}

// rebindingExecutor 让 headless 测试无需真实模型即可切换绑定。
type rebindingExecutor struct{ bound bool }

func (e *rebindingExecutor) Identity() string { return "llm.agent@1" }
func (e *rebindingExecutor) Execute(context.Context, model.Operation) (model.OperationOutcome, error) {
	return model.OperationOutcome{}, errors.New("not executed")
}
func (e *rebindingExecutor) Bind(models.Bindings) { e.bound = true }
func (e *rebindingExecutor) Bound() bool          { return e.bound }

func TestModelCommandsSwitchBindingsAndPersist(t *testing.T) {
	ctx := context.Background()
	authorityStore, err := store.Open(ctx, filepath.Join(t.TempDir(), "ainovel.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer authorityStore.Close()
	configDir := t.TempDir()
	api := bootstrap.New(authorityStore, bootstrap.Options{ConfigDir: configDir, Executors: task.ExecutorSet{LLM: &rebindingExecutor{}}})
	cfg := appconfig.Config{}.WithProvider("deepseek", "deepseek-chat", appconfig.ProviderConfig{APIKey: "k"})
	cfg = cfg.WithProvider("proxy", "gpt-5", appconfig.ProviderConfig{Type: "openai", APIKey: "p"})
	cfg = cfg.WithProvider("deepseek", "deepseek-chat", cfg.Providers["deepseek"])
	if err := api.Models.Apply(cfg); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		var output, errorsOutput bytes.Buffer
		if err := Run(ctx, api, args, &output, &errorsOutput); err != nil {
			t.Fatalf("%v: %v; stderr=%s", args, err, errorsOutput.String())
		}
		return output.String()
	}
	var choices []binding.Choice
	if err := json.Unmarshal([]byte(run("model", "list")), &choices); err != nil || len(choices) != 2 || !choices[0].Current {
		t.Fatalf("model list = %v %v", choices, err)
	}
	var selection binding.Selection
	if err := json.Unmarshal([]byte(run("model", "use", "2")), &selection); err != nil || selection.Connection != "proxy" || selection.Model != "gpt-5" {
		t.Fatalf("model use by index = %+v %v", selection, err)
	}
	if err := json.Unmarshal([]byte(run("model", "use", "--role", "writer", "--connection", "deepseek", "deepseek-reasoner")), &selection); err != nil || selection.Role != "writer" || selection.Model != "deepseek-reasoner" {
		t.Fatalf("model use role = %+v %v", selection, err)
	}
	if err := json.Unmarshal([]byte(run("model", "effort", "--role", "writer", "high")), &selection); err != nil || selection.Thinking != "high" {
		t.Fatalf("model effort = %+v %v", selection, err)
	}
	var all []binding.Selection
	if err := json.Unmarshal([]byte(run("model")), &all); err != nil || len(all) != 6 || all[0].Model != "gpt-5" {
		t.Fatalf("model = %+v %v", all, err)
	}
	run("model", "use", "--role", "reviser", "deepseek-chat")
	if got := api.Models.Current("reviser"); got.Inherited || got.Connection != "deepseek" || got.Model != "deepseek-chat" {
		t.Fatalf("省略连接名应使用当前生效连接，得到 %+v", got)
	}
	run("model", "use", "--role", "reviser", "--inherit")
	if got := api.Models.Current("reviser"); !got.Inherited || got.Model != "deepseek-reasoner" || got.Thinking != "high" {
		t.Fatalf("改稿没有继承写手绑定 %+v", got)
	}
	if err := json.Unmarshal([]byte(run("model", "use", "--role", "writer", "--inherit")), &selection); err != nil || !selection.Inherited {
		t.Fatalf("model use --inherit = %+v %v", selection, err)
	}
	saved, err := appconfig.LoadConfig(configDir)
	if err != nil || saved.Provider != "proxy" || saved.Model != "gpt-5" || len(saved.Roles) != 0 {
		t.Fatalf("saved = %#v %v", saved, err)
	}
	var output, errorsOutput bytes.Buffer
	if err := Run(ctx, api, []string{"model", "effort", "extreme"}, &output, &errorsOutput); err == nil || !strings.Contains(err.Error(), "未知思考强度") {
		t.Fatalf("invalid effort accepted: %v", err)
	}
}
