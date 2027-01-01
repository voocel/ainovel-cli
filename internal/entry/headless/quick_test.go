package headless

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/voocel/ainovel-cli/internal/app/novel"
	"github.com/voocel/ainovel-cli/internal/bootstrap"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	appconfig "github.com/voocel/ainovel-cli/internal/infra/config"
	"github.com/voocel/ainovel-cli/internal/infra/store"
)

func TestQuickWriteChatToolConflictStopsAndExplainsRecovery(t *testing.T) {
	const message = "Function tools with reasoning_effort are not supported for gpt-6.1-terra in /v1/chat/completions. To use function tools, use /v1/responses or set reasoning_effort to 'none'."
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct {
			Model  string
			Tools  []json.RawMessage
			Effort string `json:"reasoning_effort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || r.URL.Path != "/v1/chat/completions" || req.Model != "gpt-6.1-terra" || req.Effort != "low" || len(req.Tools) == 0 {
			t.Errorf("unexpected request to %s, model=%q effort=%q tools=%d: %v", r.URL.Path, req.Model, req.Effort, len(req.Tools), err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"type":"invalid_request_error","message":"`+message+`"}}`)
	}))
	defer server.Close()
	ctx := t.Context()
	dir := t.TempDir()
	s, err := store.Open(ctx, filepath.Join(dir, "ainovel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	api := bootstrap.New(s, bootstrap.Options{ConfigDir: dir})
	config := appconfig.Config{Thinking: "low"}.WithProvider("openai", "gpt-6.1-terra", appconfig.ProviderConfig{API: "chat", BaseURL: server.URL + "/v1", APIKey: "test"})
	if err := api.Models.Apply(config); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run(ctx, api, []string{"quick", "write", "--project", "book", "--user", "author", "--premise", "雨夜的邮局"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var result novel.QuickWriteResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 || result.RunState != model.RunWaitingUser {
		t.Fatalf("calls=%d state=%s", calls.Load(), result.RunState)
	}
	for _, want := range []string{"gpt-6.1-terra", "Chat", "工具调用", "模型设置", "Responses", "回原书继续"} {
		if !strings.Contains(result.RunReason, want) {
			t.Fatalf("missing %q in %q", want, result.RunReason)
		}
	}
	ids, err := api.Runs.RunOperationIDs(ctx, result.RunID)
	if err != nil || len(ids) != 1 {
		t.Fatalf("operations=%v: %v", ids, err)
	}
	op, err := api.Tasks.Operation(ctx, ids[0])
	if err != nil || op.FailureCode != model.FailureModelRefused || !strings.Contains(op.Error, message) {
		t.Fatalf("diagnostic code=%s error=%q: %v", op.FailureCode, op.Error, err)
	}

	// 模拟升级时已有的落点，两个只读入口都应直接给出恢复步骤。
	oldReason := "故事蓝图这次没能完成：" + op.Error + "，已自动重试 3 次仍未成功。续跑会带着已有草稿再试一次"
	for _, tr := range []model.RunTransition{
		{From: model.RunWaitingUser, To: model.RunRunning, Reason: "继续"},
		{From: model.RunRunning, To: model.RunWaitingUser, Reason: oldReason},
	} {
		if _, err := s.TransitionCreationRun(ctx, result.RunID, tr, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	out.Reset()
	if err := Run(ctx, api, []string{"creation", "show", "--id", result.RunID}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var run model.CreationRun
	if err := json.Unmarshal(out.Bytes(), &run); err != nil || run.StateReason != result.RunReason {
		t.Fatalf("creation show reason=%q: %v", run.StateReason, err)
	}
	snap, err := api.Workbench.WorkbenchSnapshot(ctx, result.ProjectID)
	if err != nil || snap.Decision == nil || snap.Decision.Reason != result.RunReason || calls.Load() != 1 {
		t.Fatalf("reopened decision=%+v calls=%d: %v", snap.Decision, calls.Load(), err)
	}
}
