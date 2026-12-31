package tui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/voocel/ainovel-cli/internal/app/resource"
	domain "github.com/voocel/ainovel-cli/internal/domain/model"
)

type packForm struct {
	fields                [3]textinput.Model
	long, cache, scanning bool
	book                  *domain.PackBook
	progress              chan string
	focus                 int
	notice                string
	cancel                context.CancelFunc
}

func newPackForm() *packForm {
	return &packForm{fields: [3]textinput.Model{
		newInput("例如，保留双线叙事和信息差，改成适合短剧的节奏"),
		newInput("可选，填写一份 UTF-8 阅读笔记或作品选段的文件路径"),
		newInput("例如 my-packs/mist，使用末级目录名作为 Pack ID"),
	}}
}

type packGeneratedMsg struct {
	result resource.GeneratedPack
	err    error
}

type bookScannedMsg struct {
	form *packForm
	book domain.PackBook
	err  error
}

type studyProgressMsg struct {
	updates <-chan string
	message string
}

func nextStudyProgress(updates <-chan string) tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-updates
		if !ok {
			return nil
		}
		return studyProgressMsg{updates: updates, message: msg}
	}
}

func (m model) scannedBook(msg bookScannedMsg) (tea.Model, tea.Cmd) {
	f := m.packs.form
	if f != msg.form {
		return m, nil
	}
	f.scanning = false
	if msg.err != nil {
		f.notice = msg.err.Error()
		return m, nil
	}
	f.book = &msg.book
	f.notice = fmt.Sprintf("本地识别 %d 个标题，分为 %d 段。无缓存和重试时预计调用模型 %d 次。", msg.book.Headings, len(msg.book.Sections), msg.book.Calls())
	return m, nil
}

func (m model) editPackForm(msg tea.Msg) (tea.Model, tea.Cmd) {
	f := m.packs.form
	key, ok := msg.(tea.KeyPressMsg)
	if f.scanning {
		if ok && key.String() == "esc" {
			m.packs.form = nil
		}
		return m, nil
	}
	if f.cancel != nil {
		if ok && key.String() == "esc" {
			f.cancel()
			f.notice = "正在取消…"
		}
		return m, nil
	}
	if ok {
		switch key.String() {
		case "ctrl+b":
			f.long = !f.long
			f.book, f.notice = nil, ""
			return m, nil
		case "ctrl+r":
			if f.long {
				f.cache = !f.cache
			}
			return m, nil
		case "esc":
			if f.book != nil {
				f.book, f.notice = nil, ""
				return m, nil
			}
			m.packs.form = nil
			return m, nil
		case "tab", "shift+tab", "enter":
			if key.String() == "enter" && f.focus == len(f.fields)-1 {
				return m.generatePack()
			}
			f.book, f.notice = nil, ""
			f.fields[f.focus].Blur()
			step := 1
			if key.String() == "shift+tab" {
				step = -1
			}
			f.focus = (f.focus + step + len(f.fields)) % len(f.fields)
			return m, f.fields[f.focus].Focus()
		}
	}
	f.book, f.notice = nil, ""
	input := &f.fields[f.focus]
	cmd := updatePackInput(input, msg)
	if input.Err != nil {
		f.notice = input.Err.Error()
	}
	return m, cmd
}

func (m model) generatePack() (tea.Model, tea.Cmd) {
	f := m.packs.form
	brief := strings.TrimSpace(f.fields[0].Value())
	source := strings.TrimSpace(f.fields[1].Value())
	dir := strings.TrimSpace(f.fields[2].Value())
	if f.long && source == "" {
		f.notice = "长篇模式需要一份 UTF-8 作品文件。"
		return m, nil
	}
	if dir == "" || (source == "" && brief == "") {
		f.notice = "请填写新目录，并提供创作要求或材料文件。"
		return m, nil
	}
	command := resource.GeneratePackCommand{Dir: dir, ID: filepath.Base(filepath.Clean(dir)), Brief: brief}
	if f.long && f.book == nil {
		f.scanning, f.notice = true, "正在本地识别章节…"
		return m, func() tea.Msg {
			book, err := resource.ScanBook(source, resource.DefaultSegmentRunes)
			return bookScannedMsg{form: f, book: book, err: err}
		}
	}
	if !f.long && source != "" {
		command.SourceFiles = []string{source}
	}
	ctx, cancel := context.WithCancel(m.ctx)
	f.cancel, f.notice = cancel, "编辑正在提炼创作方法，按 Esc 可取消…"
	var updates chan string
	var watch tea.Cmd
	if f.long {
		book := *f.book
		updates = make(chan string)
		f.progress = updates
		book.Progress = func(text string) {
			select {
			case updates <- text:
			case <-ctx.Done():
			}
		}
		if f.cache {
			book.CacheDir = filepath.Clean(dir) + ".study"
		}
		command.Book = &book
		watch = nextStudyProgress(updates)
	}
	return m, tea.Batch(watch, func() tea.Msg {
		defer cancel()
		if updates != nil {
			defer close(updates)
		}
		result, err := m.api.Resources.GeneratePack(ctx, command)
		return packGeneratedMsg{result: result, err: err}
	})
}

func (m model) packGenerated(msg packGeneratedMsg) (tea.Model, tea.Cmd) {
	p := m.packs
	if msg.err != nil {
		p.form.cancel = nil
		p.form.progress = nil
		p.form.notice = msg.err.Error()
		if errors.Is(msg.err, context.Canceled) {
			p.form.notice = "已取消，可修改要求后重试。"
		}
		return m, nil
	}
	p.form = nil
	p.lastDir = msg.result.Root
	p.notice = "新包尚未安装。按 i 核对目录后安装。"
	lines := []string{"创作包草稿   ·   " + p.lastDir, p.notice, "", packDetails(msg.result.Manifest)}
	if len(msg.result.Insights) > 0 {
		lines = append(lines, "", "全书技法与依据编号")
		for _, insight := range msg.result.Insights {
			lines = append(lines, fmt.Sprintf("%s    依据 %v", insight.Technique, insight.Evidence))
		}
	}
	if len(msg.result.Observations) > 0 {
		lines = append(lines, "", "原文依据")
	}
	for i, item := range msg.result.Observations {
		where := fmt.Sprintf("材料 %d 第 %d 行", item.Source, item.Line)
		if item.Chapter > 0 {
			where = fmt.Sprintf("%s 第 %d 段 · 第 %d 行第 %d 列", item.Heading, item.Part, item.Line, item.Column)
		}
		lines = append(lines, fmt.Sprintf("[%d] %s    %s", i+1, where, item.Lesson))
	}
	p.detail = ansi.Strip(strings.Join(lines, "\n"))
	p.offset = 0
	return m, nil
}

func packDetails(doc domain.PackManifest) string {
	lines := []string{doc.Name + "   /   " + doc.ID + "   v" + doc.Version, doc.Description}
	add := func(label string, items []string) {
		if len(items) > 0 {
			lines = append(lines, "", label)
			lines = append(lines, items...)
		}
	}
	add("替换槽位", doc.Replace)
	add("上下文偏好", doc.Context.Prioritize)
	add("审阅重点", doc.Review.Focus)
	for _, c := range doc.Checks {
		details := []string{strings.Join(c.Inputs, ", "), c.Prompt}
		if !c.When.IsZero() {
			details = append([]string{"触发条件  " + c.When.String()}, details...)
		}
		add(c.At+" · "+c.ID+" "+c.Name+"（额外调用编辑模型）", details)
	}
	add("参考资料", doc.References)
	add("模板", doc.Templates)
	add("评测", doc.Evals)
	add("通用规则", doc.Rules)
	for _, slot := range slices.Sorted(maps.Keys(doc.PromptOverlays)) {
		add(slot, []string{doc.PromptOverlays[slot]})
	}
	return ansi.Strip(strings.Join(lines, "\n"))
}

func (m model) packFormScreen(w int) string {
	f := m.packs.form
	rows := []string{sectionTitle(benchTheme.Title.Render("AI 制包    /    从要求或阅读材料提炼方法"), w), "",
		"写下想要的效果，或提供一份笔记、选段。两项可以同时填写。",
		benchTheme.Muted.Render("生成时会把创作要求和所选文件的全部内容发送给编辑模型，可能产生模型费用。"),
		benchTheme.Muted.Render("结果写入本地新目录。核对并编辑后，可自行安装和启用。"), ""}
	mode := "选段与笔记    Ctrl+B 切换到长篇拆书"
	fileLabel := "材料文件"
	if f.long {
		mode = "长篇拆书    Ctrl+B 切回选段    Ctrl+R 本地缓存"
		if f.cache {
			mode += " 已开启，短引文与分析保存在同级 .study 目录"
		} else {
			mode += " 已关闭"
		}
		rows[2] = "按章发送全文，分层归纳技法。先本地扫描，确认后再调用模型。"
		fileLabel = "整本作品文件（必填）"
	}
	rows = append(rows, benchTheme.Accent.Render(mode), "")
	for i, label := range []string{"创作要求", fileLabel, "保存到新目录"} {
		style := benchTheme.Muted
		if f.focus == i {
			style = benchTheme.Accent
		}
		rows = append(rows, style.Render(label), inputView(f.fields[i], w), "")
	}
	hint := "Tab 切换    在新目录栏按 Enter 发送并生成    Esc 返回"
	if f.long {
		hint = "Tab 切换    在新目录栏按 Enter 本地扫描    Esc 返回"
		if f.book != nil {
			hint = "Enter 确认逐段发送并生成    Esc 放弃扫描结果"
		}
	}
	if f.cancel != nil {
		hint = "Esc 取消生成"
	}
	rows = append(rows, m.keyHint(hint), "", benchTheme.Warning.Render(ansi.Strip(f.notice)))
	return "\n    " + strings.Join(fitBlock(strings.Join(rows, "\n"), w, m.height-1), "\n    ")
}
