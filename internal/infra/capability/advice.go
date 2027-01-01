package capability

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
	"github.com/voocel/ainovel-cli/internal/infra/llm"
	"github.com/voocel/ainovel-cli/internal/infra/llm/models"
)

type RepairCase struct {
	Chapter      int      `json:"chapter"`
	Title        string   `json:"title"`
	Summary      string   `json:"summary"`
	Turn         string   `json:"turn"`
	Text         string   `json:"text"`
	Requirements []string `json:"requirements"`
	Findings     []string `json:"findings"`
}

type RepairAdvice struct {
	Quote      string `json:"quote"`
	Reason     string `json:"reason"`
	Suggestion string `json:"suggestion"`
}

func (a RepairAdvice) check(text string) error {
	if strings.TrimSpace(a.Quote) == "" || !strings.Contains(text, a.Quote) {
		return fmt.Errorf("quote 必须逐字摘自本章正文")
	}
	if strings.TrimSpace(a.Reason) == "" || strings.TrimSpace(a.Suggestion) == "" {
		return fmt.Errorf("需要说明判断依据和具体修改建议")
	}
	return nil
}

func AdviseRepair(ctx context.Context, binding models.Binding, compiled prompt.ChiefPrompt, projectID, runID string, input RepairCase) (RepairAdvice, model.Usage, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return RepairAdvice{}, model.Usage{}, err
	}
	key, err := prompt.CacheKey(projectID, "chief.advise@1", compiled.Digest, runID)
	if err != nil {
		return RepairAdvice{}, model.Usage{}, err
	}
	var advice RepairAdvice
	spent, err := llm.Structured(ctx, binding, llm.Call{
		System: compiled.System,
		Input:  string(payload), CacheKey: key, SessionID: runID,
		Schema: llm.Schema{
			Name: "repair_advice", Description: "指出改稿卡住的原因并给出建议",
			JSON: map[string]any{
				"type": "object", "additionalProperties": false,
				"properties": map[string]any{
					"quote":      map[string]any{"type": "string"},
					"reason":     map[string]any{"type": "string"},
					"suggestion": map[string]any{"type": "string"},
				},
				"required": []string{"quote", "reason", "suggestion"},
			},
		},
		Check: func() error { return advice.check(input.Text) },
	}, &advice)
	return advice, judgmentUsage(spent, binding.Chat.Pricing), err
}
