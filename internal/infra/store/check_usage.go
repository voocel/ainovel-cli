package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// 一次尝试内编辑绑定固定。独立核对是尝试总量的子集，回收原始记录后仍可查询。
const checkUsageSchema = `CREATE TABLE IF NOT EXISTS operation_check_usage (
	operation_id TEXT NOT NULL,
	attempt INTEGER NOT NULL,
	model TEXT NOT NULL,
	input_tokens INTEGER NOT NULL,
	output_tokens INTEGER NOT NULL,
	cache_read_tokens INTEGER NOT NULL,
	cost REAL NOT NULL,
	PRIMARY KEY (operation_id, attempt),
	FOREIGN KEY (operation_id, attempt) REFERENCES operation_attempts (operation_id, attempt) ON DELETE CASCADE
) STRICT`

func recordCheckUsage(ctx context.Context, tx *sql.Tx, entry model.TranscriptEntry, spent model.Usage) error {
	var header struct {
		Provider string            `json:"provider"`
		Model    string            `json:"model"`
		Checks   []json.RawMessage `json:"checks"`
	}
	if err := json.Unmarshal(entry.Payload, &header); err != nil {
		return fmt.Errorf("decode judgment accounting: %w", err)
	}
	if len(header.Checks) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO operation_check_usage
			(operation_id, attempt, model, input_tokens, output_tokens, cache_read_tokens, cost)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (operation_id, attempt) DO UPDATE SET
			input_tokens = input_tokens + excluded.input_tokens,
			output_tokens = output_tokens + excluded.output_tokens,
			cache_read_tokens = cache_read_tokens + excluded.cache_read_tokens,
			cost = cost + excluded.cost`,
		entry.OperationID, entry.Attempt, header.Provider+"/"+header.Model,
		spent.Input, spent.Output, spent.CacheRead, spent.Cost)
	return err
}

// 旧记录有逐次用量时才能拆分。已回收或没有用量明细的记录保留原有归属。
func migrateV12(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, checkUsageSchema); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `
		WITH checks AS (
			SELECT operation_id, attempt, CAST(payload AS TEXT) AS data
			FROM operation_transcripts WHERE kind = 'judgment'
		)
		INSERT INTO operation_check_usage
			(operation_id, attempt, model, input_tokens, output_tokens, cache_read_tokens, cost)
		SELECT operation_id, attempt, json_extract(data, '$.provider') || '/' || json_extract(data, '$.model'),
			SUM(json_extract(data, '$.usage.input')), SUM(json_extract(data, '$.usage.output')),
			SUM(json_extract(data, '$.usage.cache_read')), TOTAL(json_extract(data, '$.usage.cost'))
		FROM checks
		WHERE json_array_length(data, '$.checks') > 0 AND json_type(data, '$.usage') = 'object'
		GROUP BY operation_id, attempt`)
	return err
}
