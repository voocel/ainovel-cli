package model

import (
	"fmt"
	"slices"
	"strings"
)

const (
	CheckPlan     = "plan.submit"
	CheckChapter  = "chapter.submit"
	CheckRevision = "chapter.revise"
	CheckRange    = "range.review"
)

// 目录中的 Prompt 是相对路径，装载后只保存正文。
type PackCheck struct {
	ID     string    `json:"id"`
	Name   string    `json:"name,omitempty"`
	At     string    `json:"at"`
	When   CheckWhen `json:"when,omitzero"`
	Inputs []string  `json:"inputs"`
	Prompt string    `json:"prompt"`
}

// CheckWhen 的条件必须在同一章同时满足。没有条件时沿用提交时机。
type CheckWhen struct {
	Chapters      []int `json:"chapters,omitempty"`
	EveryChapters *int  `json:"every_chapters,omitempty"`
	ArcEnd        bool  `json:"arc_end,omitempty"`
}

func (w CheckWhen) IsZero() bool {
	return len(w.Chapters) == 0 && w.EveryChapters == nil && !w.ArcEnd
}

func (w CheckWhen) Matches(chapter int, arcEnd bool) bool {
	return (len(w.Chapters) == 0 || slices.Contains(w.Chapters, chapter)) &&
		(w.EveryChapters == nil || chapter%*w.EveryChapters == 0) && (!w.ArcEnd || arcEnd)
}

func (w CheckWhen) String() string {
	var parts []string
	if len(w.Chapters) > 0 {
		parts = append(parts, fmt.Sprintf("指定章 %v", w.Chapters))
	}
	if w.EveryChapters != nil {
		parts = append(parts, fmt.Sprintf("每 %d 章", *w.EveryChapters))
	}
	if w.ArcEnd {
		parts = append(parts, "故事弧末章")
	}
	return strings.Join(parts, " 且 ")
}

func (w CheckWhen) validate() error {
	if w.EveryChapters != nil && *w.EveryChapters <= 0 {
		return fmt.Errorf("when.every_chapters 必须为正整数: %w", ErrInvalid)
	}
	seen := make(map[int]bool)
	for _, n := range w.Chapters {
		if n <= 0 || seen[n] {
			return fmt.Errorf("when.chapters 中的章号 %d 必须为正且不重复: %w", n, ErrInvalid)
		}
		seen[n] = true
	}
	if len(w.Chapters) > 0 && !slices.ContainsFunc(w.Chapters, func(n int) bool { return w.Matches(n, true) }) {
		return fmt.Errorf("when.chapters 没有符合 every_chapters 的章号: %w", ErrInvalid)
	}
	return nil
}

func ValidatePackChecks(checks []PackCheck) error {
	seen := make(map[string]bool)
	for _, c := range checks {
		if strings.TrimSpace(c.ID) == "" || strings.Contains(c.ID, "/") || seen[c.ID] {
			return fmt.Errorf("检查项 ID %q 不能为空、含斜杠或重复: %w", c.ID, ErrInvalid)
		}
		seen[c.ID] = true
		if err := c.validate(); err != nil {
			return fmt.Errorf("检查项 %q: %w", c.ID, err)
		}
	}
	return nil
}

func (c PackCheck) validate() error {
	if err := c.When.validate(); err != nil {
		return err
	}
	text, err := NormalizePackText(c.Prompt)
	if err != nil {
		return err
	}
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("缺少核对提示: %w", ErrInvalid)
	}
	if err := validateDistinctStrings("inputs", c.Inputs); err != nil {
		return err
	}
	var required, optional []string
	switch c.At {
	case CheckPlan:
		required = []string{"changed_plans"}
		optional = []string{"milestones"}
	case CheckChapter:
		required = []string{"chapter"}
		optional = []string{"submitted_facts", "instructions"}
	case CheckRevision:
		required = []string{"before", "after"}
		optional = []string{"submitted_facts", "instructions"}
	case CheckRange:
		required = []string{"chapters"}
		optional = []string{"review_findings"}
	default:
		return fmt.Errorf("未知核对时机 %q: %w", c.At, ErrInvalid)
	}
	for _, key := range required {
		if !slices.Contains(c.Inputs, key) {
			return fmt.Errorf("%s 需要原文材料 %q: %w", c.At, key, ErrInvalid)
		}
	}
	for _, key := range c.Inputs {
		if !slices.Contains(required, key) && !slices.Contains(optional, key) && key != "characters" && key != "relationships" && key != "foreshadowing" {
			return fmt.Errorf("%s 不支持材料 %q: %w", c.At, key, ErrInvalid)
		}
	}
	return nil
}
