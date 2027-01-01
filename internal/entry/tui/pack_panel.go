package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/voocel/ainovel-cli/internal/app/resource"
)

type packPanel struct {
	form           *packForm
	lastDir        string
	presets        []resource.PackPreset
	detail         string
	wrapped        wrappedText
	offset         int
	items          []resource.PackInfo
	selected       []resource.PackRef
	base           []resource.PackRef
	cancelTrial    context.CancelFunc
	cursor         int
	busy           bool
	action, notice string
	input          *textinput.Model
}

// textinput 的剪贴板命令返回私有消息，只送回发起粘贴的输入框。
type packInputMsg struct {
	target *textinput.Model
	msg    tea.Msg
}

func updatePackInput(input *textinput.Model, msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	*input, cmd = input.Update(msg)
	if cmd == nil {
		return nil
	}
	return func() tea.Msg { return packInputMsg{target: input, msg: cmd()} }
}

func (p *packPanel) startInput(action, placeholder string) tea.Cmd {
	input := newInput(placeholder)
	p.action, p.input = action, &input
	return p.input.Focus()
}

type packPanelMsg struct {
	detail  string
	library resource.PackLibrary
	notice  string
	err     error
}

func (m model) openPacks() (tea.Model, tea.Cmd) {
	m.packs = &packPanel{busy: true}
	return m, m.readPackLibrary(nil)
}

func (m model) readPackLibrary(change func() (string, error)) tea.Cmd {
	project := ""
	if m.page == pageWorkbench {
		project = m.bench.projectID
	}
	return func() tea.Msg {
		var msg packPanelMsg
		if change != nil {
			msg.notice, msg.err = change()
			if msg.err != nil {
				return msg
			}
		}
		msg.library, msg.err = m.api.Resources.ListPacks(m.ctx, project)
		return msg
	}
}

func (m model) packsLoaded(msg packPanelMsg) (tea.Model, tea.Cmd) {
	p := m.packs
	p.cancelTrial = nil
	p.busy, p.action, p.notice = false, "", msg.notice
	if msg.err != nil {
		p.notice = msg.err.Error()
		return m, nil
	}
	if msg.detail != "" {
		p.detail, p.offset = msg.detail, 0
		return m, nil
	}
	if p.items == nil {
		p.selected = slices.Clone(msg.library.Bound)
		if m.page == pageHome {
			p.selected = slices.Clone(m.home.packs)
			if p.selected == nil {
				p.selected = []resource.PackRef{{ID: resource.OfficialPackID}}
			}
		}
	}
	p.presets = msg.library.Presets
	p.items = append(msg.library.Installed, msg.library.Archived...)
	p.selected = slices.DeleteFunc(p.selected, func(ref resource.PackRef) bool {
		if slices.ContainsFunc(p.items, func(item resource.PackInfo) bool { return item.ID == ref.ID }) {
			return false
		}
		p.notice += "  " + ref.ID + " 已卸载，已从待选组合中移除"
		return true
	})
	p.cursor = min(p.cursor, len(p.items)-1)
	return m, nil
}

func (p *packPanel) index(id string) int {
	return slices.IndexFunc(p.selected, func(ref resource.PackRef) bool { return ref.ID == id })
}

func (p *packPanel) toggle() {
	item := p.items[p.cursor]
	if i := p.index(item.ID); i >= 0 {
		p.selected = slices.Delete(p.selected, i, i+1)
	} else {
		p.selected = append(p.selected, resource.PackRef{ID: item.ID, Revision: item.Revision})
	}
}

func (m model) packInput(msg tea.Msg) (tea.Model, tea.Cmd) {
	p := m.packs
	if p.form != nil {
		return m.editPackForm(msg)
	}
	if p.busy || p.action == "" || p.action == "卸载" {
		return m, nil
	}
	cmd := updatePackInput(p.input, msg)
	p.notice = ""
	if p.input.Err != nil {
		p.notice = p.input.Err.Error()
	}
	return m, cmd
}

func (m model) packKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	p := m.packs
	if p.form != nil {
		return m.editPackForm(key)
	}
	if p.busy {
		if p.cancelTrial != nil && key.String() == "esc" {
			p.cancelTrial()
		}
		return m, nil
	}
	k := key.String()
	if k == "esc" {
		if p.detail != "" {
			p.detail = ""
			p.wrapped = wrappedText{}
			return m, nil
		}
		if p.action != "" {
			p.action, p.notice = "", ""
		} else {
			m.packs = nil
		}
		return m, nil
	}
	if p.detail != "" {
		return m.scrollPack(k)
	}
	if len(p.items) == 0 {
		return m, nil
	}
	if p.action != "" {
		if k == "enter" {
			if p.action == "试写" {
				return m.comparePacks()
			}
			return m.changePackLibrary()
		}
		return m.packInput(key)
	}
	p.notice = ""
	for index, preset := range p.presets {
		if k == fmt.Sprint(index+1) {
			p.selected = nil
			for _, id := range preset.IDs {
				p.selected = append(p.selected, resource.PackRef{ID: id})
			}
			return m, nil
		}
	}
	item := p.items[p.cursor]
	i := p.index(item.ID)
	switch k {
	case "up", "down":
		if k == "up" {
			p.cursor = max(0, p.cursor-1)
		} else {
			p.cursor = min(len(p.items)-1, p.cursor+1)
		}
	case "space":
		p.toggle()
	case "left", "right":
		j := i - 1
		if k == "right" {
			j = i + 1
		}
		if i >= 0 && j >= 0 && j < len(p.selected) {
			p.selected[i], p.selected[j] = p.selected[j], p.selected[i]
		}
	case "a":
		p.form = newPackForm()
		return m, p.form.fields[0].Focus()
	case "b":
		p.base = slices.Clone(p.selected)
		p.notice = "已记作 A 组。调整当前组合后按 t 同题试写。"
	case "t":
		return m, p.startInput("试写", "例如，雨夜渡口收到一张来自明天的船票，写 200 字开场")
	case "v":
		p.busy = true
		ref := resource.PackRef{ID: item.ID, Revision: item.Revision}
		return m, func() tea.Msg {
			pack, err := m.api.Resources.ReadPack(m.ctx, ref)
			if err != nil {
				return packPanelMsg{err: err}
			}
			return packPanelMsg{detail: packDetails(pack.Manifest)}
		}
	case "u":
		if item.Archived {
			p.notice = "此包已卸载，重新安装后可以更新"
			break
		}
		if i >= 0 {
			p.selected[i].Revision = item.Revision
			p.notice = "保存后固定当前可用版本"
		}
	case "0":
		p.selected = []resource.PackRef{}
	case "c":
		return m, p.startInput("复制", "新目录路径，目录名用作新包 ID")
	case "i":
		cmd := p.startInput("安装", "目录或 .novelpack 文件路径")
		if p.lastDir != "" {
			p.input.SetValue(p.lastDir)
			p.input.CursorEnd()
		}
		return m, cmd
	case "d":
		if item.Archived {
			p.notice = "此包已卸载，空格可解绑"
			break
		}
		if item.Builtin {
			p.notice = "内置包可按空格解绑，随程序保留"
			break
		}
		p.action = "卸载"
		p.notice = "确认卸载 " + item.ID + "？已固定版本的作品仍可使用。Enter 确认 · Esc 取消"
	case "enter":
		refs := append([]resource.PackRef{}, p.selected...)
		m.packs = nil
		if m.page == pageHome {
			m.home.packs = refs
			return m, m.home.setFocus(focusPremise)
		}
		return m, func() tea.Msg { return m.applyPacks(refs) }
	}
	return m, nil
}

func (m model) changePackLibrary() (tea.Model, tea.Cmd) {
	p := m.packs
	item, action := p.items[p.cursor], p.action
	var path string
	if action != "卸载" {
		path = strings.TrimSpace(p.input.Value())
		if path == "" {
			p.notice = "请输入路径"
			return m, nil
		}
	}
	p.busy = true
	from := packOrder([]resource.PackRef{{ID: item.ID, Revision: item.Revision}})
	return m, m.readPackLibrary(func() (string, error) {
		switch action {
		case "复制":
			id := filepath.Base(filepath.Clean(path))
			_, err := m.api.Resources.InitPack(m.ctx, path, id, item.Name+" · 副本", from)
			return "已复制到 " + path + "，编辑后按 i 安装", err
		case "卸载":
			return "已卸载 " + item.ID, m.api.Resources.UninstallPack(m.ctx, item.ID, m.deps.UserID, time.Now().UTC())
		default:
			return m.installPack(path)
		}
	})
}

const packListTop = 8

func (m model) packWindow() (int, int) {
	size := m.height - 16
	first := max(0, min(m.packs.cursor-size/2, len(m.packs.items)-size))
	return first, min(first+size, len(m.packs.items))
}

func (m model) packMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	p := m.packs
	if p.busy || p.form != nil || len(p.items) == 0 || p.action != "" || m.tooSmall() {
		return m, nil
	}
	mouse := msg.Mouse()
	if p.detail != "" {
		switch mouse.Button {
		case tea.MouseWheelUp:
			return m.scrollPack("up")
		case tea.MouseWheelDown:
			return m.scrollPack("down")
		}
		return m, nil
	}
	switch mouse.Button {
	case tea.MouseWheelUp:
		p.cursor = max(0, p.cursor-1)
	case tea.MouseWheelDown:
		p.cursor = min(len(p.items)-1, p.cursor+1)
	default:
		first, end := m.packWindow()
		index := first + mouse.Y - packListTop
		if leftClick(msg) && mouse.Y >= packListTop && index < end {
			p.cursor = index
			p.toggle()
		}
	}
	return m, nil
}

func (m model) packScreen() string {
	p := m.packs
	w := min(m.width-8, 112)
	if p.form != nil {
		return m.packFormScreen(w)
	}
	if p.detail != "" {
		body := p.wrapped.wrap(p.detail, w)
		height := max(0, m.height-3)
		start := min(p.offset, max(0, len(body)-height))
		rows := fitBlock(strings.Join(body[start:min(start+height, len(body))], "\n"), w, height)
		rows = append(rows, benchRule(w), m.keyHint("↑↓ 翻阅    Esc 返回创作包"))
		return "    " + strings.Join(rows, "\n    ")
	}
	lines := make([]string, m.height)
	scope := "本书"
	if m.page == pageHome {
		scope = "新故事"
	}
	lines[1] = sectionTitle(benchTheme.Title.Render("创作包   /   "+scope), w)
	var presets []string
	for i, group := range p.presets {
		presets = append(presets, fmt.Sprintf("%d  %s", i+1, group.Name))
	}
	lines[3] = benchTheme.Muted.Render("推荐组合    ") + strings.Join(presets, "     ") + "     0  清空"
	lines[5] = benchTheme.Accent.Render("启用顺序    ") + packOrder(p.selected)
	lines[6] = benchTheme.Muted.Render("试写基准 A  " + packOrder(p.base) + "    b 记下当前组合    t 同题试写")
	lines[7] = benchTheme.Muted.Render("  顺序   " + padLine("类别", 12) + padLine("创作包", 30) + padLine("来源", 10) + "说明")
	first, end := m.packWindow()
	for i := first; i < end; i++ {
		item := p.items[i]
		order, source, category := "·", "个人", item.Category
		if item.Archived {
			source = "已卸载"
		} else if item.Builtin {
			source = "内置"
		}
		if category == "" {
			category = "自定义"
		}
		if n := p.index(item.ID); n >= 0 {
			order = fmt.Sprintf("%02d", n+1)
		}
		row := "   " + padLine(order, 6) + padLine(category, 12) + padLine(item.Name, 30) + padLine(source, 10) + item.Description
		if i == p.cursor {
			row = benchTheme.Selected.Render(padLine(row, w))
		} else if order != "·" {
			row = benchTheme.Success.Render(row)
		}
		lines[packListTop+i-first] = row
	}
	base := m.height - 7
	lines[base] = benchRule(w)
	if len(p.items) > 0 {
		item := p.items[p.cursor]
		lines[base+1] = benchTheme.Title.Render(item.Name) + "   " + item.ID + "   v" + item.Version
		if item.Revision != 0 {
			lines[base+1] += fmt.Sprintf("   修订 %d", item.Revision)
		}
		lines[base+2] = item.Description
		if n := p.index(item.ID); n >= 0 {
			lines[base+1] += fmt.Sprintf("    第 %d 层 · %s", n+1, packOrder(p.selected[n:n+1]))
		}
	}
	lines[base+3] = benchTheme.Warning.Render(p.notice)
	lines[base+4] = benchTheme.Muted.Render("↑↓ 浏览   v 详情   空格 启用或解绑   ←→ 调序   u 更新   i 安装   c 复制   d 卸载   ") + benchTheme.Accent.Render("a AI 制包")
	lines[base+5] = m.keyHint(benchTheme.Accent.Render("Enter 保存组合    Esc 取消") + "    安装、复制与卸载立即生效")
	if p.cancelTrial != nil {
		lines[base+3] = "正在分别试写 A、B 两组…"
		lines[base+4] = ""
		lines[base+5] = "Esc 取消试写"
	} else if p.busy {
		lines[base+3] = "正在读取创作包…"
	} else if p.action == "试写" {
		lines[base+4] = "题目   " + inputView(*p.input, w-10)
		lines[base+5] = "Enter 发送题目及 A 组与当前组的生效内容给写作模型，调用两次，可能收费    Esc 取消"
	} else if p.action == "卸载" {
		lines[base+4] = ""
		lines[base+5] = ""
	} else if p.action == "复制" || p.action == "安装" {
		lines[base+4] = p.action + "   " + inputView(*p.input, w-10)
		lines[base+5] = "Enter 确认    Esc 取消"
	}
	for i, line := range lines {
		lines[i] = strings.Repeat(" ", (m.width-w)/2) + fitLine(line, w)
	}
	return strings.Join(lines, "\n")
}

func (m model) scrollPack(key string) (tea.Model, tea.Cmd) {
	p := m.packs
	rows := p.wrapped.wrap(p.detail, min(m.width-8, 112))
	delta := map[string]int{"up": -1, "down": 1, "pgup": 3 - m.height, "pgdown": m.height - 3}[key]
	p.offset = max(0, min(p.offset+delta, len(rows)-m.height+3))
	return m, nil
}
