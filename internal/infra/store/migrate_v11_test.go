package store

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

// v11 → v12（D98）：没展开到章的卷与故事弧在历史里改记为罗盘的走向，只改了它们的版本也有
// 一版罗盘；展开前的内容挪到展开的版本；罗盘去掉收官承诺；写到收官承诺的书标出终章弧。
func TestMigrateV11MovesIntentionsIntoTheRoadmap(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ainovel.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	target := model.AuthorityTarget{Kind: model.AuthorityProject, ID: "legacy-book"}
	compassRef := model.DocumentRef{Kind: model.DocumentCompass, ID: model.SingletonDocumentID}
	plan := func(node model.PlanNode) model.Patch {
		content, _ := json.Marshal(node)
		return model.Patch{Document: model.DocumentRef{Kind: model.DocumentPlan, ID: node.ID}, Operation: model.PatchPut, Content: content}
	}
	chapter := func(id, arc string, order int) model.Patch {
		return plan(model.PlanNode{ID: id, Kind: model.PlanChapter, ParentID: arc, Order: order, Title: id, Summary: "s", Turn: "转折"})
	}
	compass := func(raw string) model.Patch {
		return model.Patch{Document: compassRef, Operation: model.PatchPut, Content: json.RawMessage(raw)}
	}
	v2 := model.PlanNode{ID: "v2", Kind: model.PlanVolume, Order: 2, Title: "北上", Summary: "寻人"}
	a2 := model.PlanNode{ID: "a2", Kind: model.PlanArc, ParentID: "v1", Order: 2, Title: "渡口", Summary: "最后一封"}
	changes := [][]model.Patch{
		{
			{Document: model.DocumentRef{Kind: model.DocumentIntent, ID: "root"}, Operation: model.PatchPut, Content: json.RawMessage(`{"premise":"雨夜来信"}`)},
			compass(`{"ending":"送完最后一封信","threads":[{"id":"t1","name":"信","question":"能否送到"}],"scale_max":300,"final":0}`),
			plan(model.PlanNode{ID: "v1", Kind: model.PlanVolume, Order: 1, Title: "余信", Summary: "托付"}),
			plan(model.PlanNode{ID: "a1", Kind: model.PlanArc, ParentID: "v1", Order: 1, Title: "启程", Summary: "上路"}),
			chapter("c1", "a1", 1), chapter("c2", "a1", 2),
			plan(a2), plan(v2),
			plan(model.PlanNode{ID: "a3", Kind: model.PlanArc, ParentID: "v2", Order: 3, Title: "雪原", Summary: "迷途"}),
		},
		{plan(model.PlanNode{ID: "v2", Kind: model.PlanVolume, Order: 2, Title: "南下", Summary: "寻人"})},
		{chapter("c3", "a2", 3), compass(`{"ending":"送完最后一封信","threads":[{"id":"t1","name":"信","question":"能否送到"}],"scale_max":300,"final":3}`)},
	}
	for i, patches := range changes {
		if _, err := commitTestProposal(ctx, s, testChange("legacy-"+string(rune('a'+i)), target, model.Revision(i), patches...)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	markSchemaVersion(t, path, 11)

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	defer s.Close()
	if _, err := os.Stat(path + ".v11.bak"); err != nil {
		t.Fatalf("backup before migrating: %v", err)
	}
	roadmapAt := func(revision model.Revision) []string {
		t.Helper()
		version, err := s.GetDocument(ctx, target, compassRef, revision)
		if err != nil {
			t.Fatal(err)
		}
		var compass map[string]json.RawMessage
		if err := json.Unmarshal(version.Content, &compass); err != nil || compass["final"] != nil || compass["scale_max"] != nil {
			t.Fatalf("compass@%d = %s, %v", revision, version.Content, err)
		}
		var roadmap []string
		_ = json.Unmarshal(compass["roadmap"], &roadmap)
		return roadmap
	}
	planAt := func(revision model.Revision) map[string]model.PlanNode {
		t.Helper()
		versions, err := s.ListDocuments(ctx, target, model.DocumentPlan, revision)
		if err != nil {
			t.Fatal(err)
		}
		nodes := make(map[string]model.PlanNode, len(versions))
		for _, version := range versions {
			var node model.PlanNode
			if err := json.Unmarshal(version.Content, &node); err != nil {
				t.Fatal(err)
			}
			nodes[version.Document.ID] = node
		}
		return nodes
	}
	for revision, want := range map[model.Revision][]string{
		1: {"渡口：最后一封", "北上：寻人", "雪原：迷途"},
		2: {"渡口：最后一封", "南下：寻人", "雪原：迷途"},
		3: {"南下：寻人", "雪原：迷途"},
	} {
		if got := roadmapAt(revision); !slices.Equal(got, want) {
			t.Fatalf("roadmap@%d = %q, want %q", revision, got, want)
		}
	}
	first, current := planAt(1), planAt(3)
	if _, ok := first["a2"]; ok || len(first) != 4 {
		t.Fatalf("plan@1 holds only what is laid out to its chapters: %v", slices.Sorted(maps.Keys(first)))
	}
	if arc := current["a2"]; len(current) != 6 || !arc.Finale || arc.Title != a2.Title || current["a1"].Finale {
		t.Fatalf("plan@3 = %+v", current)
	}
	// 每个版本的变更集都还在、都有内容：只改了待展开卷的那次变更现在改的是走向。
	for revision := model.Revision(1); revision <= 3; revision++ {
		changeSet, err := s.GetChangeSetByRevision(ctx, target, revision)
		if err != nil {
			t.Fatalf("change set@%d: %v", revision, err)
		}
		if revision == 2 && (len(changeSet.Patches) != 1 || changeSet.Patches[0].Document != compassRef) {
			t.Fatalf("change set@2 = %+v", changeSet.Patches)
		}
	}
	summaries, err := s.ListProjectSummaries(ctx, operationTime())
	if err != nil || len(summaries) != 1 || !summaries[0].Closed || summaries[0].Planned != 3 {
		t.Fatalf("summaries = %+v, %v", summaries, err)
	}
}
