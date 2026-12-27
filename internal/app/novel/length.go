package novel

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/domain/model"
)

var chapterWords = regexp.MustCompile(`^每章\s*(?:约|大约)?\s*([0-9]+)\s*字(?:左右)?$`)

// InitialDraft 只将独立、明确的每章字数约定录为可退役的要求。原文始终保留在意图中。
func InitialDraft(intent model.Intent, packs []model.ProjectPackRef, approval model.ApprovalPolicy) (projectdoc.ProjectDraft, error) {
	draft := projectdoc.ProjectDraft{Intent: intent, Packs: packs, Approval: approval}
	var target int
	for clause := range strings.FieldsFuncSeq(intent.Premise, func(r rune) bool {
		return strings.ContainsRune("。！？，；,;.\n", r)
	}) {
		text := strings.TrimSpace(clause)
		match := chapterWords.FindStringSubmatch(text)
		if match == nil {
			continue
		}
		words, err := strconv.Atoi(match[1])
		constraints := &model.DirectiveConstraints{TargetWords: words}
		if _, high, _ := constraints.Bounds(); err != nil || words <= 0 || high < words {
			return draft, fmt.Errorf("每章字数无效「%s」: %w", text, model.ErrInvalid)
		}
		if target != 0 && target != words {
			return draft, fmt.Errorf("每章目标字数同时指定了 %d 和 %d: %w", target, words, model.ErrInvalid)
		}
		target = words
		draft.Directives = []model.Directive{{
			ID: "chapter-words", Scope: model.DirectiveScopeProject, Text: text,
			Constraints: constraints, Status: model.DirectiveActive,
		}}
	}
	return draft, nil
}

// Length 是作品的篇幅（D98）：用户固定的章数，或交给 AI 时蓝图是否已经收官。全书章数从不
// 由 AI 声明：交给 AI 时，收官后才有，就是蓝图的章数。推导、续跑与工作台共用这一条规则。
type Length struct {
	Fixed  int  `json:"fixed,omitempty"`  // 用户固定的全书章数；0 表示交给 AI
	Closed bool `json:"closed,omitempty"` // 蓝图有终章弧：它就是全书
	// Final 是全书章数：固定时取 Fixed，收官后取蓝图章数，否则 0（还在写，结局未到）。
	Final int `json:"final,omitempty"`
}

// LengthOf 按最近一轮创作的篇幅设定推出作品篇幅；没有运行时篇幅交给 AI。
func LengthOf(project projectdoc.Snapshot, run *model.CreationRun) Length {
	fixed := 0
	if run != nil {
		if goal, err := model.DecodeNovelGoal(run.Goal); err == nil {
			fixed = goal.TargetChapters
		}
	}
	return lengthOf(project, fixed)
}

func lengthOf(project projectdoc.Snapshot, fixed int) Length {
	length := Length{Fixed: fixed, Closed: model.Closed(project.Plan), Final: fixed}
	if fixed == 0 && length.Closed {
		length.Final = len(model.ChapterPlansInOrder(project.Plan))
	}
	return length
}

// planningGoal 说明这次规划对篇幅要做什么。交给 AI 时没有数字：故事到了终点才收官。
func (l Length) planningGoal() string {
	if l.Fixed > 0 {
		return fmt.Sprintf("全书固定 %d 章：蓝图不超过第 %d 章。规划到第 %d 章时系统自动标记最后一个故事弧为终章弧（finale），此前不要提前标记。未规划到的章不填 answer。%s", l.Fixed, l.Fixed, l.Fixed, closing)
	}
	return "篇幅由故事决定，不预计章数：故事还没到终点，就只展开下一个故事弧；到了终点，把收尾的故事弧标为终章弧（finale），" + closing
}

// closing 是收官时对蓝图的交代（D98）：终章弧回答全书追问的问题。
const closing = "终章弧里给每条还没作答的长线定下作答的章，把未回收的伏笔分配进收官章节"

// inputID 是规划任务 ID 中标识篇幅输入的一段（D67）：固定章数决定目标文案与提交边界，
// 变化即是新任务。
func (l Length) inputID() string {
	return fmt.Sprintf("f%d", l.Fixed)
}
