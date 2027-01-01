package narrative

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// DirectiveView 是用户要求的故事语言形状：原话、作用域标签与字数约束。
type DirectiveView struct {
	Text        string                      `json:"text"`
	Scope       string                      `json:"scope"`
	Constraints *model.DirectiveConstraints `json:"constraints,omitempty"`
	// Rework 表示用户同时说了已写的正文不满足这条要求（D78）。
	Rework bool `json:"rework,omitempty"`
}

// 让本章章纲与本次写作要求相邻，避免把全弧大纲中的后续转折当成本章任务。
type chapterTask struct {
	Chapter     int             `json:"chapter"`
	CurrentPlan ChapterPlanView `json:"current_plan"`
	schedule
	Directives   []DirectiveView `json:"directives,omitempty"`
	ChapterFacts []FactView      `json:"chapter_facts,omitzero"`
	Findings     []string        `json:"findings,omitempty"`
	Goal         string          `json:"goal,omitempty"`
}

func (s *Story) chapterTask(planID string, directives []model.Directive, goal string) chapterTask {
	plan := s.chapterPlanView(s.plans[planID])
	return chapterTask{
		Chapter: plan.Chapter, CurrentPlan: plan, schedule: s.schedule(0, plan.Chapter, 0),
		Directives: s.directives(directives), Goal: goal,
	}
}

// Task 把任务输入渲染成故事语言（D66）：章号代替章节 ID，待核验事实给出内容，
// 证据基线、基线 Revision 与提案 ID 这类宿主簿记不进入模型视图。
func (s *Story) Task(input model.TaskInput) (json.RawMessage, error) {
	var view any
	switch input := input.(type) {
	case *model.DevelopPlanInput:
		view = struct {
			*model.DevelopPlanInput
			schedule
		}{input, s.schedule(0, 0, input.FixedChapters)}
	case *model.RevisePlanInput:
		plan := *input
		plan.Basis = model.EvidenceBasis{}
		plan.Threads = nil // 已按故事语言渲染进罗盘
		view = struct {
			model.RevisePlanInput
			schedule
		}{plan, s.schedule(plan.ExistingChapters, 0, plan.FixedChapters)}
	case *model.ReviseCanonInput:
		pending := make([]string, 0, len(input.FactIDs))
		for _, id := range input.FactIDs {
			if _, ok := s.facts[id]; !ok {
				return nil, fmt.Errorf("pending canon %q does not exist: %w", id, model.ErrInvalid)
			}
			pending = append(pending, id)
		}
		view = struct {
			Chapter int        `json:"chapter"`
			Pending []FactView `json:"pending_facts,omitempty"`
			Reason  string     `json:"reason"`
			Goal    string     `json:"goal,omitempty"`
		}{s.chapterNumberOf(input.ChapterID), s.taskFacts(pending), input.Reason, input.Goal}
	case *model.WriteChapterInput:
		view = s.chapterTask(input.ChapterPlanID, input.Directives, input.Goal)
	case *model.RewriteChapterInput:
		task := s.chapterTask(input.ChapterPlanID, input.Directives, input.Goal)
		task.ChapterFacts = s.taskFacts(s.sourcedFrom(input.ChapterID))
		task.Findings = input.Findings
		view = task
	case *model.ReworkChapterInput:
		task := s.chapterTask(input.ChapterPlanID, input.Directives, input.Goal)
		task.ChapterFacts = s.taskFacts(s.sourcedFrom(input.ChapterID))
		view = task
	case *model.ReviewRangeInput:
		requirements := slices.Clone(input.Requirements)
		for i := range requirements {
			if ids := requirements[i].ChapterIDs; len(ids) > 0 {
				requirements[i].Text = fmt.Sprintf("仅适用章号 %v。%s", s.chapterNumbers(ids), requirements[i].Text)
				requirements[i].ChapterIDs = nil
			}
			requirements[i].AnswerChapterID = "" // 对外只用核验文本里的章号
		}
		view = struct {
			Chapters      []int               `json:"chapters"`
			Reviewed      []int               `json:"reviewed,omitempty"`
			Satisfied     []string            `json:"satisfied,omitempty"`
			PriorFindings []Finding           `json:"prior_findings,omitempty"`
			Requirements  []model.Requirement `json:"requirements,omitempty"`
			Goal          string              `json:"goal,omitempty"`
		}{s.chapterNumbers(input.ChapterIDs), s.chapterNumbers(input.Reviewed), input.Satisfied, s.FindingViews(input.PriorFindings), requirements, input.Goal}
	default:
		return nil, fmt.Errorf("task %T has no story-language view: %w", input, model.ErrInvalid)
	}
	return json.Marshal(view)
}

// 任务顶层已指明来源章，提交时由宿主填写。回查和跨章上下文仍保留各自的来源。
func (s *Story) taskFacts(ids []string) []FactView {
	facts := s.Facts(ids)
	for i := range facts {
		facts[i].Chapter = 0
	}
	return facts
}

func (s *Story) directives(directives []model.Directive) []DirectiveView {
	views := make([]DirectiveView, 0, len(directives))
	for _, directive := range directives {
		views = append(views, DirectiveView{Text: directive.Text, Scope: s.DescribeScope(directive), Constraints: directive.Constraints, Rework: directive.Rework})
	}
	return views
}

// DescribeScope 用故事语言描述要求的作用域。
func (s *Story) DescribeScope(directive model.Directive) string {
	return directive.DescribeScope(s.PlanLabel)
}

func (s *Story) chapterNumbers(ids []string) []int {
	numbers := make([]int, 0, len(ids))
	for _, id := range ids {
		numbers = append(numbers, s.chapterNumberOf(id))
	}
	slices.Sort(numbers)
	return numbers
}

// RuleView 是 Ownership 的故事语言形状。
type RuleView struct {
	Target   string             `json:"target"`
	Control  model.ControlLevel `json:"control"`
	Guidance []string           `json:"guidance,omitempty"`
}

// Ownership 渲染作品的控制规则；目标已不在故事里的规则对模型没有意义，跳过——
// 锁定始终由 Change Engine 执行，不依赖模型看见它。
func (s *Story) Ownership(rules []model.OwnershipRule) []RuleView {
	views := make([]RuleView, 0, len(rules))
	for _, rule := range rules {
		if label, ok := s.Label(rule.Target); ok {
			views = append(views, RuleView{Target: label, Control: rule.Control, Guidance: rule.Guidance})
		}
	}
	slices.SortFunc(views, func(left, right RuleView) int { return strings.Compare(left.Target, right.Target) })
	return views
}

// ChapterDraft 是模型写入的章节工作稿：章的身份（ID、所属计划、章号、署名）由宿主
// 按任务填写，标题在章节计划上。
type ChapterDraft struct {
	Blocks []model.ManuscriptBlock `json:"blocks"`
}

// Draft 把工作稿补全为正文文档。
func (s *Story) Draft(input model.TaskInput, draft ChapterDraft) (model.ManuscriptChapter, error) {
	chapter := model.ManuscriptChapter{Author: model.AuthorAI, Blocks: draft.Blocks}
	switch input := input.(type) {
	case *model.WriteChapterInput:
		if existing, ok := s.manuscripts[input.ChapterPlanID]; ok && existing.PlanNodeID != input.ChapterPlanID {
			return model.ManuscriptChapter{}, fmt.Errorf("manuscript id %q is taken by another chapter: %w", input.ChapterPlanID, model.ErrStateConflict)
		}
		chapter.ID, chapter.PlanNodeID, chapter.Number = input.ChapterPlanID, input.ChapterPlanID, s.chapterNumberOf(input.ChapterPlanID)
	case *model.RewriteChapterInput:
		chapter.ID, chapter.PlanNodeID, chapter.Number = input.ChapterID, input.ChapterPlanID, s.chapterNumberOf(input.ChapterPlanID)
	case *model.ReworkChapterInput:
		chapter.ID, chapter.PlanNodeID, chapter.Number = input.ChapterID, input.ChapterPlanID, s.chapterNumberOf(input.ChapterPlanID)
	default:
		return model.ManuscriptChapter{}, fmt.Errorf("this task does not write chapters: %w", model.ErrInvalid)
	}
	return chapter, nil
}

// Finding 是模型写的审阅发现：章用章号。
type Finding struct {
	Chapter     int    `json:"chapter"`
	Severity    string `json:"severity"`
	Note        string `json:"note"`
	Requirement string `json:"requirement,omitempty"`
}

// FindingViews 把内部章节 ID 换成审阅者使用的章号。
func (s *Story) FindingViews(findings []model.ReviewFinding) []Finding {
	views := make([]Finding, 0, len(findings))
	for _, f := range findings {
		views = append(views, Finding{Chapter: s.chapterNumberOf(f.ChapterID), Severity: f.Severity, Note: f.Note, Requirement: f.Requirement})
	}
	return views
}

// Findings 把审阅发现落到审阅范围内的正文上。
func (s *Story) Findings(input model.ReviewRangeInput, findings []Finding) ([]model.ReviewFinding, error) {
	result := make([]model.ReviewFinding, 0, len(findings))
	for _, finding := range findings {
		chapter, err := s.manuscript(finding.Chapter)
		if err == nil && !slices.Contains(input.ChapterIDs, chapter.ID) {
			err = fmt.Errorf("第 %d 章不在本次审阅范围 %v 之内；跨章问题挂到范围内要改的那一章: %w",
				finding.Chapter, s.chapterNumbers(input.ChapterIDs), model.ErrInvalid)
		}
		if err != nil {
			return nil, err
		}
		landed := model.ReviewFinding{ChapterID: chapter.ID, Severity: finding.Severity, Note: finding.Note, Requirement: finding.Requirement}
		if err := input.AdmitsFinding(landed); err != nil {
			return nil, err
		}
		result = append(result, landed)
	}
	return result, nil
}

// VerifyQuotes 只验证引句来源。引句是否足以支持结论由审阅者判断。
func (s *Story) VerifyQuotes(input model.ReviewRangeInput, checks []model.RequirementCheck) error {
	requested := make(map[string]model.Requirement, len(input.Requirements))
	for _, req := range input.Requirements {
		requested[req.ID] = req
	}
	var required, optional []string
	for _, check := range checks {
		req := requested[check.ID]
		quote := strings.TrimSpace(check.Quote)
		needsEvidence := req.RequireQuote && check.Status == model.CheckSatisfied
		if needsEvidence && (quote == "" || strings.TrimSpace(check.Note) == "") {
			required = append(required, check.ID)
			continue
		}
		if quote == "" {
			continue
		}
		found := slices.ContainsFunc(input.ChapterIDs, func(id string) bool {
			if len(req.ChapterIDs) != 0 && !slices.Contains(req.ChapterIDs, id) {
				return false
			}
			if req.AnswerChapterID != "" && req.AnswerChapterID != id {
				return false
			}
			return slices.ContainsFunc(s.manuscripts[id].Blocks, func(b model.ManuscriptBlock) bool {
				return strings.Contains(b.Text, quote)
			})
		})
		if !found && needsEvidence {
			required = append(required, check.ID)
		} else if !found {
			optional = append(optional, check.ID)
		}
	}
	if len(required)+len(optional) == 0 {
		return nil
	}
	var problems []string
	if len(required) > 0 {
		problems = append(problems, fmt.Sprintf("%v 缺少依据或引句不匹配。先调用 authority_read 传 chapter 回查对应章，从返回的 text 复制连续短语填 quote，保留人名、代词和标点原样。解释写在 note。不要摘录章纲，证据不足请修正结论", required))
	}
	if len(optional) > 0 {
		problems = append(problems, fmt.Sprintf("%v 的引句与原文不符。这些项无需 quote，请删去该字段，概括放在 note 里", optional))
	}
	return fmt.Errorf("%s。修正后重新调用 verdict_submit 提交全部 checks: %w", strings.Join(problems, "。"), model.ErrInvalid)
}
