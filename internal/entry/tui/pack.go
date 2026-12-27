package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	projectdoc "github.com/voocel/ainovel-cli/internal/app/project"
	"github.com/voocel/ainovel-cli/internal/app/resource"
	domain "github.com/voocel/ainovel-cli/internal/domain/model"
)

type packDoneMsg struct {
	gen          int
	body, notice string
	err          error
}

func packOrder(refs []domain.ProjectPackRef) string {
	if len(refs) == 0 {
		return "未绑定"
	}
	ordered := make([]string, len(refs))
	for i, ref := range refs {
		ordered[i] = ref.ID
		if ref.Revision > 0 {
			ordered[i] = fmt.Sprintf("%s@%d", ref.ID, ref.Revision)
		}
	}
	return strings.Join(ordered, " → ")
}

func (m model) submitPack(arg string) (tea.Model, tea.Cmd) {
	if arg == "" {
		return m.openPacks()
	}
	action, value, _ := strings.Cut(arg, " ")
	value = strings.TrimSpace(value)
	ctx, catalog := m.ctx, m.api.Resources
	project, gen := m.bench.projectID, m.bench.gen
	return m, func() tea.Msg {
		result := packDoneMsg{gen: gen}
		switch {
		case action == "list":
			library, err := catalog.ListPacks(ctx, project)
			if err != nil {
				result.err = err
				break
			}
			var text strings.Builder
			fmt.Fprintf(&text, "本书创作包   %s\n\n可用创作包\n", packOrder(library.Bound))
			for _, p := range library.Installed {
				fmt.Fprintf(&text, "%s   %s   v%s\n", packOrder([]domain.ProjectPackRef{{ID: p.ID, Revision: p.Revision}}), p.Name, p.Version)
			}
			text.WriteString("\n/pack install 路径    从目录或 .novelpack 安装\n/pack use official my-pack@1    按所列顺序替换本书的包，省略 @修订号 即固定最新版\n/pack clear    解绑本书所有包，保留作者偏好")
			result.body = text.String()
		case action == "install" && value != "":
			result.notice, result.err = m.installPack(value)
		case action == "use" && value != "", action == "clear" && value == "":
			refs, err := resource.ParsePackRefs(strings.Fields(value))
			if err != nil {
				result.err = err
				break
			}
			return m.applyPacks(refs)
		default:
			result.err = fmt.Errorf("用法：/pack、/pack list、/pack install 路径、/pack use 包名 [包名@修订号...] 或 /pack clear")
		}
		return result
	}
}

func (m model) applyPacks(refs []domain.ProjectPackRef) packDoneMsg {
	now := time.Now().UTC()
	result := packDoneMsg{gen: m.bench.gen}
	updated, err := m.api.Resources.SetProjectAssets(m.ctx, resource.SetProjectAssetsCommand{
		ProjectID: m.bench.projectID, ChangeID: projectdoc.NewID("assets", now), UserID: m.deps.UserID,
		Packs: refs, KeepCreatorProfiles: true, Reason: "从工作台调整创作包", CreatedAt: now,
	})
	if err != nil {
		result.err = err
		return result
	}
	m.bench.session.AssetsChanged()
	result.notice = "本书创作包 " + packOrder(updated.Assets.Packs) + "，新任务与主编下一回合生效"
	return result
}

func (m model) installPack(path string) (string, error) {
	now := time.Now().UTC()
	install := m.api.Resources.InstallPackDirectory
	if strings.EqualFold(filepath.Ext(path), ".novelpack") {
		install = m.api.Resources.InstallPackArchive
	}
	p, err := install(m.ctx, path, projectdoc.NewID("pack", now), m.deps.UserID, "安装创作包", now)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("已安装 %s@%d，可在创作包面板中选用", p.Manifest.ID, p.Revision), nil
}
