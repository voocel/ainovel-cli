package bootstrap_test

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/voocel/ainovel-cli/internal/app/task"
	"github.com/voocel/ainovel-cli/internal/bootstrap"
	"github.com/voocel/ainovel-cli/internal/domain/change"
	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/domain/operation"
	"github.com/voocel/ainovel-cli/internal/infra/store"
)

type testApp struct {
	*bootstrap.App
	store      *store.Store
	changes    *change.Engine
	operations *operation.Engine
	Evidence   *evidenceReader
	now        func() time.Time
}

func newTestApp(s *store.Store, options ...bootstrap.Options) *testApp {
	var opts bootstrap.Options
	if len(options) > 0 {
		opts = options[0]
	}
	now := opts.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	changes := change.New(s)
	fixture := &testApp{store: s, changes: changes, operations: operation.NewEngine(s, changes, opts.Contracts...), now: now}
	fixture.Evidence = newEvidenceReader(s, changes, fixture.operations)
	opts.Now = func() time.Time { return fixture.now() }
	fixture.App = bootstrap.New(s, opts)
	return fixture
}
func newTestAppWithExecutor(s *store.Store, e operation.Executor) *testApp {
	return newTestApp(s, bootstrap.Options{Executors: task.ExecutorSet{LLM: e}})
}
func newTestAppWithExecutors(s *store.Store, e task.ExecutorSet, contracts ...operation.VerdictContract) *testApp {
	return newTestApp(s, bootstrap.Options{Executors: e, Contracts: contracts})
}

// runOperations 按创建序取一轮创作的全部 Operation。
func runOperations(ctx context.Context, api *bootstrap.App, runID string) ([]model.Operation, error) {
	ids, err := api.Runs.RunOperationIDs(ctx, runID)
	if err != nil {
		return nil, err
	}
	operations := make([]model.Operation, len(ids))
	for i, id := range ids {
		if operations[i], err = api.Tasks.Operation(ctx, id); err != nil {
			return nil, err
		}
	}
	return operations, nil
}

// Slot IDs are asserted by integration tests because recovery preserves them.
func runQuickID(runID string, parts ...string) string { return runID + ":" + strings.Join(parts, ":") }

// planID 是首次规划的槽位 ID：编码篇幅输入（D67），首次规划时还没有罗盘。
func planID(runID string, fixed int) string {
	return runQuickID(runID, "plan", fmt.Sprintf("f%d", fixed))
}

// reviewAt 报告任务是否为本轮在 revision 上派发的审阅：审阅 ID 还含窗口与要求摘要（D62），
// 测试按 Revision 认领。
func reviewAt(operationID, runID string, revision model.Revision) bool {
	return strings.HasPrefix(operationID, runID+":review:") &&
		strings.Contains(operationID, ":r"+strconv.FormatInt(int64(revision), 10)+":")
}

// findReview 取本轮在 revision 上派发的第一个审阅任务。
func findReview(t *testing.T, s *store.Store, runID string, revision model.Revision) (model.Operation, bool) {
	t.Helper()
	ctx := context.Background()
	events, err := s.ListCreationRunEvents(ctx, runID)
	if err != nil {
		t.Fatalf("list run events: %v", err)
	}
	for _, event := range events {
		if event.Kind != model.RunEventOperationCreated {
			continue
		}
		created, err := event.OperationCreated()
		if err != nil {
			t.Fatal(err)
		}
		if !reviewAt(created.OperationID, runID, revision) {
			continue
		}
		operation, err := s.GetOperation(ctx, created.OperationID)
		if err != nil {
			t.Fatalf("read review operation: %v", err)
		}
		return operation, true
	}
	return model.Operation{}, false
}
