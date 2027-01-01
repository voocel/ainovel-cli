package headless

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/voocel/ainovel-cli/internal/app/resource"
	"github.com/voocel/ainovel-cli/internal/app/task"
	"github.com/voocel/ainovel-cli/internal/bootstrap"
	"github.com/voocel/ainovel-cli/internal/domain/model"
)

func runOperation(ctx context.Context, api *bootstrap.App, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("operation 需要 start、restart、run、show、attempts、transcript、pause、resume、cancel、priority、recover 或 prune 子命令")
	}
	verb, rest := args[0], args[1:]
	switch verb {
	case "start":
		return runOperationStart(ctx, api, rest, stdout, stderr)
	case "restart":
		return runOperationRestart(ctx, api, rest, stdout, stderr)
	case "run":
		return runOperationRun(ctx, api, rest, stdout, stderr)
	case "show":
		return runOperationShow(ctx, api, rest, stdout, stderr)
	case "attempts", "transcript":
		return runOperationRecords(ctx, api, verb, rest, stdout, stderr)
	case "pause", "resume", "cancel":
		return runOperationTransition(ctx, api, verb, rest, stdout, stderr)
	case "priority":
		return runOperationPriority(ctx, api, rest, stdout, stderr)
	case "recover":
		return runOperationRecover(ctx, api, rest, stdout, stderr)
	case "prune":
		removed, err := api.Tasks.PruneTranscripts(ctx)
		return writeResult(stdout, map[string]int{"removed": removed}, err)
	default:
		return fmt.Errorf("未知 operation 子命令 %q", verb)
	}
}

func runOperationStart(ctx context.Context, api *bootstrap.App, args []string, stdout, stderr io.Writer) error {
	flags := newFlags("operation start", stderr)
	id := flags.String("id", "", "Operation ID")
	projectID := flags.String("project", "", "Project ID")
	runID := flags.String("run", "", "内容类任务所属 Creation Run ID")
	kind := flags.String("kind", "", "Operation kind")
	inputPath := flags.String("input", "", "任务输入 JSON 文件")
	policy := flags.String("approval", "manual", "auto、milestone 或 manual")
	priority := flags.Int("priority", 0, "优先级")
	var packIDs, profileRefs, dependencyIDs stringValues
	flags.Var(&packIDs, "pack", "按顺序启用 Pack id 或 id@revision，可重复")
	flags.Var(&profileRefs, "creator-profile", "启用 id@scope Creator Profile；可重复")
	flags.Var(&dependencyIDs, "depends-on", "依赖的 Operation ID；可重复")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *id == "" || *projectID == "" || *kind == "" || *inputPath == "" || *runID == "" {
		return fmt.Errorf("operation start 需要 --id --project --kind --input --run")
	}
	input, err := os.ReadFile(*inputPath)
	if err != nil {
		return fmt.Errorf("read operation input: %w", err)
	}
	packs, err := resource.ParsePackRefs(packIDs)
	if err != nil {
		return err
	}
	profiles, err := parseCreatorProfileRefs(profileRefs)
	if err != nil {
		return err
	}
	operation, err := api.Tasks.StartOperation(ctx, task.StartOperationCommand{
		OperationID: *id, ProjectID: *projectID, Kind: model.OperationKind(*kind), RunID: *runID,
		Priority: *priority, Input: input,
		Packs: packs, CreatorProfiles: profiles, DependsOn: dependencyIDs,
		ApprovalPolicy: model.ApprovalPolicy(*policy), CreatedAt: time.Now().UTC(),
	})
	return writeResult(stdout, operation, err)
}

func runOperationRestart(ctx context.Context, api *bootstrap.App, args []string, stdout, stderr io.Writer) error {
	flags := newFlags("operation restart", stderr)
	fromID := flags.String("from", "", "来源 Operation ID")
	id := flags.String("id", "", "新 Operation ID")
	policy := flags.String("approval", "", "新审批策略；默认沿用")
	var packIDs, profileRefs stringValues
	flags.Var(&packIDs, "pack", "按顺序启用 Pack id 或 id@revision，不传则沿用旧 Revision")
	flags.Var(&profileRefs, "creator-profile", "使用最新 id@scope Profile；可重复；不传则沿用旧 Revision")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *fromID == "" || *id == "" || flags.NArg() != 0 {
		return fmt.Errorf("operation restart 需要 --from --id")
	}
	// nil 表示沿用旧 Revision，所以只在显式传入时构造引用。
	packs, err := resource.ParsePackRefs(packIDs)
	if err != nil {
		return err
	}
	var profiles []resource.CreatorProfileRef
	if len(profileRefs) != 0 {
		profiles, err = parseCreatorProfileRefs(profileRefs)
		if err != nil {
			return err
		}
	}
	operation, err := api.Tasks.RestartOperation(ctx, task.RestartOperationCommand{
		FromOperationID: *fromID, OperationID: *id,
		Packs: packs, CreatorProfiles: profiles,
		ApprovalPolicy: model.ApprovalPolicy(*policy), CreatedAt: time.Now().UTC(),
	})
	return writeResult(stdout, operation, err)
}

func runOperationRun(ctx context.Context, api *bootstrap.App, args []string, stdout, stderr io.Writer) error {
	flags := newFlags("operation run", stderr)
	id := flags.String("id", "", "指定 Operation ID；留空则执行队列中的下一个")
	worker := flags.String("worker", "", "Worker instance ID")
	lease := flags.Duration("lease", task.DefaultLease, "Worker lease")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *worker == "" {
		return fmt.Errorf("operation run 需要 --worker")
	}
	var result any
	var err error
	if *id == "" {
		result, err = api.Tasks.RunNextOperation(ctx, *worker, *lease, time.Now().UTC())
	} else {
		result, err = api.Tasks.RunOperation(ctx, *id, *worker, *lease, time.Now().UTC())
	}
	return writeResult(stdout, result, err)
}

func runOperationShow(ctx context.Context, api *bootstrap.App, args []string, stdout, stderr io.Writer) error {
	flags := newFlags("operation show", stderr)
	id := flags.String("id", "", "Operation ID")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *id == "" {
		return fmt.Errorf("operation show 需要 --id")
	}
	operation, err := api.Tasks.Operation(ctx, *id)
	return writeResult(stdout, operation, err)
}

// runOperationRecords 输出任务的执行记录（D72）：attempts 是各次尝试的摘要，transcript
// 是尚未回收的对话记录。
func runOperationRecords(ctx context.Context, api *bootstrap.App, verb string, args []string, stdout, stderr io.Writer) error {
	flags := newFlags("operation "+verb, stderr)
	id := flags.String("id", "", "Operation ID")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *id == "" {
		return fmt.Errorf("operation %s 需要 --id", verb)
	}
	if verb == "attempts" {
		attempts, err := api.Tasks.OperationAttempts(ctx, *id)
		return writeResult(stdout, attempts, err)
	}
	transcript, err := api.Tasks.OperationTranscript(ctx, *id)
	return writeResult(stdout, transcript, err)
}

// runOperationTransition 处理 pause / resume / cancel 三个只带 --id 的状态迁移。
func runOperationTransition(ctx context.Context, api *bootstrap.App, verb string, args []string, stdout, stderr io.Writer) error {
	flags := newFlags("operation "+verb, stderr)
	id := flags.String("id", "", "Operation ID")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *id == "" {
		return fmt.Errorf("operation %s 需要 --id", verb)
	}
	var operation model.Operation
	var err error
	switch verb {
	case "pause":
		operation, err = api.Tasks.PauseOperation(ctx, *id, time.Now().UTC())
	case "resume":
		operation, err = api.Tasks.ResumeOperation(ctx, *id, time.Now().UTC())
	case "cancel":
		operation, err = api.Tasks.CancelOperation(ctx, *id, time.Now().UTC())
	}
	return writeResult(stdout, operation, err)
}

func runOperationPriority(ctx context.Context, api *bootstrap.App, args []string, stdout, stderr io.Writer) error {
	flags := newFlags("operation priority", stderr)
	id := flags.String("id", "", "Operation ID")
	priority := flags.Int("value", 0, "新优先级")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *id == "" {
		return fmt.Errorf("operation priority 需要 --id --value")
	}
	operation, err := api.Tasks.ReprioritizeOperation(ctx, *id, *priority, time.Now().UTC())
	return writeResult(stdout, operation, err)
}

func runOperationRecover(ctx context.Context, api *bootstrap.App, args []string, stdout, stderr io.Writer) error {
	flags := newFlags("operation recover", stderr)
	if err := flags.Parse(args); err != nil {
		return err
	}
	ids, err := api.Tasks.RecoverOperations(ctx, time.Now().UTC())
	return writeResult(stdout, ids, err)
}
