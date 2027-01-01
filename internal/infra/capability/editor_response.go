package capability

import (
	"fmt"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// 基线只写入本地核对记录，不加入编辑请求或反馈回执。重试时从记录恢复。
func (c *submissionCheck) attachAdvice(j *model.SemanticJudgment, advice model.EditorAdvice, m checkMaterial) {
	j.Advice = &advice
	if len(advice.Findings) > 0 {
		c.lastBase = m.responseText()
		j.FeedbackBase = c.lastBase
	}
}

// 每个角色只能用自己实际提交的内容举证。事实申报和提交说明均不能替代正文。
func (m checkMaterial) responseText() string {
	if m.Chapter > 0 {
		return m.After
	}
	var parts []string
	for _, p := range m.Plans {
		parts = append(parts, p.Title, p.Summary, p.Turn)
	}
	for _, f := range m.ReviewFindings {
		parts = append(parts, f.Note)
	}
	for _, c := range m.reviewChecks {
		parts = append(parts, c.Note)
	}
	return strings.Join(parts, "\n")
}

func (c *submissionCheck) validateResponses(m checkMaterial, responses []model.EditorResponse) error {
	if len(responses) != len(c.feedback) {
		return fmt.Errorf("editor_responses 应按最近一次 editor_feedback 的 findings 顺序填写 %d 条，收到 %d 条。修改后摘录 new_quote 或 removed_quote，保留时写 keep_reason: %w", len(c.feedback), len(responses), model.ErrInvalid)
	}
	if len(responses) == 0 {
		return nil
	}
	current := m.responseText()
	for i, response := range responses {
		if err := verifyResponse(c.bases[i], current, response); err != nil {
			return fmt.Errorf("第 %d 条反馈（%s）%w", i+1, c.feedback[i].Check, err)
		}
	}
	return nil
}

func verifyResponse(before, after string, r model.EditorResponse) error {
	fields := 0
	for _, s := range []string{r.KeepReason, r.NewQuote, r.RemovedQuote} {
		if s != "" {
			if strings.TrimSpace(s) == "" {
				return fmt.Errorf("反馈依据不能为空白: %w", model.ErrInvalid)
			}
			fields++
		}
	}
	if fields != 1 {
		return fmt.Errorf("只填 new_quote、removed_quote、keep_reason 其中一项: %w", model.ErrInvalid)
	}
	if r.KeepReason != "" {
		return nil
	}
	if before == after {
		return fmt.Errorf("反馈后提交内容未变。请先实际修改，或用 keep_reason 解释为何保留: %w", model.ErrInvalid)
	}
	if r.NewQuote != "" && (!strings.Contains(after, r.NewQuote) || strings.Contains(before, r.NewQuote)) {
		return fmt.Errorf("new_quote 必须是改后才出现的连续原文，请核对实际改动: %w", model.ErrInvalid)
	}
	if r.RemovedQuote != "" && (!strings.Contains(before, r.RemovedQuote) || strings.Contains(after, r.RemovedQuote)) {
		return fmt.Errorf("removed_quote 必须是修改前存在且已删除的连续原文: %w", model.ErrInvalid)
	}
	return nil
}
