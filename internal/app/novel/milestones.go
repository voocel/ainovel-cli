package novel

import (
	"fmt"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/domain/narrative"
)

// 时序与用户原话共享一份来源。每个明确列举的问题单独核验，不能用一个答案代替整组。
func milestoneRequirements(premise string, final int) []requirement {
	var list []requirement
	for _, m := range narrative.Milestones(premise, final) {
		if m.Chapter == 0 {
			continue // 尚未确定终章
		}
		targets := m.Targets
		if len(targets) == 0 {
			targets = []string{""}
		}
		for _, target := range targets {
			text := m.Text
			if target != "" {
				text = "只核对「" + target + "」。用户原话：" + text
			}
			key := fmt.Sprintf("%s/%d/%s", m.When, m.Chapter, text)
			r := requirement{
				Requirement: model.Requirement{ID: intentRequirementID("timing", len(list), key), Text: text},
				scope:       fmt.Sprintf("第 %d 章", m.Chapter), covers: m.Covers, end: m.Chapter,
			}
			switch m.When {
			case narrative.BeforeChapter:
				r.universal = true
				r.scope = fmt.Sprintf("第 1 至 %d 章", m.Chapter)
				r.instruction = "只判本窗口是否提前发生。未发生填 satisfied，发生则在最早出错的章挂 blocking。"
				if strings.Contains(m.Text, "知道") || strings.Contains(m.Text, "知情") {
					r.instruction += "核对交接、阅读、对话和转述。若禁止知道某件证据，看到证据本身就算获知，无需理解全部内容或相信。"
				}
			case narrative.ByChapter:
				r.scope = fmt.Sprintf("最迟第 %d 章", m.Chapter)
				r.instruction = "检查是否已完成。未到期限且未完成可填 pending。"
				r.RequireQuote = true
			default:
				r.answer = true
				r.instruction = "只判指定章是否真正兑现。查验此前是否已发生同一转折，重复叙述、猜测或未来打算不能代替兑现。"
			}
			list = append(list, r)
		}
	}
	return list
}
