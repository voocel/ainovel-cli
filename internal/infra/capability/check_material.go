package capability

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/domain/narrative"
	"github.com/voocel/ainovel-cli/internal/infra/workspace"
)

// 先按提交构造可用材料，再按每组声明投影。引文校验只看实际发出的原文。
type checkMaterial struct {
	planned        *narrative.Story
	reviewChecks   []model.RequirementCheck
	ReviewFindings []narrative.Finding         `json:"review_findings,omitempty"`
	Milestones     []narrative.Milestone       `json:"milestones,omitempty"`
	Plans          []narrative.ChapterPlanView `json:"changed_plans,omitempty"`
	Chapters       []narrative.ChapterText     `json:"chapters,omitempty"`
	Text           string                      `json:"chapter,omitempty"`
	Chapter        int                         `json:"chapter_number,omitempty"`
	Before         string                      `json:"before,omitempty"`
	After          string                      `json:"after,omitempty"`
	Facts          []narrative.FactView        `json:"submitted_facts,omitempty"`
	Instructions   []string                    `json:"instructions,omitempty"`
	Characters     []narrative.FactView        `json:"characters,omitempty"`
	Relationships  []narrative.FactView        `json:"relationships,omitempty"`
	Foreshadowing  []narrative.FactView        `json:"foreshadowing,omitempty"`
}

func (r *Runtime) proposalMaterial(ctx context.Context, op model.Operation, base *narrative.Story, task model.TaskInput, resolved narrative.ResolvedSubmission, draft workspace.Draft, check *submissionCheck) (checkMaterial, error) {
	var m checkMaterial
	switch t := task.(type) {
	case *model.DevelopPlanInput:
		return r.planMaterial(ctx, op, base, resolved.Patches, t.FixedChapters, check.needs("milestones"))
	case *model.RevisePlanInput:
		return r.planMaterial(ctx, op, base, resolved.Patches, t.FixedChapters, check.needs("milestones"))
	case *model.WriteChapterInput:
		m.Before = narrative.JoinBlocks(draft.Original)
	case *model.RewriteChapterInput, *model.ReworkChapterInput:
		if check.revises() {
			original := base.Texts([]string{draft.Chapter.ID})
			if len(original) != 1 {
				return m, fmt.Errorf("找不到第 %d 章改稿基线: %w", draft.Chapter.Number, model.ErrNotFound)
			}
			m.Before = original[0].Text
		}
	default:
		return m, nil
	}
	m.Chapter = draft.Chapter.Number
	m.After = narrative.JoinBlocks(draft.Chapter.Blocks)
	for _, d := range model.TaskDirectives(task) {
		m.Instructions = append(m.Instructions, d.Text)
	}
	if rewrite, ok := task.(*model.RewriteChapterInput); ok {
		m.Instructions = append(m.Instructions, rewrite.Findings...)
	}
	if check.needs("submitted_facts") && len(resolved.SetFacts) > 0 {
		candidate, err := base.Apply(resolved.Patches)
		if err != nil {
			return m, err
		}
		m.Facts = candidate.Facts(resolved.SetFacts)
	}
	return m, nil
}

func (r *Runtime) planMaterial(ctx context.Context, op model.Operation, base *narrative.Story, patches []model.Patch, final int, withTiming bool) (checkMaterial, error) {
	var m checkMaterial
	candidate, err := base.Apply(patches)
	if err != nil {
		return m, err
	}
	m.planned = candidate
	m.Plans = candidate.ChangedChapters(patches)
	if len(m.Plans) == 0 || !withTiming {
		return m, nil
	}
	doc, err := r.store.GetDocument(ctx, op.Target, model.DocumentRef{Kind: model.DocumentIntent, ID: model.SingletonDocumentID}, op.Snapshot.BaseRevision)
	if err != nil {
		return m, err
	}
	var intent model.Intent
	if err := json.Unmarshal(doc.Content, &intent); err != nil {
		return m, err
	}
	if final == 0 && candidate.Closed() {
		final = candidate.Totals().Chapters
	}
	for _, milestone := range narrative.Milestones(intent.Premise, final) {
		if milestone.Chapter >= m.Plans[0].Chapter {
			m.Milestones = append(m.Milestones, milestone)
		}
	}
	return m, nil
}

// 一个审阅窗口可跨过多个周期点。命中任一章就核对整个窗口，保留跨章证据。
func (m checkMaterial) matching(when model.CheckWhen, base *narrative.Story) []int {
	var matched []int
	add := func(n int, story *narrative.Story) {
		if when.Matches(n, when.ArcEnd && story.EndsArc(n)) {
			matched = append(matched, n)
		}
	}
	if m.Chapter > 0 {
		add(m.Chapter, base)
	}
	for _, c := range m.Chapters {
		add(c.Chapter, base)
	}
	for _, c := range m.Plans {
		add(c.Chapter, m.planned)
	}
	return matched
}

func (m checkMaterial) skipReason(g checkGroup) string {
	switch g.At {
	case model.CheckPlan:
		if len(m.Plans) == 0 {
			return "本次没有增改章纲"
		}
		if slices.Contains(g.Inputs, "milestones") && len(m.Milestones) == 0 {
			return "没有适用的指定时点"
		}
	case model.CheckChapter:
		if m.Chapter == 0 {
			return "没有待提交的正文"
		}
	case model.CheckRevision:
		if m.Before == "" {
			return "首稿尚未修改"
		}
		if m.Before == m.After {
			return "正文没有变化"
		}
	case model.CheckRange:
		if len(m.Chapters) == 0 {
			return "审阅窗口没有正文"
		}
	}
	return ""
}

func (m checkMaterial) selectFor(g checkGroup, base *narrative.Story) checkMaterial {
	var out checkMaterial
	through := m.Chapter
	switch g.At {
	case model.CheckPlan:
		out.Plans = m.Plans
		through = m.Plans[len(m.Plans)-1].Chapter
	case model.CheckChapter:
		out.Chapter, out.Text = m.Chapter, m.After
	case model.CheckRevision:
		out.Chapter, out.Before, out.After = m.Chapter, m.Before, m.After
	case model.CheckRange:
		out.Chapters = m.Chapters
		through = m.Chapters[len(m.Chapters)-1].Chapter
	}
	for _, key := range g.Inputs {
		switch key {
		case "review_findings":
			out.ReviewFindings = m.ReviewFindings
		case "milestones":
			out.Milestones = m.Milestones
		case "submitted_facts":
			out.Facts = m.Facts
		case "instructions":
			out.Instructions = m.Instructions
		case "characters":
			out.Characters = base.FactsThrough(model.CanonState, through)
		case "relationships":
			out.Relationships = base.FactsThrough(model.CanonRelationship, through)
		case "foreshadowing":
			out.Foreshadowing = base.FactsThrough(model.CanonForeshadow, through)
		}
	}
	return out
}

func (m checkMaterial) cites(f model.EditorFinding) bool {
	matches := func(c narrative.ChapterText) bool { return c.Chapter == f.Chapter && strings.Contains(c.Text, f.Quote) }

	if m.Chapter > 0 {
		return f.Chapter == m.Chapter && (strings.Contains(m.Text, f.Quote) || strings.Contains(m.Before, f.Quote) || strings.Contains(m.After, f.Quote))
	}
	if len(m.Chapters) > 0 {
		return slices.ContainsFunc(m.Chapters, matches)
	}
	return slices.ContainsFunc(m.Plans, func(c narrative.ChapterPlanView) bool {
		return c.Chapter == f.Chapter && (strings.Contains(c.Title, f.Quote) || strings.Contains(c.Summary, f.Quote) || strings.Contains(c.Turn, f.Quote))
	})
}
