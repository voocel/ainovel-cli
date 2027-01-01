package headless

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/voocel/ainovel-cli/internal/app/resource"
	"github.com/voocel/ainovel-cli/internal/bootstrap"
	"github.com/voocel/ainovel-cli/internal/domain/model"
)

const presetHelp = "创作包预设 ID 或名称，见 pack list。none 表示不使用包，重复 --pack 可在预设上追加"

func runPack(ctx context.Context, api *bootstrap.App, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("pack 需要 init、scan、generate、preview、compare、list、install、uninstall、purge、export 或 eval 子命令")
	}
	switch args[0] {
	case "compare":
		return comparePacks(ctx, api, args[1:], stdout, stderr)
	case "scan":
		flags := newFlags("pack scan", stderr)
		path := flags.String("book", "", "本地 UTF-8 作品文件")
		size := flags.Int("segment-runes", resource.DefaultSegmentRunes, "章内分段字符数，0 表示只按章切分")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if *path == "" || flags.NArg() != 0 {
			return fmt.Errorf("pack scan 需要 --book")
		}
		book, err := resource.ScanBook(*path, *size)
		if err != nil {
			return err
		}
		return writeResult(stdout, struct {
			model.PackBook
			Segments int `json:"segments"`
			Calls    int `json:"estimated_calls"`
		}{book, len(book.Sections), book.Calls()}, nil)
	case "generate":
		flags := newFlags("pack generate", stderr)
		var command resource.GeneratePackCommand
		var files stringValues
		path := flags.String("book", "", "逐章发送给编辑模型的 UTF-8 长篇文件")
		size := flags.Int("segment-runes", resource.DefaultSegmentRunes, "章内分段字符数，0 表示只按章切分")
		cache := flags.String("cache-dir", "", "可选，保存和复用含短引文的本地分析结果")
		flags.StringVar(&command.Dir, "dir", "", "新建的创作包目录")
		flags.StringVar(&command.ID, "id", "", "个人 Pack ID")
		flags.StringVar(&command.Brief, "brief", "", "向编辑模型说明希望提炼的创作方法")
		flags.Var(&files, "source", "发送给编辑模型的 UTF-8 笔记或作品选段文件，可重复")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 || command.Dir == "" || command.ID == "" || (command.Brief == "" && len(files) == 0 && *path == "") {
			return fmt.Errorf("pack generate 需要 --dir --id，以及 --brief、--source 或 --book")
		}
		if *path != "" {
			if len(files) > 0 {
				return fmt.Errorf("--book 和 --source 请分开使用")
			}
			book, err := resource.ScanBook(*path, *size)
			if err != nil {
				return err
			}
			fmt.Fprintf(stderr, "本地扫描发现 %d 个章节标题，共 %d 段，未命中缓存且无重试时预计 %d 次模型调用。\n", book.Headings, len(book.Sections), book.Calls())
			book.CacheDir = *cache
			book.Progress = func(message string) { fmt.Fprintln(stderr, message) }
			command.Book = &book
		} else if *cache != "" || *size != resource.DefaultSegmentRunes {
			return fmt.Errorf("--cache-dir 和 --segment-runes 仅适用于 --book")
		}
		command.SourceFiles = files
		result, err := api.Resources.GeneratePack(ctx, command)
		return writeResult(stdout, result, err)
	case "init":
		flags := newFlags("pack init", stderr)
		dir := flags.String("dir", "", "新建 Pack 目录")
		id := flags.String("id", "", "Pack ID")
		name := flags.String("name", "", "显示名，默认同 ID")
		from := flags.String("from", "", "复制内置或已安装的 id 或 id@revision")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if *dir == "" || *id == "" || flags.NArg() != 0 {
			return fmt.Errorf("pack init 需要 --dir --id")
		}
		if *name == "" {
			*name = *id
		}
		created, err := api.Resources.InitPack(ctx, *dir, *id, *name, *from)
		return writeResult(stdout, created, err)
	case "uninstall", "purge":
		flags := newFlags("pack "+args[0], stderr)
		id := flags.String("id", "", "用户包标识")
		user := flags.String("user", "", "执行卸载的用户")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if *id == "" || flags.NArg() != 0 {
			return fmt.Errorf("pack %s 需要 --id", args[0])
		}
		var err error
		if args[0] == "uninstall" {
			if *user == "" {
				return fmt.Errorf("pack uninstall 需要 --user")
			}
			err = api.Resources.UninstallPack(ctx, *id, *user, time.Now().UTC())
		} else {
			err = api.Resources.PurgePack(ctx, *id)
		}
		return writeResult(stdout, map[string]string{"action": args[0], "id": *id}, err)
	case "list":
		flags := newFlags("pack list", stderr)
		project := flags.String("project", "", "同时查看这本书的绑定顺序与固定版本")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return fmt.Errorf("pack list 仅支持 --project")
		}
		library, err := api.Resources.ListPacks(ctx, *project)
		return writeResult(stdout, library, err)
	case "preview":
		flags := newFlags("pack preview", stderr)
		preset := flags.String("preset", "", presetHelp)
		dir := flags.String("dir", "", "最后叠加的本地 Pack 目录")
		worker := flags.String("worker", "writer.compose", "Worker ID 或 chief")
		var ids stringValues
		flags.Var(&ids, "pack", "按顺序叠加的 id 或 id@revision，可重复")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if (len(ids) == 0 && *dir == "" && *preset == "") || flags.NArg() != 0 {
			return fmt.Errorf("pack preview 需要 --dir、--preset 或 --pack")
		}
		refs, err := resource.SelectPacks(*preset, ids)
		if err != nil {
			return err
		}
		preview, err := api.Resources.PreviewPack(ctx, refs, *dir, *worker)
		return writeResult(stdout, preview, err)
	case "install":
		flags := newFlags("pack install", stderr)
		directory := flags.String("dir", "", "Pack 开发目录")
		archive := flags.String("file", "", ".novelpack 分发文件")
		remoteURL := flags.String("url", "", ".novelpack 下载 URL")
		checksum := flags.String("sha256", "", "下载文件的预期 SHA256（仅用于 --url）")
		changeID := flags.String("change", "", "Change ID")
		userID := flags.String("user", "", "User ID")
		reason := flags.String("reason", "", "安装或更新原因")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		sources := 0
		for _, source := range []string{*directory, *archive, *remoteURL} {
			if source != "" {
				sources++
			}
		}
		if sources != 1 || *changeID == "" || *userID == "" || *reason == "" {
			return fmt.Errorf("pack install 需要在 --dir、--file、--url 中选择一个，并提供 --change --user --reason")
		}
		if *checksum != "" && *remoteURL == "" {
			return fmt.Errorf("--sha256 只能与 --url 一起使用")
		}
		var installed resource.InstalledPack
		var err error
		switch {
		case *directory != "":
			installed, err = api.Resources.InstallPackDirectory(ctx, *directory, *changeID, *userID, *reason, time.Now().UTC())
		case *archive != "":
			installed, err = api.Resources.InstallPackArchive(ctx, *archive, *changeID, *userID, *reason, time.Now().UTC())
		default:
			installed, err = api.Resources.InstallPackURL(ctx, *remoteURL, *checksum, *changeID, *userID, *reason, time.Now().UTC())
		}
		return writeResult(stdout, installed, err)
	case "export":
		flags := newFlags("pack export", stderr)
		id := flags.String("id", "", "Pack ID")
		revisionText := flags.String("revision", "0", "Pack Revision；0 表示最新")
		path := flags.String("file", "", "输出 .novelpack 文件")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if *id == "" || *path == "" {
			return fmt.Errorf("pack export 需要 --id --file")
		}
		revision, err := parseRevision(*revisionText)
		if err != nil {
			return err
		}
		if err := api.Resources.ExportPack(ctx, resource.PackRef{ID: *id, Revision: revision}, *path); err != nil {
			return err
		}
		return writeResult(stdout, struct {
			ID       string         `json:"id"`
			Revision model.Revision `json:"revision"`
			File     string         `json:"file"`
		}{ID: *id, Revision: revision, File: *path}, nil)
	case "eval":
		flags := newFlags("pack eval", stderr)
		dir := flags.String("dir", "", "直接使用未安装的本地 Pack 目录")
		id := flags.String("id", "", "Pack ID")
		revisionText := flags.String("revision", "0", "Pack Revision；0 表示最新")
		outputPath := flags.String("output", "", "待评测正文文件")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if (*id == "") == (*dir == "") || *outputPath == "" || flags.NArg() != 0 || (*dir != "" && *revisionText != "0") {
			return fmt.Errorf("pack eval 需要 --output 和 --id 或 --dir，--revision 只适用于 --id")
		}
		revision, err := parseRevision(*revisionText)
		if err != nil {
			return err
		}
		output, err := os.ReadFile(*outputPath)
		if err != nil {
			return fmt.Errorf("read eval output: %w", err)
		}
		if *dir != "" {
			result, err := resource.EvaluateDirectory(*dir, string(output))
			return writeResult(stdout, result, err)
		}
		result, err := api.Resources.EvaluatePack(ctx, resource.PackRef{ID: *id, Revision: revision}, string(output))
		return writeResult(stdout, result, err)
	default:
		return fmt.Errorf("未知 pack 子命令 %q", args[0])
	}
}

func comparePacks(ctx context.Context, api *bootstrap.App, args []string, stdout, stderr io.Writer) (err error) {
	flags := newFlags("pack compare", stderr)
	var cmd resource.ComparePackCommand
	var base, ids stringValues
	flags.StringVar(&cmd.Task, "task", "", "相同的试写题目，会发送给写作模型两次")
	basePreset := flags.String("base-preset", "", "基准组预设，省略时仅使用 --base-pack")
	flags.Var(&base, "base-pack", "基准组追加的 id 或 id@revision，可重复")
	preset := flags.String("preset", "", presetHelp)
	flags.Var(&ids, "pack", "候选组追加的 id 或 id@revision，可重复")
	flags.StringVar(&cmd.Dir, "dir", "", "候选组最后叠加的本地目录")
	connection := flags.String("connection", "", "本次试写使用的连接，不保存")
	writer := flags.String("model", "", "本次试写模型，与 --connection 同用")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || cmd.Task == "" || (*preset == "" && len(ids) == 0 && cmd.Dir == "") {
		return fmt.Errorf("pack compare 需要 --task 和候选组 --preset、--pack 或 --dir")
	}
	if cmd.Base, err = resource.SelectPacks(*basePreset, base); err != nil {
		return err
	}
	if cmd.Candidate, err = resource.SelectPacks(*preset, ids); err != nil {
		return err
	}
	if (*connection == "") != (*writer == "") {
		return fmt.Errorf("--connection 和 --model 需要同时指定")
	}
	if *connection != "" {
		original := api.Models.Config()
		defer func() { err = errors.Join(err, api.Models.Apply(original)) }()
		if err := api.Models.Apply(original.WithRole("writer", *connection, *writer, original.Roles["writer"].Thinking)); err != nil {
			return err
		}
	}
	result, err := api.Resources.ComparePacks(ctx, cmd)
	return writeResult(stdout, result, err)
}
