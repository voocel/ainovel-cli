package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// ProjectSummary reads only the intent, whether the plan is closed by a finale arc
// (D98) and the live planned and written chapter counts. Manuscript bodies never leave SQLite when
// listing the library. Writing means some task of the book holds an unexpired lease
// right now, possibly in another process.
type ProjectSummary struct {
	ID      string
	Intent  json.RawMessage
	Closed  bool
	Planned int
	Written int
	Writing bool
}

// liveCount 统计作品当前 Revision 上仍存在的某类文档（最新版本为 put），filter 追加内容条件。
func liveCount(filter string) string {
	return `(SELECT COUNT(*) FROM document_versions d
   WHERE d.target_kind=a.target_kind AND d.target_id=a.target_id AND d.target_scope=''
    AND d.document_kind=? AND d.operation='put' AND d.revision<=a.current_revision` + filter + `
    AND NOT EXISTS (SELECT 1 FROM document_versions newer
     WHERE newer.target_kind=d.target_kind AND newer.target_id=d.target_id AND newer.target_scope=d.target_scope
      AND newer.document_kind=d.document_kind AND newer.document_id=d.document_id
      AND newer.revision>d.revision AND newer.revision<=a.current_revision))`
}

func (s *Store) ListProjectSummaries(ctx context.Context, now time.Time) ([]ProjectSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
 SELECT a.target_id,
  (SELECT d.content FROM document_versions d
   WHERE d.target_kind=a.target_kind AND d.target_id=a.target_id AND d.target_scope=''
    AND d.document_kind=? AND d.document_id=? AND d.revision<=a.current_revision
   ORDER BY d.revision DESC LIMIT 1),
  `+liveCount(`
    AND json_extract(CAST(d.content AS TEXT),'$.finale')=1`)+`>0,
  `+liveCount(`
    AND json_extract(CAST(d.content AS TEXT),'$.kind')=?`)+`,
  `+liveCount("")+`,
  EXISTS (SELECT 1 FROM operations o
   WHERE o.target_kind=a.target_kind AND o.target_id=a.target_id AND o.state=? AND o.lease_until_unix_ms>?)
 FROM authority_streams a
 WHERE a.target_kind=? AND a.target_scope='' AND a.current_revision>0
 ORDER BY a.target_id`,
		model.DocumentIntent, model.SingletonDocumentID, model.DocumentPlan,
		model.DocumentPlan, model.PlanChapter, model.DocumentManuscript, model.OperationRunning, now.UnixMilli(), model.AuthorityProject)
	if err != nil {
		return nil, fmt.Errorf("list project summaries: %w", err)
	}
	defer rows.Close()
	var result []ProjectSummary
	for rows.Next() {
		var summary ProjectSummary
		if err := rows.Scan(&summary.ID, &summary.Intent, &summary.Closed, &summary.Planned, &summary.Written, &summary.Writing); err != nil {
			return nil, fmt.Errorf("scan project summary: %w", err)
		}
		result = append(result, summary)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate project summaries: %w", err)
	}
	return result, nil
}

type PackSummary struct {
	Category    string         `json:"category,omitempty"`
	Description string         `json:"description,omitempty"`
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Version     string         `json:"version"`
	Revision    model.Revision `json:"revision"`
}

func (s *Store) ListPackSummaries(ctx context.Context) ([]PackSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
 SELECT a.target_id, json_extract(CAST(d.content AS TEXT),'$.name'),
  json_extract(CAST(d.content AS TEXT),'$.version'), a.current_revision,
  coalesce(json_extract(CAST(d.content AS TEXT),'$.category'),''),
  coalesce(json_extract(CAST(d.content AS TEXT),'$.description'),'')
 FROM authority_streams a JOIN document_versions d
 ON d.target_kind=a.target_kind AND d.target_id=a.target_id AND d.target_scope=a.target_scope
 AND d.document_kind=? AND d.document_id=a.target_id AND d.revision=a.current_revision
 WHERE a.target_kind=? AND d.operation=? ORDER BY a.target_id`, model.DocumentPack, model.AuthorityPack, model.PatchPut)
	if err != nil {
		return nil, fmt.Errorf("list installed packs: %w", err)
	}
	defer rows.Close()
	result := []PackSummary{}
	for rows.Next() {
		var p PackSummary
		if err := rows.Scan(&p.ID, &p.Name, &p.Version, &p.Revision, &p.Category, &p.Description); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

// PurgePack 仅清理已卸载且没有历史引用的包。检查与清理共用同一个事务。
func (s *Store) PurgePack(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var op model.PatchOperation
	err = tx.QueryRowContext(ctx, `SELECT operation FROM document_versions WHERE target_kind=? AND target_id=? ORDER BY revision DESC LIMIT 1`, model.AuthorityPack, id).Scan(&op)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ErrNotFound
	}
	if err != nil {
		return err
	}
	if op != model.PatchDelete {
		return fmt.Errorf("请先卸载 %s: %w", id, model.ErrStateConflict)
	}
	var project string
	err = tx.QueryRowContext(ctx, `
 SELECT d.target_id FROM document_versions d, json_each(CAST(d.content AS TEXT),'$.packs') p
 WHERE d.target_kind=? AND d.document_kind=? AND d.operation='put' AND json_extract(p.value,'$.id')=?
 UNION ALL
 SELECT e.project_id FROM execution_profiles e,json_each(CAST(e.sources AS TEXT)) p
 WHERE json_extract(p.value,'$.layer')='pack_defaults'
 AND instr(json_extract(p.value,'$.id'),?||'@')=1 LIMIT 1`, model.AuthorityProject, model.DocumentAssets, id, id).Scan(&project)
	if err == nil {
		return fmt.Errorf("作品 %s 的历史仍引用 %s，保留固定修订版: %w", project, id, model.ErrStateConflict)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	for _, query := range []string{
		`DELETE FROM proposals WHERE target_kind=? AND target_id=?`,
		`DELETE FROM document_versions WHERE target_kind=? AND target_id=?`,
		`DELETE FROM change_sets WHERE target_kind=? AND target_id=?`,
		`DELETE FROM authority_streams WHERE target_kind=? AND target_id=?`,
	} {
		if _, err := tx.ExecContext(ctx, query, model.AuthorityPack, id); err != nil {
			return fmt.Errorf("purge pack %q: %w", id, err)
		}
	}
	return tx.Commit()
}
