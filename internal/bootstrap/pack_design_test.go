package bootstrap_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/voocel/agentcore"
	"github.com/voocel/ainovel-cli/internal/app/resource"
	"github.com/voocel/ainovel-cli/internal/app/task"
	"github.com/voocel/ainovel-cli/internal/bootstrap"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/capability"
	"github.com/voocel/ainovel-cli/internal/infra/llm/models"
	"github.com/voocel/litellm"
	"github.com/voocel/litellm/litellmtest"
)

func packTestApp(t *testing.T, provider litellm.Provider) *bootstrap.App {
	t.Helper()
	client, err := litellm.New(provider)
	if err != nil {
		t.Fatal(err)
	}
	db := openTestStore(t)
	runtime := capability.NewRuntime(db)
	runtime.Bind(models.Bindings{Default: models.Binding{
		Provider: "test", Model: "editor", Digest: "editor", Chat: agentcore.Model{Client: client, Request: litellm.Request{Model: "editor"}},
	}})
	return bootstrap.New(db, bootstrap.Options{Executors: task.ExecutorSet{LLM: runtime}})
}

func TestComparePacks(t *testing.T) {
	provider := litellmtest.New(litellmtest.Text("门缝里有张票，票上写着：明天。"), litellmtest.Text("\ufeff场次 01｜外景｜渡口｜夜\r\n△ 他捡起船票。\r老陈：明天？"))
	app := packTestApp(t, provider)
	cmd := resource.ComparePackCommand{Task: "写一个渡口的开场", Dir: filepath.Join("..", "..", "examples", "packs", "short-drama")}
	got, err := app.Resources.ComparePacks(t.Context(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	base, ok := got.Base.Evals["short-drama"]
	if got.Candidate.Text != "场次 01｜外景｜渡口｜夜\n△ 他捡起船票。\n老陈：明天？" || !base.Evaluated {
		t.Fatalf("trial: %+v", got)
	}
	if !ok || base.Passed || base.Suites[0].Checks[2].Passed || !got.Candidate.Evals["short-drama"].Passed {
		t.Fatalf("checks: %+v / %+v", got.Base.Evals, got.Candidate.Evals)
	}
	requests := provider.Requests()
	if len(requests) != 2 {
		t.Fatalf("calls: %d", len(requests))
	}
	for i, r := range requests {
		system := fmt.Sprint(r.Messages[0])
		if strings.Contains(system, "场次 01") != (i == 1) || strings.Contains(system, "scene-header") || !strings.Contains(fmt.Sprint(r.Messages[1]), cmd.Task) {
			t.Fatalf("group %d: %v", i, r.Messages)
		}
	}
	cmd.Candidate = []resource.PackRef{{ID: "missing-pack"}}
	if _, err := app.Resources.ComparePacks(t.Context(), cmd); err == nil || len(provider.Requests()) != 2 {
		t.Fatalf("failed preflight: %v", err)
	}
}

func TestCompareRejectsEvalAsPrompt(t *testing.T) {
	provider := litellmtest.New()
	app := packTestApp(t, provider)
	dir := t.TempDir()
	for name, text := range map[string]string{
		"pack.jsonc":  `{"id":"conflict","name":"冲突","version":"1","prompts":{"writer.chapter_draft":"./check.jsonc"},"evals":["check.jsonc"]}`,
		"check.jsonc": `{"id":"check","checks":[{"id":"rain","type":"contains","text":"雨"}]}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_, err := app.Resources.ComparePacks(t.Context(), resource.ComparePackCommand{Task: "雨夜", Dir: dir})
	if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "check.jsonc") || len(provider.Requests()) != 0 {
		t.Fatalf("preflight: %v, calls: %d", err, len(provider.Requests()))
	}
}

func TestCompareRejectsEmptyFirstSample(t *testing.T) {
	provider := litellmtest.New(litellmtest.Text("\ufeff\r\n"), litellmtest.Text("第二篇"))
	app := packTestApp(t, provider)
	_, err := app.Resources.ComparePacks(t.Context(), resource.ComparePackCommand{Task: "雨夜"})
	if err == nil || !strings.Contains(err.Error(), "A 组") || len(provider.Requests()) != 1 {
		t.Fatalf("empty sample: %v, calls: %d", err, len(provider.Requests()))
	}
}

func TestComparePacksInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	provider := &lazyProvider{replies: []func() litellmtest.Reply{
		fixed(litellmtest.Text("第一篇")), fixed(litellmtest.Fail(errors.New("写作失败"))),
		fixed(litellmtest.Text("第一篇")), func() litellmtest.Reply { cancel(); return litellmtest.Reply{Stall: true} },
	}}
	app := packTestApp(t, provider)
	cmd := resource.ComparePackCommand{Task: "雨夜"}
	if _, err := app.Resources.ComparePacks(ctx, cmd); err == nil || !strings.Contains(err.Error(), "B 组") || !strings.Contains(err.Error(), "写作失败") {
		t.Fatalf("second group: %v", err)
	}
	if _, err := app.Resources.ComparePacks(ctx, cmd); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestDesignPackFromNotes(t *testing.T) {
	ctx := t.Context()
	const answer = `{"name":"延迟揭晓","category":"技法","description":"以物件建立悬念",
	"rules":[],"methods":[{"slot":"writer.chapter_draft","instruction":"先呈现物件的异常，再推迟解释"}],
	"prioritize":["character_knowledge"],"focus":["读者何时首次看到异常？"],
 "checks":[{"id":"clue","name":"线索","at":"chapter.submit","when":{"chapters":[],"every_chapters":3,"arc_end":false},"inputs":["chapter"],"prompt":"核对可见的线索。"}],
	"observations":[{"source":1,"anchor":"门把上挂着一枚铜环","lesson":"物件先于解释出现"}]}`
	bad := strings.ReplaceAll(answer, "门把上挂着一枚铜环", "虚构的证据")
	briefOnly, _, _ := strings.Cut(answer, `"observations":`)
	provider := litellmtest.New(litellmtest.Text(answer), litellmtest.Text(bad), litellmtest.Text(bad), litellmtest.Text(briefOnly+`"observations":[]}`))
	app := packTestApp(t, provider)
	root := t.TempDir()
	source := filepath.Join(root, "private-notes.md")
	if err := os.WriteFile(source, []byte("我的阅读笔记\r\n门把上挂着一枚铜环。"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := resource.GeneratePackCommand{ID: "my-craft", Dir: filepath.Join(root, "craft"), Brief: "提炼悬念手法，独立核对线索", SourceFiles: []string{source}}
	result, err := app.Resources.GeneratePack(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Observations) != 1 || result.Observations[0].Line != 2 || result.Manifest.ID != cmd.ID {
		t.Fatalf("design: %+v", result)
	}
	payload, err := json.Marshal(result.Manifest)
	if err != nil || strings.Contains(string(payload), "铜环") || strings.Contains(string(payload), "物件先于解释") {
		t.Fatalf("source material in pack: %s", payload)
	}
	if _, err = app.Resources.ReadPack(ctx, resource.PackRef{ID: cmd.ID}); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("draft auto-installed: %v", err)
	}
	preview, err := app.Resources.PreviewPack(ctx, nil, cmd.Dir, "writer.compose")
	if err != nil || len(preview.Blocks) != 1 || len(preview.Context.Prioritize) != 1 || len(preview.Checks) != 1 || preview.Checks[0].Prompt != "核对可见的线索。" || preview.Checks[0].When.Matches(2, false) {
		t.Fatalf("preview: %+v, %v", preview, err)
	}
	if _, err := app.Resources.GeneratePack(ctx, cmd); !errors.Is(err, os.ErrExist) || len(provider.Requests()) != 1 {
		t.Fatalf("existing dir: %v", err)
	}
	cmd.Dir = filepath.Join(root, "bad")
	if _, err := app.Resources.GeneratePack(ctx, cmd); err == nil || !strings.Contains(err.Error(), "anchor") {
		t.Fatalf("made-up source accepted: %v", err)
	}
	if _, err := os.Stat(cmd.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid draft written: %v", err)
	}
	cmd.Dir, cmd.SourceFiles = filepath.Join(root, "brief"), nil
	result, err = app.Resources.GeneratePack(ctx, cmd)
	if err != nil || len(result.Observations) != 0 || result.Manifest.PromptOverlays["writer.chapter_draft"] == "" {
		t.Fatalf("brief only: %+v, %v", result, err)
	}
}

func TestDesignPackFromBook(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "novel.txt")
	var content strings.Builder
	var replies []litellmtest.Reply
	for i := 1; i <= 17; i++ {
		fmt.Fprintf(&content, "第%d章 风声\r\n星🌙异响%d。\r\n", i, i)
		replies = append(replies, litellmtest.Text(`{"observations":[{"anchor":"异响","lesson":"异常先于解释"}]}`))
	}
	if err := os.WriteFile(path, []byte(content.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	book, err := resource.ScanBook(path, resource.DefaultSegmentRunes)
	if err != nil || book.Headings != 17 || book.Calls() != 21 {
		t.Fatalf("scan: %d headings, %d calls, %v", book.Headings, book.Calls(), err)
	}
	const draft = `{"name":"呼应","category":"技法","description":"首尾呼应","rules":["开场设疑"],"methods":[],"prioritize":[],"focus":["旧事如何回响？"],"checks":[],"observations":[]}`
	replies = append(replies,
		litellmtest.Text(`{"insights":[{"technique":"留白","evidence":[1,16]}]}`),
		litellmtest.Text(`{"insights":[{"technique":"揭晓","evidence":[1]}]}`),
		litellmtest.Text(`{"insights":[{"technique":"跨章呼应","evidence":[2,1]}]}`),
		litellmtest.Text(draft), litellmtest.Text(draft))
	provider := litellmtest.New(replies...)
	app := packTestApp(t, provider)
	book.CacheDir = filepath.Join(root, "study")
	cmd := resource.GeneratePackCommand{ID: "echo", Book: &book}
	for i, dir := range []string{"first", "second"} {
		cmd.Dir = filepath.Join(root, dir)
		got, err := app.Resources.GeneratePack(t.Context(), cmd)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Observations) != 17 || got.Observations[16].Line != 34 || got.Observations[16].Column != 3 ||
			len(got.Insights) != 1 || !slices.Equal(got.Insights[0].Evidence, []int{1, 16, 17}) {
			t.Fatalf("evidence: %+v, %+v", got.Insights, got.Observations)
		}
		requests := provider.Requests()
		if len(requests) != book.Calls()+i {
			t.Fatalf("requests after %s: %d", dir, len(requests))
		}
		last := fmt.Sprint(requests[len(requests)-1].Messages)
		if !strings.Contains(last, "跨章呼应") || strings.Contains(last, "异响") {
			t.Fatalf("unexpected final request: %s", last)
		}
	}
}
