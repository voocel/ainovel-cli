package novel

import (
	"testing"

	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// 内容齐全要以全书章数已知为前提（D29/D98）：篇幅交给 AI 时，蓝图收官才算写完。
func TestNothingLeftToWriteNeedsAKnownFinal(t *testing.T) {
	project := projectdoc.Snapshot{
		Plan: []model.PlanNode{
			{ID: "chapter-1", Kind: model.PlanChapter, Turn: "转折", Order: 1, Title: "第一章", Summary: "开端"},
			{ID: "chapter-2", Kind: model.PlanChapter, Turn: "转折", Order: 2, Title: "第二章", Summary: "推进"},
		},
		Manuscript: []model.ManuscriptChapter{
			{ID: "manuscript-1", PlanNodeID: "chapter-1", Number: 1, Blocks: []model.ManuscriptBlock{{ID: "block-1", Text: "正文"}}},
			{ID: "manuscript-2", PlanNodeID: "chapter-2", Number: 2, Blocks: []model.ManuscriptBlock{{ID: "block-2", Text: "正文"}}},
		},
	}
	// 篇幅交给 AI 且尚未收官：内容再齐也要接着扩写蓝图。
	if next, ok := nextUpcoming(project, lengthOf(project, 0)); !ok || next.write != nil || next.covered != 2 {
		t.Fatalf("open-phase next = %+v, %v", next, ok)
	}
	closed := project
	closed.Plan = append([]model.PlanNode{{ID: "arc-1", Kind: model.PlanArc, Title: "收束", Summary: "结局", Finale: true}}, project.Plan...)
	if next, ok := nextUpcoming(closed, lengthOf(closed, 0)); ok {
		t.Fatalf("closed blueprint still has work: %+v", next)
	}
}
