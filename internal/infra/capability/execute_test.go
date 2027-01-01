package capability

import (
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
	"github.com/voocel/litellm"
)

// 动态尾部按层分成几条用户消息（D100）：书级规则与全书层一条、弧层每条记录一条、本章层与
// 任务一条；缓存断点在最后一条记录上，拼起来就是原文加续跑说明。
func TestContextMessagesBreakAfterTheSharedLayers(t *testing.T) {
	lines := []string{
		`{"layer":"project_rules"}`,
		`{"layer":"` + prompt.LayerStoryBook + `"}`,
		`{"layer":"` + prompt.LayerStoryRecord + `","content":{"chapter":1}}`,
		`{"layer":"` + prompt.LayerStoryRecord + `","content":{"chapter":2}}`,
		`{"layer":"story_context"}`,
		`{"layer":"operation_task"}`,
	}
	messages, err := contextMessages(strings.Join(lines, "\n"), "\n续跑")
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	var cached []int
	for i, message := range messages {
		text := message.Blocks[0].(litellm.TextBlock)
		texts = append(texts, text.Text)
		if text.Cache != nil {
			cached = append(cached, i)
		}
	}
	want := []string{lines[0] + "\n" + lines[1], lines[2], lines[3], lines[4] + "\n" + lines[5] + "\n续跑"}
	if strings.Join(texts, "|") != strings.Join(want, "|") || len(cached) != 1 || cached[0] != 2 {
		t.Fatalf("messages = %q, cached = %v", texts, cached)
	}
	// 不分层的任务没有共用段：整段一条，不带断点。
	unlayered, err := contextMessages(`{"layer":"story_context"}`+"\n"+`{"layer":"operation_task"}`, "")
	if err != nil || len(unlayered) != 1 || unlayered[0].Blocks[0].(litellm.TextBlock).Cache != nil {
		t.Fatalf("unlayered = %+v, %v", unlayered, err)
	}
	// 续跑恢复的历史不带上次的断点，否则与本次的断点叠加，超出厂商上限。
	if restored := uncached(messages[2]); restored.Blocks[0].(litellm.TextBlock).Cache != nil {
		t.Fatalf("restored breakpoint = %+v", restored)
	}
}
