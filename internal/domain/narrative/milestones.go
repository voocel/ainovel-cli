package narrative

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// Milestone 从原始意图推导。Chapter 是适用的最后一章，终章未定时为零。
type Milestone struct {
	When    string   `json:"when"`
	Chapter int      `json:"chapter,omitempty"`
	Text    string   `json:"text"`
	Targets []string `json:"targets,omitempty"`
}

const (
	AtChapter     = "指定章兑现"
	onlyAtChapter = "仅在指定章兑现，此前不得发生"
	BeforeChapter = "截至该章不得发生"
	ByChapter     = "最迟该章完成"
	AtFinale      = "终章兑现"
)

func (m Milestone) Covers(n int) bool {
	if m.When == BeforeChapter || m.When == ByChapter {
		return n > 0 && n <= m.Chapter
	}
	return n > 0 && n == m.Chapter
}

var chapterTiming = regexp.MustCompile(`(?:第\s*([0-9]+|[零〇一二两三四五六七八九十百千]+)\s*章|终章|最后一章|结尾|大结局)\s*(?:(?:完结|收官)\s*)?[，,：:]?\s*(之前|以前|前半|前段|前部|前|才|必须|让|需要|务必|揭晓|揭开|交代|说明|回答|解释)`)
var prohibited = regexp.MustCompile(`不能|不得|不许|不要|不可|禁止|不应|不让|不知|不准|严禁`)

// Milestones 把“第 N 章才”拆成写作、审阅分别核对的保密期与兑现章。
func Milestones(premise string, final int) []Milestone {
	var list []Milestone
	for _, m := range plannedMilestones(premise, final) {
		if m.When == onlyAtChapter {
			if m.Chapter > 1 {
				list = append(list, Milestone{Text: m.Text, When: BeforeChapter, Chapter: m.Chapter - 1})
			}
			m.When = AtChapter
		}
		list = append(list, m)
	}
	return list
}

// 规划只给一个落点，避免把保密截止章误排成揭晓章。
func plannedMilestones(premise string, final int) []Milestone {
	var list []Milestone
	for sentence := range strings.FieldsFuncSeq(premise, func(r rune) bool { return strings.ContainsRune("。！？；\n", r) }) {
		text := strings.TrimSpace(sentence)
		matches := chapterTiming.FindAllStringSubmatchIndex(text, -1)
		for i, match := range matches {
			action := text[match[4]:match[5]]
			if action == "前半" || action == "前段" || action == "前部" {
				continue
			}
			end := len(text)
			if i+1 < len(matches) {
				end = matches[i+1][0]
			}
			clause := strings.TrimRight(text[match[4]:end], "，, ")
			m := Milestone{Text: text, When: AtFinale, Chapter: final}
			if match[2] >= 0 {
				m.When, m.Chapter = AtChapter, chapterOrdinal(text[match[2]:match[3]])
				if m.Chapter == 0 {
					continue
				}
			}
			switch action {
			case "之前", "以前", "前":
				if m.Chapter <= 1 {
					continue
				}
				m.Chapter--
				m.When = ByChapter
				if prohibited.MatchString(clause) {
					m.When = BeforeChapter
				}
			case "才":
				m.When = onlyAtChapter
			}
			if m.When != BeforeChapter {
				m.Targets = listedTargets(clause)
			}
			list = append(list, m)
		}
	}
	return list
}

// 只拆明确列举的待答问题，保留并列句里的独立后果。
var answerList = regexp.MustCompile(`^(?:才|必须|需要|务必)?(?:交代|回答|说明|解释|揭晓|揭开)(.+)$`)
var followup = regexp.MustCompile(`[，,]\s*(?:并且|并|必须|务必)`)

func listedTargets(clause string) []string {
	match := answerList.FindStringSubmatch(clause)
	if match == nil {
		return nil
	}
	answers, consequence := match[1], ""
	if split := followup.FindStringIndex(answers); split != nil {
		answers, consequence = answers[:split[0]], answers[split[1]:]
	}
	if strings.ContainsAny(answers, "，,") {
		return nil
	}
	var targets []string
	for part := range strings.SplitSeq(answers, "、") {
		if item := strings.TrimSpace(part); item != "" {
			targets = append(targets, item)
		}
	}
	if consequence = strings.TrimSpace(consequence); consequence != "" {
		targets = append(targets, consequence)
	}
	if len(targets) < 2 {
		return nil
	}
	return targets
}

// 规划接收尚有落点的约定。写手只看本章约定和下一次转折，防止提前用掉后文的事件。
type schedule struct {
	Milestones []Milestone `json:"milestones,omitempty"`
	Upcoming   []Milestone `json:"upcoming,omitempty"`
}

func (s *Story) schedule(after, chapter, final int) schedule {
	if final == 0 && model.Closed(s.content.Plan) {
		final = len(s.ordered[model.PlanChapter])
	}
	var result schedule
	if chapter == 0 {
		for _, m := range plannedMilestones(s.content.Intent.Premise, final) {
			if m.Chapter == 0 || m.Chapter > after {
				result.Milestones = append(result.Milestones, m)
			}
		}
		return result
	}
	next := 0
	for _, m := range Milestones(s.content.Intent.Premise, final) {
		if m.Covers(chapter) {
			result.Milestones = append(result.Milestones, m)
		} else if m.Chapter > chapter && (next == 0 || m.Chapter <= next) {
			if m.Chapter != next {
				result.Upcoming = nil
				next = m.Chapter
			}
			m.When = "留到该章兑现，本章不得提前完成"
			result.Upcoming = append(result.Upcoming, m)
		}
	}
	return result
}

func chapterOrdinal(text string) int {
	if text[0] >= '0' && text[0] <= '9' {
		n, err := strconv.Atoi(text)
		if err != nil {
			return 0
		}
		return n
	}
	total, digit, previous := 0, 0, 10000
	for _, r := range text {
		unit := 0
		switch r {
		case '千':
			unit = 1000
		case '百':
			unit = 100
		case '十':
			unit = 10
		case '零', '〇':
			if digit != 0 {
				return 0
			}
			digit = 0
			continue
		default:
			if digit != 0 {
				return 0
			}
			digit = map[rune]int{'一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}[r]
			continue
		}
		if unit >= previous {
			return 0
		}
		total += max(1, digit) * unit
		digit, previous = 0, unit
	}
	return total + digit
}
