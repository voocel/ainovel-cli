package creation

import (
	"context"
	"time"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// Tasks binds application execution settings for one drive invocation. The
// coordinator owns successor selection; implementations prepare and execute work.
type Tasks interface {
	Start(context.Context, string, WorkItem, time.Time) (model.Operation, error)
	Restart(context.Context, string, string, WorkItem, time.Time) (model.Operation, error)
	Resume(context.Context, string, time.Time) (model.Operation, error)
	// Run 执行一项已入队的工作；work 随之传入，实现可向用户转述它的开工与结局。
	Run(context.Context, WorkItem, model.Operation, time.Time) (model.Operation, error)
	// Failures 数该任务有几次尝试以失败收尾：D56 的重开预算只数失败，不数 attempt——
	// attempt 是执行围栏，含进程退出时释放的执行。
	Failures(context.Context, string) (int, error)
	// Revalidate 重判等待审批的任务：候选在当前 Revision 不再成立时转 stale（§5.5 第 4 条）。
	Revalidate(context.Context, model.Operation, time.Time) (model.Operation, error)
}

// Store persists runs and exposes the task identities needed for successor
// selection. Implementations must retain the atomic transition semantics.
type Store interface {
	CurrentRevision(context.Context, model.AuthorityTarget) (model.Revision, error)
	GetOperation(context.Context, string) (model.Operation, error)
	GetProposalByOperation(context.Context, string) (model.Proposal, error)
	CreateCreationRun(context.Context, model.CreationRun) (model.CreationRun, error)
	GetCreationRun(context.Context, string) (model.CreationRun, error)
	ActiveCreationRun(context.Context, string) (model.CreationRun, error)
	LatestCreationRun(context.Context, string) (model.CreationRun, error)
	ListCreationRunEvents(context.Context, string) ([]model.CreationRunEvent, error)
	TransitionCreationRun(context.Context, string, model.RunTransition, time.Time) (model.CreationRun, error)
	// AwaitingRunOperations 与 TransitionOperation 只用于把被新推导取代的待审批任务转为 stale（D64）。
	AwaitingRunOperations(context.Context, string) ([]model.Operation, error)
	TransitionOperation(context.Context, string, model.OperationState, model.OperationState, string, time.Time) (model.Operation, error)
	// RecoverExpiredOperations 把租约过期的执行放回队列，驱动开始前调用。
	RecoverExpiredOperations(context.Context, time.Time) ([]string, error)
	// SettleCreationRun atomically checks the observed goal, strategy and authority
	// revision before recording a goal decision. Conflicts require re-evaluation.
	SettleCreationRun(context.Context, model.CreationRun, model.Revision, model.CreationRunState, string, *model.CreationRunGoal, time.Time) (model.CreationRun, error)
	UpdateCreationRunStrategy(context.Context, string, model.CreationRunStrategy, time.Time) (model.CreationRun, error)
}
