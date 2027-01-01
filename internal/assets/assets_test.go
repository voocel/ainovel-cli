package assets

import (
	"strings"
	"testing"

	"github.com/voocel/ainovel-cli/internal/infra/capability/pack"
	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
)

// §7.2：每个内置 Worker 与主编用到的 Slot 都必须有官方基线文本，官方包也不声明无人使用的 Slot。
func TestOfficialPackCoversEveryBuiltinSlot(t *testing.T) {
	loaded, err := pack.LoadFS(Packs()["official"])
	if err != nil {
		t.Fatalf("load official pack: %v", err)
	}
	definitions := prompt.BuiltinCapabilities()
	used := map[string]bool{string(prompt.SlotChiefConverse): true}
	for _, definition := range definitions {
		for _, slot := range definition.Worker.PromptSlots {
			used[string(slot)] = true
		}
	}
	for slot := range used {
		if strings.TrimSpace(loaded.Manifest.PromptOverlays[slot]) == "" {
			t.Errorf("官方包缺少 Slot %s 的基线文本", slot)
		}
	}
	for slot := range loaded.Manifest.PromptOverlays {
		if !used[slot] {
			t.Errorf("官方包声明了没有 Worker 使用的 Slot %s", slot)
		}
	}
}
