package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
)

func TestValidateDocumentContentRejectsUnknownFields(t *testing.T) {
	content := json.RawMessage(`{"premise":"凡人修仙","surprise":"silent drift"}`)
	err := ValidateDocumentContent(DocumentRef{Kind: DocumentIntent, ID: "root"}, content)
	if err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestValidateDocumentContentRequiresStableID(t *testing.T) {
	content := json.RawMessage(`{"id":"arc-2","kind":"arc","parent_id":"volume-1","order":1,"title":"入门","summary":"进入宗门"}`)
	err := ValidateDocumentContent(DocumentRef{Kind: DocumentPlan, ID: "arc-1"}, content)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("error = %v, want ErrInvalid", err)
	}
}

func TestManuscriptRejectsDuplicateBlockID(t *testing.T) {
	chapter := ManuscriptChapter{
		ID: "chapter-1", PlanNodeID: "chapter-plan-1", Number: 1, Author: AuthorAI,
		Blocks: []ManuscriptBlock{{ID: "p-1", Text: "第一段"}, {ID: "p-1", Text: "第二段"}},
	}
	if err := chapter.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("error = %v, want ErrInvalid", err)
	}
}

func TestDocumentDependenciesIncludeStableParentAndPlan(t *testing.T) {
	planContent := json.RawMessage(`{
		"id":"chapter-plan-1",
		"kind":"chapter","turn":"转折",
		"parent_id":"arc-1",
		"order":1,
		"title":"山门",
		"summary":"抵达山门",
		"depends_on":[{"kind":"canon","id":"hero-origin"}]
	}`)
	dependencies, err := DocumentDependencies(DocumentRef{Kind: DocumentPlan, ID: "chapter-plan-1"}, planContent)
	if err != nil {
		t.Fatalf("dependencies: %v", err)
	}
	keys := make([]string, len(dependencies))
	for i, dependency := range dependencies {
		keys[i] = dependency.Key()
	}
	if want := []string{"canon:hero-origin", "plan:arc-1"}; !slices.Equal(keys, want) {
		t.Fatalf("dependencies = %v, want %v", keys, want)
	}
}

// 蓝图的提交契约（D98）：规划在末尾追加章节，或在故事到了终点时标出终章弧收官；交给 AI 时
// 没有任何篇幅数字可守，固定篇幅时写到用户章数的那次规划收官；罗盘只能由规划任务修改。
func TestValidateBlueprint(t *testing.T) {
	chapters := func(ids ...int) []PlanNode {
		var nodes []PlanNode
		for _, n := range ids {
			nodes = append(nodes, PlanNode{ID: fmt.Sprintf("chapter-%d", n), Kind: PlanChapter, Turn: "转折", ParentID: "arc-1", Order: n, Title: "章", Summary: "推进"})
		}
		return nodes
	}
	upTo := func(from, to int) []int {
		var ids []int
		for n := from; n <= to; n++ {
			ids = append(ids, n)
		}
		return ids
	}
	arc := func(finale bool) PlanNode {
		return PlanNode{ID: "arc-1", Kind: PlanArc, ParentID: "volume-1", Order: 1, Title: "弧", Summary: "推进", Finale: finale}
	}
	put := func(t *testing.T, ref DocumentRef, value any) Patch {
		t.Helper()
		content, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return Patch{Document: ref, Operation: PatchPut, Content: content}
	}
	plans := func(t *testing.T, ids ...int) []Patch {
		var patches []Patch
		for _, node := range chapters(ids...) {
			patches = append(patches, put(t, DocumentRef{Kind: DocumentPlan, ID: node.ID}, node))
		}
		return patches
	}
	finale := func(t *testing.T) Patch { return put(t, DocumentRef{Kind: DocumentPlan, ID: "arc-1"}, arc(true)) }
	compass := func(t *testing.T) Patch {
		return put(t, DocumentRef{Kind: DocumentCompass, ID: SingletonDocumentID}, Compass{Ending: "称帝", Roadmap: []string{"称王：先取北境"}})
	}
	extend := func(t *testing.T, fixed, existing int) Operation {
		input, err := json.Marshal(RevisePlanInput{FixedChapters: fixed, ExistingChapters: existing})
		if err != nil {
			t.Fatal(err)
		}
		return Operation{Kind: OperationRevisePlan, Input: input}
	}
	develop := func(t *testing.T) Operation {
		input, err := json.Marshal(DevelopPlanInput{})
		if err != nil {
			t.Fatal(err)
		}
		return Operation{Kind: OperationDevelopPlan, Input: input}
	}
	blueprint := func(compass *Compass, nodes ...PlanNode) story {
		s := story{plans: make(map[string]PlanNode), compass: compass}
		for _, node := range nodes {
			s.plans[node.ID] = node
		}
		return s
	}
	base := blueprint(&Compass{Ending: "称帝"}, append(chapters(1, 2, 3), arc(false))...)
	unbounded := blueprint(nil, append(chapters(1, 2, 3), arc(false))...)
	open := func(t *testing.T) Operation { return extend(t, 0, 3) }
	fixedSix := func(t *testing.T) Operation { return extend(t, 6, 3) }
	chapterOp, _ := json.Marshal(WriteChapterInput{ChapterPlanID: "chapter-1"})
	write := func(*testing.T) Operation { return Operation{Kind: OperationWriteChapter, Input: chapterOp} }
	for _, c := range []struct {
		name      string
		operation func(*testing.T) Operation
		base      story
		patches   func(*testing.T) []Patch
		ok        bool
	}{
		// 章数由规划者决定（D67），篇幅交给 AI 时没有上界：书写多长由故事走到哪里决定。
		{"open phase appends as many as it sees fit", open, base,
			func(t *testing.T) []Patch { return plans(t, 4, 5, 6, 7, 8, 9) }, true},
		{"open phase may append a single chapter", open, base,
			func(t *testing.T) []Patch { return plans(t, 4) }, true},
		{"open phase has no length bound", open, base,
			func(t *testing.T) []Patch { return plans(t, upTo(4, 400)...) }, true},
		{"open phase must append at least one chapter", open, base,
			func(t *testing.T) []Patch { return plans(t, 3) }, false},
		// 收官是标出终章弧，不是声明章数。
		{"the finale closes with new chapters", open, base,
			func(t *testing.T) []Patch { return append(plans(t, 4, 5), finale(t)) }, true},
		{"the finale may close on the existing chapters", open, base,
			func(t *testing.T) []Patch { return []Patch{finale(t)} }, true},
		{"the first plan may close a short story", develop, blueprint(nil),
			func(t *testing.T) []Patch {
				return append(plans(t, 1, 2), put(t, DocumentRef{Kind: DocumentPlan, ID: "arc-1"}, arc(true)), compass(t))
			}, true},
		// 固定篇幅是用户的数字：蓝图不超过它，写到它的那次规划收官，此前不收官。
		{"fixed length allows any count up to it", fixedSix, unbounded,
			func(t *testing.T) []Patch { return plans(t, 4) }, true},
		{"fixed length closes when the plan reaches it", fixedSix, unbounded,
			func(t *testing.T) []Patch { return append(plans(t, 4, 5, 6), finale(t)) }, true},
		{"fixed length must close at its last chapter", fixedSix, unbounded,
			func(t *testing.T) []Patch { return plans(t, 4, 5, 6) }, false},
		{"fixed length cannot close early", fixedSix, unbounded,
			func(t *testing.T) []Patch { return append(plans(t, 4), finale(t)) }, false},
		{"fixed length cannot be passed", fixedSix, unbounded,
			func(t *testing.T) []Patch { return append(plans(t, 4, 5, 6, 7), finale(t)) }, false},
		{"fixed length must append a chapter", fixedSix, unbounded,
			func(t *testing.T) []Patch { return plans(t, 3) }, false},
		{"fixed length planning writes the compass", fixedSix, unbounded,
			func(t *testing.T) []Patch { return append(plans(t, 4), compass(t)) }, true},
		{"only planning tasks may change the compass", write, base,
			func(t *testing.T) []Patch { return []Patch{compass(t)} }, false},
		{"non-planning tasks cannot add chapter nodes", write, base,
			func(t *testing.T) []Patch { return plans(t, 4) }, false},
		{"non-planning tasks may edit existing nodes", write, base,
			func(t *testing.T) []Patch { return plans(t, 3) }, true},
		{"planning may not remove chapter nodes", open, base,
			func(t *testing.T) []Patch {
				return []Patch{{Document: DocumentRef{Kind: DocumentPlan, ID: "chapter-3"}, Operation: PatchDelete}, finale(t)}
			}, false},
		{"deleting the compass keeps a node named root", open,
			blueprint(&Compass{Ending: "称帝"}, append(chapters(1, 2), PlanNode{ID: "root", Kind: PlanChapter, Turn: "转折", ParentID: "arc-1", Order: 3, Title: "章", Summary: "推进"})...),
			func(t *testing.T) []Patch {
				return append(plans(t, 4, 5, 6), Patch{Document: DocumentRef{Kind: DocumentCompass, ID: SingletonDocumentID}, Operation: PatchDelete}, compass(t))
			}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			patches := c.patches(t)
			projected := blueprint(c.base.compass, slices.Collect(maps.Values(c.base.plans))...)
			for _, patch := range patches {
				switch {
				case patch.Document.Kind == DocumentCompass && patch.Operation == PatchDelete:
					projected.compass = nil
				case patch.Operation == PatchDelete:
					delete(projected.plans, patch.Document.ID)
				case patch.Document.Kind == DocumentCompass:
					projected.compass = new(Compass)
					if err := json.Unmarshal(patch.Content, projected.compass); err != nil {
						t.Fatal(err)
					}
				default:
					var node PlanNode
					if err := json.Unmarshal(patch.Content, &node); err != nil {
						t.Fatal(err)
					}
					projected.plans[node.ID] = node
				}
			}
			operation := c.operation(t)
			input, err := DecodeTaskInput(operation.Kind, operation.Input)
			if err != nil {
				t.Fatal(err)
			}
			err = validateBlueprint(input, c.base, projected, patches)
			if c.ok && err != nil {
				t.Fatalf("rejected: %v", err)
			}
			if !c.ok && !errors.Is(err, ErrInvalid) {
				t.Fatalf("error = %v, want ErrInvalid", err)
			}
		})
	}
}

// 规划输入不带章数（D67）：扩窗要有已写基础，固定篇幅时还得留有余地。
func TestPlanInputsValidateRequest(t *testing.T) {
	for _, c := range []struct {
		input TaskInput
		ok    bool
	}{
		{DevelopPlanInput{}, true},
		{DevelopPlanInput{FixedChapters: 2}, true},
		{DevelopPlanInput{FixedChapters: -1}, false},
		{RevisePlanInput{ExistingChapters: 3}, true},
		{RevisePlanInput{FixedChapters: 5, ExistingChapters: 3}, true},
		{RevisePlanInput{}, false},
		{RevisePlanInput{FixedChapters: 3, ExistingChapters: 3}, false},
	} {
		if err := c.input.Validate(); (err == nil) != c.ok {
			t.Fatalf("%+v validate = %v, want ok %v", c.input, err, c.ok)
		}
	}
}

func TestCompassValidateAndNeverDependency(t *testing.T) {
	for _, c := range []struct {
		compass Compass
		ok      bool
	}{
		// 罗盘只装方向（D98）：终局必有，走向逐段不空、不重复。
		{Compass{Ending: "称帝"}, true},
		{Compass{Roadmap: []string{"称王：先取北境"}}, false},
		{Compass{Ending: "称帝", Roadmap: []string{"称王：先取北境", "称帝：南下"}}, true},
		{Compass{Ending: "称帝", Roadmap: []string{"称王：先取北境", "称王：先取北境"}}, false},
		{Compass{Ending: "称帝", Roadmap: []string{" "}}, false},
		// 长线（D91）：每条有问题，ID 与短名各不相同。
		{Compass{Ending: "称帝", Threads: []StoryThread{{ID: "t1", Name: "王位", Question: "能否称帝"}, {ID: "t2", Name: "旧债", Question: "父仇谁报"}}}, true},
		{Compass{Ending: "称帝", Threads: []StoryThread{{ID: "t1", Name: "王位"}}}, false},
		{Compass{Ending: "称帝", Threads: []StoryThread{{ID: "t1", Question: "能否称帝"}}}, false},
		{Compass{Ending: "称帝", Threads: []StoryThread{{ID: "t1", Name: "王位", Question: "能否称帝"}, {ID: "t2", Name: "王位", Question: "父仇谁报"}}}, false},
		{Compass{Ending: "称帝", Threads: []StoryThread{{ID: "t1", Name: "王位", Question: "能否称帝"}, {ID: "t1", Name: "旧债", Question: "父仇谁报"}}}, false},
	} {
		if err := c.compass.Validate(); (err == nil) != c.ok {
			t.Fatalf("%+v validate = %v, want ok %v", c.compass, err, c.ok)
		}
	}
	node := PlanNode{ID: "chapter-1", Kind: PlanChapter, Turn: "转折", ParentID: "arc-1", Title: "章", Summary: "推进",
		DependsOn: []DocumentRef{{Kind: DocumentCompass, ID: SingletonDocumentID}}}
	if err := node.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("compass dependency error = %v, want ErrInvalid", err)
	}
}

// 蓝图的形状（D98）：只装展开到章的结构；终章弧只在故事弧上，是最后一个故事弧，全书末章在它
// 里面。对所有作者成立，用户的直接修改也一样。
func TestPlanShape(t *testing.T) {
	volume := func(id string, order int) PlanNode {
		return PlanNode{ID: id, Kind: PlanVolume, Order: order, Title: "卷" + id, Summary: "阶段"}
	}
	arc := func(id, parent string, order int, finale bool) PlanNode {
		return PlanNode{ID: id, Kind: PlanArc, ParentID: parent, Order: order, Title: "弧" + id, Summary: "推进", Finale: finale}
	}
	chapter := func(id, parent string, order int) PlanNode {
		return PlanNode{ID: id, Kind: PlanChapter, ParentID: parent, Order: order, Title: "章" + id, Summary: "推进", Turn: "转折"}
	}
	shape := func(nodes ...PlanNode) story {
		s := story{plans: make(map[string]PlanNode)}
		for _, node := range nodes {
			s.plans[node.ID] = node
		}
		return s
	}
	for _, c := range []struct {
		name string
		plan story
		ok   bool
	}{
		{"an open plan laid out to chapters", shape(volume("v1", 1), arc("a1", "v1", 1, false), chapter("c1", "a1", 1)), true},
		{"a closed plan ends in its finale", shape(volume("v1", 1), arc("a1", "v1", 1, false), chapter("c1", "a1", 1),
			arc("a2", "v1", 2, true), chapter("c2", "a2", 2)), true},
		{"an arc without chapters is an intention, not structure", shape(volume("v1", 1), arc("a1", "v1", 1, false), chapter("c1", "a1", 1),
			arc("a2", "v1", 2, false)), false},
		{"a volume without arcs is an intention, not structure", shape(volume("v1", 1), arc("a1", "v1", 1, false), chapter("c1", "a1", 1),
			volume("v2", 2)), false},
		{"the finale is the last arc", shape(volume("v1", 1), arc("a1", "v1", 1, true), chapter("c1", "a1", 1),
			arc("a2", "v1", 2, false), chapter("c2", "a2", 2)), false},
		{"the last chapter is in the finale", shape(volume("v1", 1), arc("a1", "v1", 1, false), chapter("c1", "a1", 1),
			arc("a2", "v1", 2, true), chapter("c2", "a2", 2), chapter("c3", "a1", 3)), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := c.plan.validatePlanShape()
			if c.ok && err != nil {
				t.Fatalf("rejected: %v", err)
			}
			if !c.ok && !errors.Is(err, ErrStructuralConflict) {
				t.Fatalf("error = %v, want ErrStructuralConflict", err)
			}
		})
	}
	for _, kind := range []PlanNodeKind{PlanVolume, PlanChapter} {
		node := PlanNode{ID: "n", Kind: kind, ParentID: "p", Title: "节点", Summary: "推进", Finale: true}
		if kind == PlanVolume {
			node.ParentID = ""
		} else {
			node.Turn = "转折"
		}
		if err := node.Validate(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s finale error = %v, want ErrInvalid", kind, err)
		}
	}
}

// 转折（D92）是章节计划的一部分：章必有，卷、弧没有。
func TestOnlyChapterPlansCarryATurn(t *testing.T) {
	for _, c := range []struct {
		node PlanNode
		ok   bool
	}{
		{PlanNode{ID: "c", Kind: PlanChapter, ParentID: "a", Title: "章", Summary: "推进", Turn: "钥匙开了门"}, true},
		{PlanNode{ID: "c", Kind: PlanChapter, ParentID: "a", Title: "章", Summary: "推进", Turn: " "}, false},
		{PlanNode{ID: "a", Kind: PlanArc, ParentID: "v", Title: "弧", Summary: "推进"}, true},
		{PlanNode{ID: "a", Kind: PlanArc, ParentID: "v", Title: "弧", Summary: "推进", Turn: "钥匙开了门"}, false},
	} {
		if err := c.node.Validate(); (err == nil) != c.ok {
			t.Fatalf("%+v validate = %v, want ok %v", c.node, err, c.ok)
		}
	}
}

func TestChapterPlansInOrderSortsByOrderThenID(t *testing.T) {
	plan := []PlanNode{
		{ID: "c", Kind: PlanChapter, Turn: "转折", Order: 2}, {ID: "arc", Kind: PlanArc},
		{ID: "b", Kind: PlanChapter, Turn: "转折", Order: 1}, {ID: "a", Kind: PlanChapter, Turn: "转折", Order: 2},
	}
	var ids []string
	for _, node := range ChapterPlansInOrder(plan) {
		ids = append(ids, node.ID)
	}
	if !slices.Equal(ids, []string{"b", "a", "c"}) {
		t.Fatalf("order = %v", ids)
	}
}
