package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// schemaVersion 是当前的库结构版本。表结构或存储的 JSON 载荷每变一次升一版（v8：执行记录
// 拆成尝试摘要与对话记录，D72；v9：主编对话，D74；v10：章节标题只在计划节点、提案带来源，
// D77；v11：罗盘与章节计划带长线、章节计划必有转折，D91/D92；v12：篇幅由蓝图收官推出，
// 罗盘只装方向，蓝图只装展开到章的结构，D98；v13：独立核对用量按尝试单列）。
const schemaVersion = 13

// frozenSchemaVersion 是定版冻结的基线（D93）：从它起每一版都附迁移，打开旧库时逐版升上来。
const frozenSchemaVersion = 11

// migrations[v] 把 v 版的库升到 v+1 版，在一个事务里执行。
var migrations = map[int]func(context.Context, *sql.Tx) error{
	11: migrateV11,
	12: migrateV12,
}

// unsupportedSchema 说明库结构版本不符以及怎样处理：比程序新的库是新版程序写的，升级程序
// 即可打开；定版之前的库不迁移（D38），改名保留备查，程序在原位置新建空库；定版之后的旧库
// 由程序正常打开时自动升级，只读打开（诊断）不升级。
func unsupportedSchema(path string, version int) error {
	switch {
	case version > schemaVersion:
		return fmt.Errorf("作品库 %s 的结构版本是 %d，由更新版本的程序写入，当前程序只支持 %d。请升级程序后再打开",
			path, version, schemaVersion)
	case version >= frozenSchemaVersion:
		return fmt.Errorf("作品库 %s 的结构版本是 %d，当前程序需要 %d：正常启动一次程序即自动升级（升级前备份为 %s）",
			path, version, schemaVersion, backupPath(path, version))
	}
	return fmt.Errorf("作品库 %s 的结构版本是 %d，当前程序需要 %d，定版之前的库不迁移。"+
		"把它连同同名的 -wal、-shm 文件与 .artifacts 目录（如有）改名备份，再重新启动即可新建空库",
		path, version, schemaVersion)
}

func (s *Store) ensureSchema(ctx context.Context, path string) error {
	var current int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	switch {
	case current == schemaVersion:
		return nil
	case current == 0:
		return s.inTx(ctx, 0, func(tx *sql.Tx) error {
			for _, statement := range schema {
				if _, err := tx.ExecContext(ctx, statement); err != nil {
					return fmt.Errorf("apply schema: %w", err)
				}
			}
			return nil
		})
	case current >= frozenSchemaVersion && current < schemaVersion:
		return s.migrate(ctx, path, current)
	default:
		return unsupportedSchema(path, current)
	}
}

// migrate 把定版之后的旧库升到当前版本（D93）：先 VACUUM INTO 备份一份（已有同名备份就沿用，
// 不自动删除），再在一个事务里逐版升级；失败时原库不变。
func (s *Store) migrate(ctx context.Context, path string, from int) error {
	backup := backupPath(path, from)
	if _, err := os.Stat(backup); errors.Is(err, fs.ErrNotExist) {
		if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", backup); err != nil {
			return fmt.Errorf("back up database before migrating: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("check database backup: %w", err)
	}
	return s.inTx(ctx, from, func(tx *sql.Tx) error {
		for version := from; version < schemaVersion; version++ {
			if err := migrations[version](ctx, tx); err != nil {
				return fmt.Errorf("migrate schema v%d to v%d: %w", version, version+1, err)
			}
		}
		_, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", schemaVersion))
		return err
	})
}

// inTx 在写事务里执行一次结构变更：事务开始即取写锁，版本已被别的进程改过就什么也不做。
func (s *Store) inTx(ctx context.Context, expected int, apply func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema setup: %w", err)
	}
	defer tx.Rollback()
	var current int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if current != expected {
		return nil
	}
	if err := apply(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema setup: %w", err)
	}
	return nil
}

func backupPath(path string, version int) string {
	return fmt.Sprintf("%s.v%d.bak", path, version)
}

var schema = []string{
	`CREATE TABLE authority_streams (
		target_kind TEXT NOT NULL,
		target_id TEXT NOT NULL,
		target_scope TEXT NOT NULL DEFAULT '',
		current_revision INTEGER NOT NULL DEFAULT 0 CHECK (current_revision >= 0),
		PRIMARY KEY (target_kind, target_id, target_scope)
	) STRICT`,
	`CREATE TABLE change_sets (
		id TEXT PRIMARY KEY,
		content_digest TEXT NOT NULL,
		target_kind TEXT NOT NULL,
		target_id TEXT NOT NULL,
		target_scope TEXT NOT NULL DEFAULT '',
		base_revision INTEGER NOT NULL CHECK (base_revision >= 0),
		new_revision INTEGER NOT NULL CHECK (new_revision > 0),
		author_kind TEXT NOT NULL,
		author_id TEXT NOT NULL,
		reason TEXT NOT NULL,
		source TEXT NOT NULL DEFAULT '',
		structural_impact BLOB,
		semantic_impact BLOB,
		compliance_impact BLOB,
		approval_state TEXT NOT NULL,
		decision_author_kind TEXT,
		decision_author_id TEXT,
		decided_at_unix_ms INTEGER,
		operation_id TEXT,
		created_at_unix_ms INTEGER NOT NULL,
		UNIQUE (target_kind, target_id, target_scope, new_revision),
		FOREIGN KEY (target_kind, target_id, target_scope)
			REFERENCES authority_streams (target_kind, target_id, target_scope)
	) STRICT`,
	`CREATE INDEX change_sets_by_operation ON change_sets (operation_id)`,
	`CREATE TABLE document_versions (
		target_kind TEXT NOT NULL,
		target_id TEXT NOT NULL,
		target_scope TEXT NOT NULL DEFAULT '',
		document_kind TEXT NOT NULL,
		document_id TEXT NOT NULL,
		revision INTEGER NOT NULL CHECK (revision > 0),
		operation TEXT NOT NULL CHECK (operation IN ('put', 'delete')),
		content BLOB,
		change_set_id TEXT NOT NULL,
		PRIMARY KEY (target_kind, target_id, target_scope, document_kind, document_id, revision),
		FOREIGN KEY (change_set_id) REFERENCES change_sets (id)
	) STRICT`,
	`CREATE INDEX document_versions_at_revision
		ON document_versions (target_kind, target_id, target_scope, revision, document_kind, document_id)`,
	`CREATE TABLE proposals (
		id TEXT PRIMARY KEY,
		content_digest TEXT NOT NULL,
		payload BLOB NOT NULL,
		state TEXT NOT NULL CHECK (state IN ('pending', 'approved', 'rejected')),
		target_kind TEXT NOT NULL,
		target_id TEXT NOT NULL,
		target_scope TEXT NOT NULL DEFAULT '',
		base_revision INTEGER NOT NULL CHECK (base_revision >= 0),
		operation_id TEXT,
		created_at_unix_ms INTEGER NOT NULL,
		updated_at_unix_ms INTEGER NOT NULL
	) STRICT`,
	`CREATE INDEX proposals_by_authority
		ON proposals (target_kind, target_id, target_scope, state, created_at_unix_ms, id)`,
	`CREATE UNIQUE INDEX proposals_by_operation
		ON proposals (operation_id) WHERE operation_id IS NOT NULL`,
	`CREATE TABLE operations (
		id TEXT PRIMARY KEY,
		content_digest TEXT NOT NULL,
		kind TEXT NOT NULL,
		target_kind TEXT NOT NULL,
		target_id TEXT NOT NULL,
		target_scope TEXT NOT NULL DEFAULT '',
		priority INTEGER NOT NULL,
		state TEXT NOT NULL,
		attempt INTEGER NOT NULL DEFAULT 0 CHECK (attempt >= 0),
		execution_snapshot BLOB NOT NULL,
		input BLOB NOT NULL,
		error TEXT NOT NULL DEFAULT '',
		failure_code TEXT NOT NULL DEFAULT '',
		executor TEXT NOT NULL,
		lease_owner TEXT,
		lease_until_unix_ms INTEGER,
		run_id TEXT NOT NULL DEFAULT '',
		run_policy_version INTEGER NOT NULL DEFAULT 0,
		created_at_unix_ms INTEGER NOT NULL,
		updated_at_unix_ms INTEGER NOT NULL
	) STRICT`,
	`CREATE INDEX operations_queue
		ON operations (state, priority DESC, created_at_unix_ms, id)`,
	`CREATE INDEX operations_queue_by_executor
		ON operations (state, executor, priority DESC, created_at_unix_ms, id)`,
	`CREATE INDEX operations_by_run ON operations (run_id) WHERE run_id != ''`,
	`CREATE INDEX operations_by_target ON operations (target_kind, target_id)`,
	`CREATE TABLE operation_dependencies (
		operation_id TEXT NOT NULL,
		dependency_id TEXT NOT NULL,
		PRIMARY KEY (operation_id, dependency_id),
		CHECK (operation_id <> dependency_id),
		FOREIGN KEY (operation_id) REFERENCES operations (id),
		FOREIGN KEY (dependency_id) REFERENCES operations (id)
	) STRICT`,
	`CREATE INDEX operation_dependencies_reverse
		ON operation_dependencies (dependency_id, operation_id)`,
	`CREATE TABLE operation_artifacts (
		operation_id TEXT NOT NULL,
		artifact_key TEXT NOT NULL,
		version INTEGER NOT NULL CHECK (version > 0),
		media_type TEXT NOT NULL,
		content BLOB NOT NULL,
		content_digest TEXT NOT NULL,
		updated_at_unix_ms INTEGER NOT NULL,
		PRIMARY KEY (operation_id, artifact_key),
		FOREIGN KEY (operation_id) REFERENCES operations (id)
	) STRICT`,
	// 执行尝试摘要（D72）：领取时建立，任务离开 running 时同一事务收尾；与任务同寿。
	// 失败预算、用量、实际模型与工具报错只读这张表，不解析对话记录。
	`CREATE TABLE operation_attempts (
		operation_id TEXT NOT NULL,
		attempt INTEGER NOT NULL CHECK (attempt > 0),
		worker TEXT NOT NULL,
		agent_role TEXT NOT NULL DEFAULT '',
		agent_provider TEXT NOT NULL DEFAULT '',
		agent_model TEXT NOT NULL DEFAULT '',
		agent_thinking TEXT NOT NULL DEFAULT '',
		agent_digest TEXT NOT NULL DEFAULT '',
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cache_read_tokens INTEGER NOT NULL DEFAULT 0,
		cost REAL NOT NULL DEFAULT 0,
		tool_errors INTEGER NOT NULL DEFAULT 0,
		outcome TEXT NOT NULL DEFAULT '',
		error TEXT NOT NULL DEFAULT '',
		failure_code TEXT NOT NULL DEFAULT '',
		lease_expired INTEGER NOT NULL DEFAULT 0 CHECK (lease_expired IN (0, 1)),
		started_at_unix_ms INTEGER NOT NULL,
		active_at_unix_ms INTEGER NOT NULL,
		PRIMARY KEY (operation_id, attempt),
		FOREIGN KEY (operation_id) REFERENCES operations (id)
	) STRICT`,
	checkUsageSchema,
	// 对话记录（D72）：续跑恢复与诊断的原始材料，任务不会再执行后可回收。
	`CREATE TABLE operation_transcripts (
		operation_id TEXT NOT NULL,
		sequence INTEGER NOT NULL CHECK (sequence > 0),
		attempt INTEGER NOT NULL,
		kind TEXT NOT NULL CHECK (kind IN ('message', 'judgment')),
		payload BLOB NOT NULL,
		created_at_unix_ms INTEGER NOT NULL,
		PRIMARY KEY (operation_id, sequence),
		FOREIGN KEY (operation_id, attempt) REFERENCES operation_attempts (operation_id, attempt)
	) STRICT`,
	// 工件元数据（D47）：内容按摘要寻址落在对象目录，行只记归属与身份。
	`CREATE TABLE artifacts (
		id TEXT PRIMARY KEY,
		project_id TEXT NOT NULL,
		content_digest TEXT NOT NULL,
		media_type TEXT NOT NULL,
		size INTEGER NOT NULL CHECK (size >= 0),
		basis BLOB NOT NULL,
		operation_id TEXT NOT NULL,
		attempt INTEGER NOT NULL CHECK (attempt > 0),
		created_at_unix_ms INTEGER NOT NULL,
		FOREIGN KEY (operation_id) REFERENCES operations (id)
	) STRICT`,
	`CREATE INDEX artifacts_by_project ON artifacts (project_id, id)`,
	`CREATE INDEX artifacts_by_digest ON artifacts (content_digest)`,
	// 发布 pin 跨进程保护已落盘、尚未提交元数据的对象。与 GC 共用 SQLite 写锁。
	`CREATE TABLE artifact_publications (
		operation_id TEXT NOT NULL,
		attempt INTEGER NOT NULL CHECK (attempt > 0),
		content_digest TEXT NOT NULL,
		created_at_unix_ms INTEGER NOT NULL,
		PRIMARY KEY (operation_id, attempt, content_digest)
	) STRICT`,
	`CREATE TABLE execution_profiles (
		digest TEXT PRIMARY KEY,
		project_id TEXT NOT NULL,
		worker_profile TEXT NOT NULL,
		core_protocol_version TEXT NOT NULL,
		prompt_digest TEXT NOT NULL,
		tool_schema_digest TEXT NOT NULL,
		stable_prefix TEXT NOT NULL,
		dynamic_tail TEXT NOT NULL,
		tools BLOB NOT NULL,
		sources BLOB NOT NULL,
		created_at_unix_ms INTEGER NOT NULL
	) STRICT`,
	`CREATE INDEX execution_profiles_by_project
		ON execution_profiles (project_id, worker_profile, created_at_unix_ms, digest)`,
	`CREATE TABLE preference_candidates (
		profile_id TEXT NOT NULL,
		profile_scope TEXT NOT NULL,
		candidate_id TEXT NOT NULL,
		payload BLOB NOT NULL,
		content_digest TEXT NOT NULL,
		state TEXT NOT NULL CHECK (state IN ('pending', 'confirmed')),
		created_at_unix_ms INTEGER NOT NULL,
		confirmed_at_unix_ms INTEGER,
		PRIMARY KEY (profile_id, profile_scope, candidate_id)
	) STRICT`,
	`CREATE INDEX preference_candidates_pending
		ON preference_candidates (profile_id, profile_scope, state, created_at_unix_ms, candidate_id)`,
	`CREATE TABLE derived_documents (
		project_id TEXT NOT NULL,
		revision INTEGER NOT NULL CHECK (revision > 0),
		kind TEXT NOT NULL,
		cache_key TEXT NOT NULL,
		content BLOB NOT NULL,
		content_digest TEXT NOT NULL,
		created_at_unix_ms INTEGER NOT NULL,
		PRIMARY KEY (project_id, revision, kind, cache_key)
	) STRICT`,
	// 证据类派生文档跨 Revision 检索（D48）：有效性按基线判定，不按 Revision 键。
	`CREATE INDEX derived_documents_by_kind
		ON derived_documents (project_id, kind, created_at_unix_ms)`,
	// CreationRun（§6.3）：goal 与 strategy 是版本化运行策略，preset 只追溯启动边界。
	`CREATE TABLE creation_runs (
		id TEXT PRIMARY KEY,
		content_digest TEXT NOT NULL,
		project_id TEXT NOT NULL,
		goal BLOB NOT NULL,
		strategy BLOB NOT NULL,
		preset BLOB NOT NULL,
		state TEXT NOT NULL CHECK (state IN ('running', 'waiting_user', 'paused', 'completed', 'failed', 'cancelled')),
		state_reason TEXT NOT NULL DEFAULT '',
		completed_revision INTEGER NOT NULL DEFAULT 0 CHECK (completed_revision >= 0),
		-- 运行停下等待其审批的任务（D64），只在等待与暂停时存在。
		waiting_operation_id TEXT NOT NULL DEFAULT ''
			CHECK (waiting_operation_id = '' OR state IN ('waiting_user', 'paused')),
		created_at_unix_ms INTEGER NOT NULL,
		updated_at_unix_ms INTEGER NOT NULL
	) STRICT`,
	// 每个 Project 同时最多一个非终态 CreationRun，由存储层唯一索引保证（§6.3）。
	`CREATE UNIQUE INDEX creation_runs_single_active
		ON creation_runs (project_id) WHERE state IN ('running', 'waiting_user', 'paused')`,
	`CREATE INDEX creation_runs_by_project
		ON creation_runs (project_id, created_at_unix_ms, id)`,
	// Run 事件（§6.3）：目标与运行策略的每次修改都是版本化事件，
	// Operation 创建时绑定当时的策略版本（policy_version = 最近策略事件序号）。
	`CREATE TABLE creation_run_events (
		run_id TEXT NOT NULL,
		sequence INTEGER NOT NULL CHECK (sequence > 0),
		kind TEXT NOT NULL CHECK (kind IN ('created', 'goal_updated', 'strategy_updated', 'operation_created')),
		payload BLOB NOT NULL,
		created_at_unix_ms INTEGER NOT NULL,
		PRIMARY KEY (run_id, sequence),
		FOREIGN KEY (run_id) REFERENCES creation_runs (id)
	) STRICT`,
	// 主编对话（D74）：每本书一条只追加的记录，交互状态而非权威。用量随消息落盘，团队栏
	// 按书汇总；carried 只在压缩摘要上非零，是会话从摘要前带过来的消息条数。
	`CREATE TABLE conversation_messages (
		project_id TEXT NOT NULL,
		sequence INTEGER NOT NULL CHECK (sequence > 0),
		payload BLOB NOT NULL,
		carried INTEGER NOT NULL DEFAULT 0 CHECK (carried >= 0),
		model TEXT NOT NULL DEFAULT '',
		input_tokens INTEGER NOT NULL DEFAULT 0,
		output_tokens INTEGER NOT NULL DEFAULT 0,
		cache_read_tokens INTEGER NOT NULL DEFAULT 0,
		cost REAL NOT NULL DEFAULT 0,
		created_at_unix_ms INTEGER NOT NULL,
		PRIMARY KEY (project_id, sequence)
	) STRICT`,
	fmt.Sprintf("PRAGMA user_version = %d", schemaVersion),
}
