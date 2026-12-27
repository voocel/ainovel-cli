package tui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/voocel/ainovel-cli/internal/app/resource"
)

func (m model) comparePacks() (tea.Model, tea.Cmd) {
	p := m.packs
	cmd := resource.ComparePackCommand{Task: strings.TrimSpace(p.input.Value()), Base: p.base, Candidate: p.selected}
	if cmd.Task == "" {
		p.notice = "请输入试写题目"
		return m, nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	p.busy, p.cancelTrial = true, cancel
	return m, func() tea.Msg {
		defer cancel()
		result, err := m.api.Resources.ComparePacks(ctx, cmd)
		if errors.Is(err, context.Canceled) {
			return packPanelMsg{err: errors.New("已取消试写")}
		}
		if err != nil {
			return packPanelMsg{err: err}
		}
		return packPanelMsg{detail: comparisonText(result)}
	}
}

func comparisonText(result resource.PackComparison) string {
	lines := []string{"同题试写    /    " + result.Base.Provider + " · " + result.Base.Model, result.Task, "", "两组共用 B 组的检查项。格式检查不评价文学质量。"}
	for i, trial := range []resource.PackTrial{result.Base, result.Candidate} {
		lines = append(lines, "", fmt.Sprintf("%c 组    %s    ·    %d 字符", 'A'+i, packOrder(trial.Packs), trial.Runes))
		if len(trial.Evals) == 0 {
			lines = append(lines, "候选组合未提供检查项")
		}
		for _, id := range slices.Sorted(maps.Keys(trial.Evals)) {
			for _, suite := range trial.Evals[id].Suites {
				var checks []string
				for _, check := range suite.Checks {
					status := "通过"
					if !check.Passed {
						status = "未通过"
					}
					checks = append(checks, check.ID+" "+status)
				}
				lines = append(lines, id+" / "+suite.ID+"    "+strings.Join(checks, "    "))
			}
		}
		lines = append(lines, "", trial.Text)
	}
	return ansi.Strip(strings.Join(lines, "\n"))
}
