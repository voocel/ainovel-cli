package prompt

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/domain/narrative"
)

// 工具 Schema 与宿主解码的结构体是两份手工维护的真理源。宿主按严格模式解码工具参数：
// Schema 公开了结构体没有的字段，模型照 Schema 填写就会被硬拒——连撞到提交保护停机。
// 这条检查按每个 Worker 的实际 Schema 逐路径比对 json tag，不需要人工登记的映射。
func TestToolSchemaFieldsAreDecodable(t *testing.T) {
	definitions := BuiltinCapabilities()
	submission := append(jsonFields(narrative.Submission{}), "reason")
	cases := []struct {
		tool, path string
		fields     []string
	}{
		{ToolAuthorityRead, "", jsonFields(narrative.Query{})},
		{ToolWorkspacePutChapter, "chapter", jsonFields(narrative.ChapterDraft{})},
		{ToolWorkspacePutChapter, "chapter.blocks[]", jsonFields(model.ManuscriptBlock{})},
		{ToolWorkspacePutReview, "findings[]", jsonFields(narrative.Finding{})},
		{ToolVerdictSubmit, "checks[]", jsonFields(model.RequirementCheck{})},
		{ToolProposalSubmit, "", submission},
		{ToolProposalSubmit, "compass", jsonFields(narrative.CompassEdit{})},
		{ToolProposalSubmit, "threads[]", jsonFields(narrative.ThreadEdit{})},
		{ToolProposalSubmit, "add_volumes[]", jsonFields(narrative.NewVolume{})},
		{ToolProposalSubmit, "add_arcs[]", jsonFields(narrative.NewArc{})},
		{ToolProposalSubmit, "add_chapters[]", jsonFields(narrative.NewChapter{})},
		{ToolProposalSubmit, "edit_volumes[]", jsonFields(narrative.VolumeRevision{})},
		{ToolProposalSubmit, "edit_arcs[]", jsonFields(narrative.ArcRevision{})},
		{ToolProposalSubmit, "edit_chapters[]", jsonFields(narrative.ChapterRevision{})},
		{ToolProposalSubmit, "entities[]", jsonFields(narrative.EntityEdit{})},
		{ToolProposalSubmit, "facts[]", jsonFields(narrative.FactEdit{})},
	}
	for _, definition := range definitions {
		for _, tool := range definition.Worker.Tools {
			var schema map[string]any
			if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
				t.Fatalf("%s schema: %v", tool.Name, err)
			}
			for _, c := range cases {
				if c.tool != tool.Name {
					continue
				}
				properties, err := schemaProperties(schema, c.path)
				if err != nil {
					continue // 该 Worker 不公开这条路径
				}
				for name := range properties {
					if !slices.Contains(c.fields, name) {
						t.Errorf("%s/%s/%s 公开了宿主不解码的字段 %s", definition.Worker.ID, c.tool, c.path, name)
					}
				}
			}
		}
	}
}

// jsonFields 取结构体解码的字段名，内嵌结构体的字段按 encoding/json 的规则提升上来。
func jsonFields(value any) []string {
	var names []string
	for _, field := range reflect.VisibleFields(reflect.TypeOf(value)) {
		if name := strings.Split(field.Tag.Get("json"), ",")[0]; name != "" && name != "-" {
			names = append(names, name)
		}
	}
	return names
}

// schemaProperties 沿 "a.b[]" 这样的路径取到目标对象的 properties。
func schemaProperties(schema map[string]any, path string) (map[string]any, error) {
	node := schema
	for _, segment := range strings.Split(path, ".") {
		if segment == "" {
			break
		}
		properties, ok := node["properties"].(map[string]any)
		if !ok {
			return nil, errSchemaPath(path, segment, "上一级没有 properties")
		}
		name, isArray := strings.CutSuffix(segment, "[]")
		child, ok := properties[name].(map[string]any)
		if !ok {
			return nil, errSchemaPath(path, segment, "schema 里没有这个字段")
		}
		if isArray {
			if child, ok = child["items"].(map[string]any); !ok {
				return nil, errSchemaPath(path, segment, "数组没有 items")
			}
		}
		node = child
	}
	properties, ok := node["properties"].(map[string]any)
	if !ok {
		return nil, errSchemaPath(path, path, "目标不是带 properties 的对象")
	}
	return properties, nil
}

type schemaPathError struct{ path, segment, reason string }

func (e schemaPathError) Error() string {
	return "路径 " + e.path + " 在 " + e.segment + " 处断开：" + e.reason
}

func errSchemaPath(path, segment, reason string) error {
	return schemaPathError{path, segment, reason}
}

// 主编的 propose_change 同理（D77）：Schema 的每条路径都要能解码进 narrative.Edit。
func TestChangeSchemaFieldsAreDecodable(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal(ChangeSchema(), &schema); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path   string
		fields []string
	}{
		{"", append(jsonFields(narrative.Edit{}), "reason")},
		{"add_volumes[]", jsonFields(narrative.NewVolume{})},
		{"add_arcs[]", jsonFields(narrative.NewArc{})},
		{"add_chapters[]", jsonFields(narrative.NewChapter{})},
		{"edit_volumes[]", jsonFields(narrative.VolumeRevision{})},
		{"edit_arcs[]", jsonFields(narrative.ArcRevision{})},
		{"edit_chapters[]", jsonFields(narrative.ChapterRevision{})},
		{"entities[]", jsonFields(narrative.EntityEdit{})},
		{"facts[]", jsonFields(narrative.FactEdit{})},
		{"remove_facts[]", jsonFields(narrative.FactRef{})},
		{"threads[]", jsonFields(narrative.ThreadEdit{})},
		{"intent", jsonFields(narrative.IntentEdit{})},
		{"locks[]", jsonFields(narrative.LockEdit{})},
	}
	for _, c := range cases {
		properties, err := schemaProperties(schema, c.path)
		if err != nil {
			t.Fatal(err)
		}
		for name := range properties {
			if !slices.Contains(c.fields, name) {
				t.Errorf("propose_change/%s 公开了宿主不解码的字段 %s", c.path, name)
			}
		}
	}
}
