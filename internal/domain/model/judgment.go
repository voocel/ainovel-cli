package model

import (
	"fmt"
	"strings"
)

// SemanticJudgment 记录合规判断和独立校读。只有 Checks 中的检查实际请求了编辑模型。
type SemanticJudgment struct {
	Responses    []EditorResponse          `json:"editor_responses,omitempty"`
	CheckDigest  string                    `json:"check_digest,omitempty"`
	Usage        Usage                     `json:"usage,omitzero"`
	Stage        string                    `json:"stage,omitempty"`
	Checks       []CheckSource             `json:"checks,omitempty"`
	Advice       *EditorAdvice             `json:"advice,omitempty"`
	Skipped      []CheckSource             `json:"skipped,omitempty"`
	Reused       []CheckSource             `json:"reused,omitempty"`
	Provider     string                    `json:"provider,omitempty"`
	Model        string                    `json:"model,omitempty"`
	Report       *SemanticComplianceReport `json:"report,omitempty"`
	Error        string                    `json:"error,omitempty"`
	FeedbackBase string                    `json:"feedback_base,omitempty"`
}

type CheckSource struct {
	Name     string   `json:"name,omitempty"`
	Matched  []int    `json:"matched_chapters,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	Key      string   `json:"check"`
	Version  string   `json:"version"`
	Revision Revision `json:"revision"`
}

type EditorAdvice struct {
	Findings []EditorFinding `json:"findings"`
}

// EditorResponse 与回执中的意见按顺序对应，只记录可复核的修改或保留依据。
type EditorResponse struct {
	NewQuote     string `json:"new_quote,omitempty"`
	RemovedQuote string `json:"removed_quote,omitempty"`
	KeepReason   string `json:"keep_reason,omitempty"`
}

type EditorFinding struct {
	Check   string `json:"check"`
	Chapter int    `json:"chapter"`
	Quote   string `json:"quote"`
	Note    string `json:"note"`
}

func (j SemanticJudgment) CheckSummary() string {
	if len(j.Responses) > 0 {
		kept := 0
		for _, r := range j.Responses {
			if r.KeepReason != "" {
				kept++
			}
		}
		return fmt.Sprintf("反馈处理 · %d 条有修改证据，%d 条说明保留理由", len(j.Responses)-kept, kept)
	}
	var labels []string
	counts := make(map[string]int)
	if j.Advice != nil {
		for _, f := range j.Advice.Findings {
			counts[f.Check]++
		}
	}
	for _, group := range [][]CheckSource{j.Checks, j.Skipped, j.Reused} {
		for _, source := range group {
			label := source.Name
			if label == "" {
				label = source.Key
			}
			if len(source.Matched) > 0 {
				label += fmt.Sprintf("（命中章号 %v）", source.Matched)
			}
			switch {
			case source.Reason != "":
				label += " 跳过 · " + source.Reason
			case j.Error != "":
				label += " 核对失败"
			case counts[source.Key] > 0:
				label += fmt.Sprintf(" %d 条意见", counts[source.Key])
			default:
				label += " 无意见"
			}
			labels = append(labels, label)
		}
	}
	summary := strings.Join(labels, " ｜ ")
	if len(j.Reused) > 0 {
		return "复用记录 · " + summary
	}
	return summary
}
