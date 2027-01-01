package workbench

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// LibraryEntry 的 Target 是全书章数：用户固定，或 AI 收官后的蓝图章数；0 表示结局未到（D98）。
// Writing 表示此刻确有任务在执行（租约未过期，可能在另一个进程）：运行标着进行中却没有
// 人在写，是上次没停就退出了，打开作品才接着写。
type LibraryEntry struct {
	ID, Premise     string
	Written, Target int
	State           model.CreationRunState
	Writing         bool
	UpdatedAt       time.Time
}

func (s *Query) Library(ctx context.Context) ([]LibraryEntry, error) {
	summaries, err := s.store.ListProjectSummaries(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	entries := make([]LibraryEntry, 0, len(summaries))
	for _, summary := range summaries {
		var intent model.Intent
		if err := json.Unmarshal(summary.Intent, &intent); err != nil {
			return nil, fmt.Errorf("read library intent %s: %w", summary.ID, err)
		}
		entry := LibraryEntry{ID: summary.ID, Premise: intent.Premise, Written: summary.Written, Writing: summary.Writing}
		if summary.Closed {
			entry.Target = summary.Planned
		}
		run, hasRun, err := s.runs.LatestCreationRun(ctx, summary.ID)
		if err != nil {
			return nil, err
		}
		if hasRun {
			entry.State, entry.UpdatedAt = run.State, run.UpdatedAt
			if run.Goal.Kind == model.GoalNovel {
				goal, err := model.DecodeNovelGoal(run.Goal)
				if err != nil {
					return nil, err
				}
				if goal.TargetChapters > 0 {
					entry.Target = goal.TargetChapters
				}
			}
		}
		entries = append(entries, entry)
	}
	slices.SortStableFunc(entries, func(a, b LibraryEntry) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return entries, nil
}
