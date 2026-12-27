package resource

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	packloader "github.com/voocel/ainovel-cli/internal/infra/capability/pack"
	"github.com/voocel/ainovel-cli/internal/infra/capability/prompt"
)

type PackDesigner interface {
	DesignPack(context.Context, model.PackBrief) (model.PackDesign, error)
	SamplePacks(context.Context, string, [2]prompt.PackPreview) ([2]model.PackSample, error)
}

type GeneratePackCommand struct {
	Dir, ID, Brief string
	SourceFiles    []string
	Book           *model.PackBook
}

type GeneratedPack struct {
	packloader.Loaded
	Insights     []model.PackInsight     `json:"insights,omitempty"`
	Observations []model.PackObservation `json:"observations,omitempty"`
}

func (s *Catalog) GeneratePack(ctx context.Context, command GeneratePackCommand) (GeneratedPack, error) {
	if err := s.checkPackID(command.ID); err != nil {
		return GeneratedPack{}, err
	}
	if strings.TrimSpace(command.Dir) == "" {
		return GeneratedPack{}, fmt.Errorf("请指定创作包输出目录: %w", model.ErrInvalid)
	}
	if _, err := os.Lstat(command.Dir); err == nil {
		return GeneratedPack{}, fmt.Errorf("创作包目录已存在 %q: %w", command.Dir, os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return GeneratedPack{}, err
	}
	input := model.PackBrief{ID: command.ID, Brief: strings.TrimSpace(command.Brief), Sources: make([]string, 0, len(command.SourceFiles))}
	input.Book = command.Book
	if input.Book != nil && input.Book.CacheDir != "" {
		dir, err := filepath.Abs(command.Dir)
		if err != nil {
			return GeneratedPack{}, err
		}
		cache, err := filepath.Abs(input.Book.CacheDir)
		if err != nil {
			return GeneratedPack{}, err
		}
		if rel, err := filepath.Rel(dir, cache); err == nil && filepath.IsLocal(rel) {
			return GeneratedPack{}, fmt.Errorf("分析缓存应保存在创作包目录之外: %w", model.ErrInvalid)
		}
	}
	if input.Book != nil && (len(input.Book.Sections) == 0 || len(command.SourceFiles) > 0) {
		return GeneratedPack{}, fmt.Errorf("长篇模式需要独立的非空作品: %w", model.ErrInvalid)
	}
	if input.Brief == "" && len(command.SourceFiles) == 0 && input.Book == nil {
		return GeneratedPack{}, fmt.Errorf("需要创作要求或阅读材料: %w", model.ErrInvalid)
	}
	if s.designer == nil {
		return GeneratedPack{}, fmt.Errorf("当前执行器不支持 AI 制包: %w", model.ErrInvalid)
	}
	for _, path := range command.SourceFiles {
		content, err := readMaterial(path)
		if err != nil {
			return GeneratedPack{}, err
		}
		input.Sources = append(input.Sources, content)
	}
	design, err := s.designer.DesignPack(ctx, input)
	if err != nil {
		return GeneratedPack{}, fmt.Errorf("AI 制包: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return GeneratedPack{}, err
	}
	design.Manifest.ID, design.Manifest.Version = command.ID, "1"
	if err := validateSlots(design.Manifest); err != nil {
		return GeneratedPack{}, err
	}
	loaded, err := packloader.WriteDirectory(command.Dir, design.Manifest)
	if err != nil {
		return GeneratedPack{}, err
	}
	return GeneratedPack{Loaded: loaded, Observations: design.Observations, Insights: design.Insights}, nil
}
