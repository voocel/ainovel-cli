package derive

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// Repetition 是跨章重现的原文和出处，是否属于有意呼应由写手和审阅判断。
type Repetition struct {
	Text     string `json:"text"`
	Chapters []int  `json:"chapters"`
}

// 新写时观察近期窗口；改稿或审阅时只报目标章也出现的片段，不读后续章节。
func (s *selector) repeatedPassages(f focus, window int) []Repetition {
	var chapters []int
	for i := max(0, f.anchor-window); i < f.anchor; i++ {
		chapters = append(chapters, i)
	}
	history := len(chapters)
	for _, ref := range f.targets {
		if ref.Kind == model.DocumentManuscript {
			chapters = append(chapters, s.chapterPosition(ref.ID))
		}
	}
	slices.Sort(chapters[history:])
	occurrences := make(map[string][]int)
	for _, i := range chapters {
		chapter := s.written[s.chapters[i].ID]
		for _, block := range chapter.Blocks {
			for part := range strings.FieldsFuncSeq(block.Text, passageBoundary) {
				text := strings.TrimFunc(part, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsPunct(r) })
				// 单字应答、连续笑声等只有一种字形，无法据此判断措辞雷同。
				first, _ := utf8.DecodeRuneInString(text)
				if !strings.ContainsFunc(text, func(r rune) bool { return r != first }) {
					continue
				}
				refs := occurrences[text]
				if len(refs) == 0 || refs[len(refs)-1] != i+1 {
					occurrences[text] = append(refs, i+1)
				}
			}
		}
	}
	var result []Repetition
	for text, refs := range occurrences {
		if len(refs) < 2 || (len(chapters) > history && refs[len(refs)-1] <= f.anchor) {
			continue
		}
		result = append(result, Repetition{Text: text, Chapters: refs})
	}
	slices.SortFunc(result, func(a, b Repetition) int {
		return cmp.Or(duplication(b)-duplication(a), strings.Compare(a.Text, b.Text))
	})
	return result
}

func passageBoundary(r rune) bool {
	return strings.ContainsRune("。！？.!?；;，,：:\n…", r)
}

func duplication(r Repetition) int {
	return utf8.RuneCountInString(r.Text) * (len(r.Chapters) - 1)
}
