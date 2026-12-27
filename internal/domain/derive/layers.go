package derive

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/domain/narrative"
)

// 分层上下文（D100）：写章、改写、审阅与设定核验的上下文按变化快慢分三层，稳定的在前，
// 相邻任务因此共用前缀缓存；任务指令排在最后，也是长上下文里模型最看重的位置。
//   - 全书层：纪元起点时的方向、大纲、实体与设定，纪元内逐字不变；
//   - 弧层：纪元内每次提交写定了哪一章、确立或改变了哪些设定，只追加；
//   - 本章层：任务另需、前两层没有的内容，如上一章正文、长线进度。
//
// 纪元是同一故事弧里只有写章提交的一段历史：规划、用户修改与方向、规则的变化都开启新纪元，
// 所以全书层加上弧层就是任务时刻的作品状态，不会有过时的设定。

// Epoch 是全书层与弧层的来源：Base 是纪元起点的作品内容，Changes 是此后按版本先后的提交。
type Epoch struct {
	Base    ProjectContent
	Changes []model.ChangeSet
}

// StoryBook 是全书层。大纲不标是否已写：写到哪由弧层与本章层的全书规模说明。
type StoryBook struct {
	Compass  *narrative.CompassView `json:"compass,omitempty"`
	Outline  []narrative.VolumeView `json:"outline,omitempty"`
	Entities []narrative.EntityView `json:"entities,omitempty"`
	Facts    []narrative.FactView   `json:"facts,omitempty"`
}

// StoryRecord 是弧层的一条记录：一次提交写定了哪一章，确立、改变或撤销了哪些设定。正文
// 不在记录里，需要的由本章层给出。
type StoryRecord struct {
	Chapter  int                  `json:"chapter,omitempty"`
	Title    string               `json:"title,omitempty"`
	Revised  bool                 `json:"revised,omitempty"` // 改写已写的章
	Entities []RecordEntity       `json:"entities,omitempty"`
	Facts    []narrative.FactView `json:"facts,omitempty"`
	Removed  []narrative.FactRef  `json:"removed_facts,omitempty"`
}

// RecordEntity 是一次提交新建或修改的实体；改了名的带上原名，全书层里还是原名。
type RecordEntity struct {
	narrative.EntityView
	RenamedFrom string `json:"renamed_from,omitempty"`
}

// EpochArc 是任务所在的故事弧；规划任务看全书走向，不分层。
func EpochArc(content ProjectContent, kind model.OperationKind, task json.RawMessage) (string, bool, error) {
	input, err := model.DecodeTaskInput(kind, task)
	if err != nil {
		return "", false, err
	}
	return epochArc(content, input)
}

func epochArc(content ProjectContent, input model.TaskInput) (string, bool, error) {
	manuscriptPlan := func(chapterID string) string {
		for _, chapter := range content.Manuscript {
			if chapter.ID == chapterID {
				return chapter.PlanNodeID
			}
		}
		return ""
	}
	var planID string
	switch input := input.(type) {
	case *model.WriteChapterInput:
		planID = input.ChapterPlanID
	case *model.RewriteChapterInput:
		planID = input.ChapterPlanID
	case *model.ReworkChapterInput:
		planID = input.ChapterPlanID
	case *model.ReviseCanonInput:
		planID = manuscriptPlan(input.ChapterID)
	case *model.ReviewRangeInput:
		planID = manuscriptPlan(input.ChapterIDs[0])
	default:
		return "", false, nil
	}
	node, ok := model.IndexPlan(content.Plan)[planID]
	if !ok {
		return "", false, fmt.Errorf("context dependency %q does not exist: %w", planRef(planID).Key(), model.ErrInvalid)
	}
	return node.ParentID, true, nil
}

// Continues 判断一次提交能否留在 arc 的纪元里：它出自创作任务，只写正文、设定与实体，
// 不删正文与实体，正文都属于 arc。用户的修改、撤销与回退不出自任务，开启新纪元。
// plan 是任务时刻的大纲：往回找纪元时先遇到规划提交就停，扫过的提交都在同一份大纲下。
func Continues(change model.ChangeSet, arc string, plan []model.PlanNode) (bool, error) {
	if change.OperationID == "" {
		return false, nil
	}
	plans := model.IndexPlan(plan)
	for _, patch := range change.Patches {
		switch patch.Document.Kind {
		case model.DocumentCanon:
		case model.DocumentEntity:
			if patch.Operation != model.PatchPut {
				return false, nil
			}
		case model.DocumentManuscript:
			if patch.Operation != model.PatchPut {
				return false, nil
			}
			var chapter model.ManuscriptChapter
			if err := json.Unmarshal(patch.Content, &chapter); err != nil {
				return false, fmt.Errorf("decode manuscript %q: %w", patch.Document.ID, err)
			}
			if plans[chapter.PlanNodeID].ParentID != arc {
				return false, nil
			}
		default:
			return false, nil
		}
	}
	return true, nil
}

// EpochStart 是纪元在 changes 里的起点：从最早的提交累计记录的体量，超过上限就从超出的
// 那次提交重新开始，弧层因此有界。
func EpochStart(changes []model.ChangeSet) int {
	start, used := 0, 0
	for i, change := range changes {
		size := 0
		for _, patch := range change.Patches {
			if patch.Document.Kind != model.DocumentManuscript {
				size += utf8.RuneCount(patch.Content)
			}
		}
		if i > start && used+size > defaultPolicy.Records {
			start, used = i, 0
		}
		used += size
	}
	return start
}

// sharedLayers 先装配全书层和弧层，标记已展示的文档并计入本章预算。
func (s *selector) sharedLayers(story *narrative.Story, plan []model.PlanNode, epoch Epoch, arc string, policy contextPolicy) (*StoryBook, []StoryRecord, map[string]bool, error) {
	book, err := bookSelection(epoch.Base, arc, policy)
	if err != nil {
		return nil, nil, nil, err
	}
	records, err := renderRecords(story, plan, epoch)
	if err != nil {
		return nil, nil, nil, err
	}
	shown := make(map[string]bool)
	see := func(ref model.DocumentRef) {
		key := ref.Key()
		if document, ok := s.documents[key]; ok && !shown[key] {
			shown[key] = true
			s.commit([]ContextDocument{document})
		}
	}
	for _, document := range book.Documents {
		see(document.Ref)
	}
	for _, change := range epoch.Changes {
		for _, patch := range change.Patches {
			if patch.Operation == model.PatchPut && patch.Document.Kind != model.DocumentManuscript {
				see(patch.Document)
			}
		}
	}
	return renderBook(epoch.Base.story(), book), records, shown, nil
}

func bookSelection(base ProjectContent, arc string, policy contextPolicy) (selection, error) {
	s, err := newSelector(base, policy.Book)
	if err != nil {
		return selection{}, err
	}
	anchor := -1
	var targets []model.DocumentRef
	for index, node := range s.chapters {
		if node.ParentID == arc {
			if anchor < 0 {
				anchor = index
			}
			targets = append(targets, planRef(node.ID))
		}
	}
	if anchor < 0 {
		return selection{}, fmt.Errorf("arc %q has no chapters at revision %d: %w", arc, base.Revision, model.ErrInvalid)
	}
	if err := s.assemble(focus{anchor: anchor, targets: targets, book: true}, policy); err != nil {
		return selection{}, err
	}
	return s.result(), nil
}

func renderBook(story *narrative.Story, book selection) *StoryBook {
	byKind := make(map[model.DocumentKind][]string)
	for _, document := range book.Documents {
		byKind[document.Ref.Kind] = append(byKind[document.Ref.Kind], document.Ref.ID)
	}
	view := &StoryBook{
		Outline:  story.Outline(byKind[model.DocumentPlan]),
		Entities: story.Entities(byKind[model.DocumentEntity]),
		Facts:    story.Facts(byKind[model.DocumentCanon]),
	}
	if len(byKind[model.DocumentCompass]) > 0 {
		view.Compass = story.Direction()
	}
	for v := range view.Outline {
		for a := range view.Outline[v].Arcs {
			for c := range view.Outline[v].Arcs[a].Chapters {
				view.Outline[v].Arcs[a].Chapters[c].Written = false
			}
		}
	}
	return view
}

// renderRecords 按提交时的内容渲染弧层；撤销的设定按它最后的内容指称，改名的实体带上
// 原名。事实的主体名与章号取自任务时刻的作品：纪元内没有规划，章号不变；名字是当前的
// 本名，与改名记录对得上。
func renderRecords(story *narrative.Story, plan []model.PlanNode, epoch Epoch) ([]StoryRecord, error) {
	chapters := model.ChapterPlansInOrder(plan)
	numbers := make(map[string]int, len(chapters))
	for index, node := range chapters {
		numbers[node.ID] = index + 1
	}
	plans := model.IndexPlan(plan)
	facts := make(map[string]model.CanonFact, len(epoch.Base.Canon))
	for _, fact := range epoch.Base.Canon {
		facts[fact.ID] = fact
	}
	entities := make(map[string]model.Entity, len(epoch.Base.Entities))
	for _, entity := range epoch.Base.Entities {
		entities[entity.ID] = entity
	}
	written := make(map[string]bool, len(epoch.Base.Manuscript))
	for _, chapter := range epoch.Base.Manuscript {
		written[chapter.ID] = true
	}
	records := make([]StoryRecord, 0, len(epoch.Changes))
	for _, change := range epoch.Changes {
		var record StoryRecord
		for _, patch := range change.Patches {
			switch patch.Document.Kind {
			case model.DocumentManuscript:
				var chapter model.ManuscriptChapter
				if err := json.Unmarshal(patch.Content, &chapter); err != nil {
					return nil, fmt.Errorf("decode manuscript %q: %w", patch.Document.ID, err)
				}
				record.Chapter, record.Title, record.Revised = numbers[chapter.PlanNodeID], plans[chapter.PlanNodeID].Title, written[chapter.ID]
				written[chapter.ID] = true
			case model.DocumentEntity:
				var entity model.Entity
				if err := json.Unmarshal(patch.Content, &entity); err != nil {
					return nil, fmt.Errorf("decode entity %q: %w", patch.Document.ID, err)
				}
				view := RecordEntity{EntityView: narrative.EntityView{Name: entity.Name, Kind: entity.Kind, Aliases: entity.Aliases}}
				if before, ok := entities[entity.ID]; ok && before.Name != entity.Name {
					view.RenamedFrom = before.Name
				}
				entities[entity.ID] = entity
				record.Entities = append(record.Entities, view)
			case model.DocumentCanon:
				if patch.Operation != model.PatchPut {
					removed := story.FactOf(facts[patch.Document.ID])
					record.Removed = append(record.Removed, narrative.FactRef{Subject: removed.Subject, Predicate: removed.Predicate, Chapter: removed.Chapter})
					continue
				}
				var fact model.CanonFact
				if err := json.Unmarshal(patch.Content, &fact); err != nil {
					return nil, fmt.Errorf("decode fact %q: %w", patch.Document.ID, err)
				}
				facts[fact.ID] = fact
				record.Facts = append(record.Facts, story.FactOf(fact))
			}
		}
		records = append(records, record)
	}
	return records, nil
}
