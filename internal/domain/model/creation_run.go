package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// CreationRun 是一次持续创作的运行主体（D27）：从目标出发驱动一串 Operation，
// 直到完成契约满足（D29）或被显式终止。它记录目标、运行策略与预设摘要；
// Ownership/Approval 等控制权威仍以 Project 最新已批准 Revision 为准。
type CreationRunState string

const (
	RunRunning     CreationRunState = "running"
	RunWaitingUser CreationRunState = "waiting_user"
	RunPaused      CreationRunState = "paused"
	RunCompleted   CreationRunState = "completed"
	RunFailed      CreationRunState = "failed"
	RunCancelled   CreationRunState = "cancelled"
)

// GoalKind 标记目标的种类（D49）：内核只持有 Kind 与 Payload，什么算完成、下一步
// 做什么由应用编排层按种类的推导器决定。
type GoalKind string

const GoalNovel GoalKind = "novel"

type CreationRunGoal struct {
	Kind    GoalKind        `json:"kind"`
	Payload json.RawMessage `json:"payload"`
}

func (g CreationRunGoal) Validate() error {
	if strings.TrimSpace(string(g.Kind)) == "" || len(g.Payload) == 0 || !json.Valid(g.Payload) {
		return fmt.Errorf("creation run goal requires a kind and a JSON payload: %w", ErrInvalid)
	}
	return nil
}

func (g CreationRunGoal) Equal(other CreationRunGoal) bool {
	return g.Kind == other.Kind && bytes.Equal(g.Payload, other.Payload)
}

// NovelGoal 是小说目标的载荷。TargetChapters 为 0 表示篇幅交给 AI（故事到了
// 终点时规划收官，D98），正数表示用户固定。前提只在作品的创作意图里，会随修改变，不抄进目标。
type NovelGoal struct {
	TargetChapters int          `json:"target_chapters,omitempty"`
	PauseAfter     PlanNodeKind `json:"pause_after,omitempty"`
	// ResumeAt 是上次等用户确认的下一章章纲，重进同一章时不再重复暂停。
	ResumeAt string `json:"resume_at,omitempty"`
}

func (g NovelGoal) Validate() error {
	if g.PauseAfter != "" && g.PauseAfter != PlanArc && g.PauseAfter != PlanVolume {
		return fmt.Errorf("pause_after must be arc or volume: %w", ErrInvalid)
	}
	if g.TargetChapters < 0 {
		return fmt.Errorf("creation run target chapters cannot be negative: %w", ErrInvalid)
	}
	return nil
}

// Goal 封装为运行目标；载荷只有字符串与整数，编码不会失败。
func (g NovelGoal) Goal() CreationRunGoal {
	payload, _ := json.Marshal(g)
	return CreationRunGoal{Kind: GoalNovel, Payload: payload}
}

func DecodeNovelGoal(goal CreationRunGoal) (NovelGoal, error) {
	if goal.Kind != GoalNovel {
		return NovelGoal{}, fmt.Errorf("goal kind %q is not a novel goal: %w", goal.Kind, ErrInvalid)
	}
	var novel NovelGoal
	if err := DecodeStrict(goal.Payload, &novel); err != nil {
		return NovelGoal{}, fmt.Errorf("decode novel goal: %w", err)
	}
	return novel, novel.Validate()
}

// CreationRunStrategy 是连续创作的显式自动化边界。预设只负责给出初值，
// Coordinator 此后只读取这份版本化策略，不再判断预设身份（D24/D27）。每次规划
// 多少章不在策略里：由规划者决定（D67）。
type CreationRunStrategy struct {
	AutoRepairBudget int `json:"auto_repair_budget"`
}

func (s CreationRunStrategy) Validate() error {
	if s.AutoRepairBudget < 0 {
		return fmt.Errorf("creation run strategy requires a non-negative repair budget: %w", ErrInvalid)
	}
	return nil
}

// CreationRunPreset 只用于追溯启动边界，不是当前控制策略。Approval 的唯一
// 有效来源始终是 Project 最新已批准 Revision。
type CreationRunPreset struct {
	Source   string         `json:"source"`
	Digest   string         `json:"digest"`
	Approval ApprovalPolicy `json:"approval"`
}

// NewCreationRunPreset 生成可追溯的启动预设：Source 只标记入口，身份摘要由
// approval 与 strategy 决定，各入口不得自行拼装。
func NewCreationRunPreset(
	source string,
	approval ApprovalPolicy,
	strategy CreationRunStrategy,
) (CreationRunPreset, error) {
	digest, err := DigestJSON(struct {
		Source   string              `json:"source"`
		Approval ApprovalPolicy      `json:"approval"`
		Strategy CreationRunStrategy `json:"strategy"`
	}{Source: source, Approval: approval, Strategy: strategy})
	if err != nil {
		return CreationRunPreset{}, fmt.Errorf("encode creation run preset: %w", err)
	}
	return CreationRunPreset{Source: source, Digest: digest, Approval: approval}, nil
}

func (p CreationRunPreset) Validate() error {
	if strings.TrimSpace(p.Source) == "" || strings.TrimSpace(p.Digest) == "" {
		return fmt.Errorf("creation run preset source and digest are required: %w", ErrInvalid)
	}
	switch p.Approval {
	case ApprovalAuto, ApprovalMilestone, ApprovalManual:
		return nil
	default:
		return fmt.Errorf("unknown preset approval policy %q: %w", p.Approval, ErrInvalid)
	}
}

type CreationRun struct {
	ID          string              `json:"id"`
	ProjectID   string              `json:"project_id"`
	Goal        CreationRunGoal     `json:"goal"`
	Strategy    CreationRunStrategy `json:"strategy"`
	Preset      CreationRunPreset   `json:"preset"`
	State       CreationRunState    `json:"state"`
	StateReason string              `json:"state_reason,omitempty"`
	// CompletedRevision 把“完成”绑定到具体 Revision（D29）：之后的任何修改都是新一轮创作。
	CompletedRevision Revision `json:"completed_revision,omitempty"`
	// WaitingOperationID 是运行停下等待其审批的任务（D64），决定卡据此呈现稿件：转入
	// waiting_user 时写入，暂停时保留，其余转移清空。
	WaitingOperationID string    `json:"waiting_operation_id,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// DisplayReason 让旧版本因接口不兼容停下的书也能展示修复步骤，保留原始运行记录。
func (r CreationRun) DisplayReason() string {
	if r.State == RunWaitingUser && r.WaitingOperationID == "" {
		if hint := ChatToolGuidance(r.StateReason); hint != "" {
			return hint
		}
	}
	return r.StateReason
}

func (r CreationRun) Validate() error {
	if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.ProjectID) == "" {
		return fmt.Errorf("creation run id and project are required: %w", ErrInvalid)
	}
	if err := r.Goal.Validate(); err != nil {
		return err
	}
	if err := r.Strategy.Validate(); err != nil {
		return err
	}
	if err := r.Preset.Validate(); err != nil {
		return err
	}
	switch r.State {
	case RunRunning, RunWaitingUser, RunPaused, RunCompleted, RunFailed, RunCancelled:
	default:
		return fmt.Errorf("unknown creation run state %q: %w", r.State, ErrInvalid)
	}
	if r.State == RunCompleted && r.CompletedRevision <= InitialRevision {
		return fmt.Errorf("completed creation run must bind a revision: %w", ErrInvalid)
	}
	if r.State != RunCompleted && r.CompletedRevision != InitialRevision {
		return fmt.Errorf("only completed creation runs bind a revision: %w", ErrInvalid)
	}
	if r.WaitingOperationID != "" && r.State != RunWaitingUser && r.State != RunPaused {
		return fmt.Errorf("a %s creation run cannot wait on an operation: %w", r.State, ErrInvalid)
	}
	if r.CreatedAt.IsZero() || r.UpdatedAt.IsZero() || r.UpdatedAt.Before(r.CreatedAt) {
		return fmt.Errorf("creation run timestamps are invalid: %w", ErrInvalid)
	}
	return nil
}

// RunTransition 是一次运行状态转移。WaitingOperationID 只随转入 waiting_user 写入；转入
// paused 保留原值，其余转移清空。
type RunTransition struct {
	From, To           CreationRunState
	Reason             string
	CompletedRevision  Revision
	WaitingOperationID string
}

func (t RunTransition) Validate() error {
	if !canTransitionCreationRun(t.From, t.To) {
		return fmt.Errorf("creation run cannot go %s -> %s: %w", t.From, t.To, ErrStateConflict)
	}
	if (t.To == RunCompleted) != (t.CompletedRevision > InitialRevision) {
		return fmt.Errorf("completed creation run must bind a revision, other states must not: %w", ErrInvalid)
	}
	if t.WaitingOperationID != "" && t.To != RunWaitingUser {
		return fmt.Errorf("only waiting_user records the awaited operation: %w", ErrInvalid)
	}
	return nil
}

// KeepsWaiting 报告转移是否保留运行原有的等待任务。
func (t RunTransition) KeepsWaiting() bool { return t.To == RunPaused }

// Run 事件（§6.3）：目标与运行策略的每次修改都是版本化事件；
// Operation 创建时绑定当时的策略版本（最近一次策略事件的序号）。
const (
	RunEventCreated          = "created"
	RunEventGoalUpdated      = "goal_updated"
	RunEventStrategyUpdated  = "strategy_updated"
	RunEventOperationCreated = "operation_created"
)

type CreationRunEvent struct {
	RunID     string          `json:"run_id"`
	Sequence  int64           `json:"sequence"`
	Kind      string          `json:"kind"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
}

// OperationCreated 是 operation_created 事件的载荷：创建的任务与它绑定的策略版本。
type OperationCreated struct {
	OperationID   string `json:"operation_id"`
	PolicyVersion int64  `json:"policy_version"`
}

// OperationCreated 解码 operation_created 事件的载荷。
func (e CreationRunEvent) OperationCreated() (OperationCreated, error) {
	var payload OperationCreated
	if err := json.Unmarshal(e.Payload, &payload); err != nil {
		return OperationCreated{}, fmt.Errorf("run %q event %d payload is corrupt: %w", e.RunID, e.Sequence, err)
	}
	return payload, nil
}

func canTransitionCreationRun(from, to CreationRunState) bool {
	switch from {
	case RunRunning:
		return to == RunWaitingUser || to == RunPaused || to == RunCompleted ||
			to == RunFailed || to == RunCancelled
	case RunWaitingUser:
		return to == RunRunning || to == RunPaused || to == RunCancelled
	case RunPaused:
		return to == RunRunning || to == RunCancelled
	default:
		return false
	}
}
