package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// migrateV11 把 v11 的库升到 v12（D98）：全书章数不再是罗盘里的数字，蓝图只装展开到章的结构。
// 迁移完的历史与新程序写出的一样（D93）：
//   - 卷与故事弧在第一次展开到章之前是打算，不在蓝图里：那时的版本改记为罗盘的走向
//     （roadmap），走向变了的版本都有一版罗盘；从没展开过的卷与故事弧只在走向里；
//   - 罗盘的每个版本去掉收官承诺 final 与篇幅上限 scale_max；
//   - 蓝图已写到收官承诺的书（章数等于 final），最后一个故事弧从末章进入蓝图的那个版本起标为
//     终章弧；承诺还没写到的书回到滚动规划。
//
// 等待裁决的提案不迁移：它们按旧格式拟就，批准时提交边界会退回，由推导器重新派活。
func migrateV11(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx,
		`SELECT target_id FROM authority_streams WHERE target_kind=? AND target_scope='' AND current_revision>0`, model.AuthorityProject)
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}
	var projects []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scan project: %w", err)
		}
		projects = append(projects, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate projects: %w", err)
	}
	for _, id := range projects {
		if err := migrateProjectV11(ctx, tx, id); err != nil {
			return fmt.Errorf("project %s: %w", id, err)
		}
	}
	return nil
}

type versionRow struct {
	id        string
	revision  model.Revision
	put       bool
	content   []byte
	changeSet string
}

// legacyCompassV11 是 v11 罗盘的载荷：v12 的字段之外还有收官承诺与篇幅上限（未知字段解码时丢弃）。
type legacyCompassV11 struct {
	model.Compass
	Final int `json:"final"`
}

func migrateProjectV11(ctx context.Context, tx *sql.Tx, projectID string) error {
	plan, err := loadVersionRows(ctx, tx, projectID, model.DocumentPlan)
	if err != nil {
		return err
	}
	compass, err := loadVersionRows(ctx, tx, projectID, model.DocumentCompass)
	if err != nil {
		return err
	}
	changeSets, err := loadChangeSets(ctx, tx, projectID)
	if err != nil {
		return err
	}
	revisions := slices.Compact(slices.Sorted(func(yield func(model.Revision) bool) {
		for _, row := range slices.Concat(plan, compass) {
			if !yield(row.revision) {
				return
			}
		}
	}))

	// 逐版重放蓝图：记下每个卷与故事弧第一次展开到章的版本、每章进入蓝图的版本、每版的走向。
	live := make(map[string]model.PlanNode)
	history := make(map[string][]versionRow)
	expandedAt := make(map[string]model.Revision)
	plannedAt := make(map[string]model.Revision)
	roadmaps := make(map[model.Revision][]string, len(revisions))
	next := 0
	for _, revision := range revisions {
		for ; next < len(plan) && plan[next].revision == revision; next++ {
			row := plan[next]
			history[row.id] = append(history[row.id], row)
			if !row.put {
				delete(live, row.id)
				continue
			}
			var node model.PlanNode
			if err := json.Unmarshal(row.content, &node); err != nil {
				return fmt.Errorf("decode plan %s@%d: %w", row.id, row.revision, err)
			}
			live[row.id] = node
			if _, ok := plannedAt[row.id]; node.Kind == model.PlanChapter && !ok {
				plannedAt[row.id] = revision
			}
		}
		for id := range expanded(live) {
			if _, ok := expandedAt[id]; !ok {
				expandedAt[id] = revision
			}
		}
		roadmaps[revision] = roadmapOf(live, expandedAt)
	}

	rewritten := make(map[string][]versionRow)
	for id, rows := range history {
		if kind := nodeKind(rows); kind != model.PlanVolume && kind != model.PlanArc {
			continue
		}
		since, ok := expandedAt[id]
		if !ok {
			rewritten[id] = nil
			continue
		}
		if rewritten[id], err = startAt(rows, since, changeSets); err != nil {
			return fmt.Errorf("plan %s: %w", id, err)
		}
	}
	compass, final, err := replayCompass(compass, revisions, roadmaps, changeSets)
	if err != nil {
		return err
	}
	if arc, since, ok := finaleArc(live, expandedAt, final, plannedAt); ok {
		if rewritten[arc], err = markFinale(rewritten[arc], since, changeSets); err != nil {
			return fmt.Errorf("plan %s: %w", arc, err)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(rewritten)) {
		if err := replaceVersionRows(ctx, tx, projectID, model.DocumentPlan, id, rewritten[id]); err != nil {
			return err
		}
	}
	return replaceVersionRows(ctx, tx, projectID, model.DocumentCompass, model.SingletonDocumentID, compass)
}

// expanded 是展开到章的卷与故事弧：故事弧下有章，卷下有展开到章的故事弧。
func expanded(live map[string]model.PlanNode) map[string]bool {
	result := make(map[string]bool)
	for _, node := range live {
		if node.Kind == model.PlanChapter {
			result[node.ParentID] = true
		}
	}
	for _, node := range live {
		if node.Kind == model.PlanArc && result[node.ID] {
			result[node.ParentID] = true
		}
	}
	return result
}

func nodeKind(rows []versionRow) model.PlanNodeKind {
	for _, row := range rows {
		var node model.PlanNode
		if row.put && json.Unmarshal(row.content, &node) == nil {
			return node.Kind
		}
	}
	return ""
}

// startAt 让节点从 since 版起才存在：此前的版本删去，最后的内容挪到 since 版。
func startAt(rows []versionRow, since model.Revision, changeSets map[model.Revision]string) ([]versionRow, error) {
	split := slices.IndexFunc(rows, func(row versionRow) bool { return row.revision >= since })
	if split < 0 {
		split = len(rows)
	}
	before, after := rows[:split], slices.Clone(rows[split:])
	if len(before) == 0 || (len(after) > 0 && after[0].revision == since) {
		return after, nil
	}
	carried := before[len(before)-1]
	if !carried.put {
		return nil, fmt.Errorf("deleted before it was expanded at revision %d", since)
	}
	carried.revision, carried.changeSet = since, changeSets[since]
	if carried.changeSet == "" {
		return nil, fmt.Errorf("no change set at revision %d", since)
	}
	return append([]versionRow{carried}, after...), nil
}

// roadmapOf 把还没展开的卷与故事弧按蓝图先后写成走向：卷在它的故事弧之前，相同的只记一次。
func roadmapOf(live map[string]model.PlanNode, expandedAt map[string]model.Revision) []string {
	plan := slices.Collect(maps.Values(live))
	var roadmap []string
	stage := func(node model.PlanNode) {
		entry := node.Title + "：" + node.Summary
		if _, ok := expandedAt[node.ID]; !ok && !slices.Contains(roadmap, entry) {
			roadmap = append(roadmap, entry)
		}
	}
	for _, volume := range model.PlanNodesInOrder(plan, model.PlanVolume) {
		stage(volume)
		for _, arc := range model.PlanNodesInOrder(plan, model.PlanArc) {
			if arc.ParentID == volume.ID {
				stage(arc)
			}
		}
	}
	return roadmap
}

// replayCompass 逐版重写罗盘：每个版本去掉收官承诺与篇幅上限、带上那一版的走向；走向变了而
// 罗盘没变的版本补一版罗盘。返回当前的收官承诺。没有罗盘的版本无处记走向。
func replayCompass(rows []versionRow, revisions []model.Revision, roadmaps map[model.Revision][]string,
	changeSets map[model.Revision]string) ([]versionRow, int, error) {
	var result []versionRow
	var current *model.Compass
	final, next := 0, 0
	for _, revision := range revisions {
		roadmap := roadmaps[revision]
		var row versionRow
		switch {
		case next < len(rows) && rows[next].revision == revision:
			row = rows[next]
			next++
			if !row.put {
				current, final = nil, 0
				result = append(result, row)
				continue
			}
			var legacy legacyCompassV11
			if err := json.Unmarshal(row.content, &legacy); err != nil {
				return nil, 0, fmt.Errorf("decode compass@%d: %w", revision, err)
			}
			current, final = &legacy.Compass, legacy.Final
		case current == nil || slices.Equal(current.Roadmap, roadmap):
			continue
		default:
			row = versionRow{id: model.SingletonDocumentID, revision: revision, put: true, changeSet: changeSets[revision]}
		}
		current.Roadmap = roadmap
		content, err := json.Marshal(current)
		if err != nil {
			return nil, 0, fmt.Errorf("encode compass@%d: %w", revision, err)
		}
		row.content = content
		result = append(result, row)
	}
	return result, final, nil
}

// finaleArc 是已写到收官承诺的书的终章弧：末章所在的故事弧，它须是最后一个展开的故事弧；
// since 是末章进入蓝图的版本。
func finaleArc(live map[string]model.PlanNode, expandedAt map[string]model.Revision, final int, plannedAt map[string]model.Revision) (string, model.Revision, bool) {
	plan := slices.DeleteFunc(slices.Collect(maps.Values(live)), func(node model.PlanNode) bool {
		_, ok := expandedAt[node.ID]
		return node.Kind != model.PlanChapter && !ok
	})
	chapters, arcs := model.ChapterPlansInOrder(plan), model.PlanNodesInOrder(plan, model.PlanArc)
	if final == 0 || len(chapters) != final || len(arcs) == 0 {
		return "", 0, false
	}
	last := chapters[len(chapters)-1]
	if arcs[len(arcs)-1].ID != last.ParentID {
		return "", 0, false
	}
	return last.ParentID, plannedAt[last.ID], true
}

// markFinale 让故事弧从 since 版起是终章弧：此后的版本都带标记，since 版没有版本时补一个。
func markFinale(rows []versionRow, since model.Revision, changeSets map[model.Revision]string) ([]versionRow, error) {
	split := slices.IndexFunc(rows, func(row versionRow) bool { return row.revision >= since })
	if split < 0 {
		split = len(rows)
	}
	if split > 0 && (split == len(rows) || rows[split].revision != since) {
		carried := rows[split-1]
		carried.revision, carried.changeSet = since, changeSets[since]
		if carried.changeSet == "" {
			return nil, fmt.Errorf("no change set at revision %d", since)
		}
		rows = slices.Insert(slices.Clone(rows), split, carried)
	}
	for i := split; i < len(rows); i++ {
		if !rows[i].put {
			continue
		}
		var node model.PlanNode
		if err := json.Unmarshal(rows[i].content, &node); err != nil {
			return nil, fmt.Errorf("decode arc@%d: %w", rows[i].revision, err)
		}
		node.Finale = true
		content, err := json.Marshal(node)
		if err != nil {
			return nil, fmt.Errorf("encode arc@%d: %w", rows[i].revision, err)
		}
		rows[i].content = content
	}
	return rows, nil
}

func loadVersionRows(ctx context.Context, tx *sql.Tx, projectID string, kind model.DocumentKind) ([]versionRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT document_id, revision, operation, content, change_set_id FROM document_versions
		WHERE target_kind=? AND target_id=? AND target_scope='' AND document_kind=? ORDER BY revision, document_id`,
		model.AuthorityProject, projectID, kind)
	if err != nil {
		return nil, fmt.Errorf("load %s versions: %w", kind, err)
	}
	defer rows.Close()
	var result []versionRow
	for rows.Next() {
		var row versionRow
		var operation string
		if err := rows.Scan(&row.id, &row.revision, &operation, &row.content, &row.changeSet); err != nil {
			return nil, fmt.Errorf("scan %s version: %w", kind, err)
		}
		row.put = operation == string(model.PatchPut)
		result = append(result, row)
	}
	return result, rows.Err()
}

func loadChangeSets(ctx context.Context, tx *sql.Tx, projectID string) (map[model.Revision]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT new_revision, id FROM change_sets WHERE target_kind=? AND target_id=? AND target_scope=''`,
		model.AuthorityProject, projectID)
	if err != nil {
		return nil, fmt.Errorf("load change sets: %w", err)
	}
	defer rows.Close()
	result := make(map[model.Revision]string)
	for rows.Next() {
		var revision model.Revision
		var id string
		if err := rows.Scan(&revision, &id); err != nil {
			return nil, fmt.Errorf("scan change set: %w", err)
		}
		result[revision] = id
	}
	return result, rows.Err()
}

func replaceVersionRows(ctx context.Context, tx *sql.Tx, projectID string, kind model.DocumentKind, documentID string, rows []versionRow) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM document_versions
		WHERE target_kind=? AND target_id=? AND target_scope='' AND document_kind=? AND document_id=?`,
		model.AuthorityProject, projectID, kind, documentID); err != nil {
		return fmt.Errorf("clear %s %s: %w", kind, documentID, err)
	}
	for _, row := range rows {
		operation := model.PatchDelete
		if row.put {
			operation = model.PatchPut
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO document_versions (
				target_kind, target_id, target_scope, document_kind, document_id, revision, operation, content, change_set_id
			) VALUES (?, ?, '', ?, ?, ?, ?, ?, ?)`,
			model.AuthorityProject, projectID, kind, documentID, row.revision, operation, row.content, row.changeSet); err != nil {
			return fmt.Errorf("write %s %s@%d: %w", kind, documentID, row.revision, err)
		}
	}
	return nil
}
