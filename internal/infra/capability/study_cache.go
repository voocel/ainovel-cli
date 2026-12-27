package capability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/llm"
	"github.com/voocel/ainovel-cli/internal/infra/llm/models"
)

// 缓存单次结构化分析。读取时仍核对原文或本组的证据编号。
func studyWithCache(ctx context.Context, binding models.Binding, call llm.Call, dir string, out any) error {
	if dir == "" {
		_, err := llm.Structured(ctx, binding, call, out)
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, call.CacheKey+".json")
	data, err := os.ReadFile(path)
	if err == nil {
		if err := model.DecodeStrict(data, out); err != nil {
			return fmt.Errorf("读取分析缓存 %q: %w", path, err)
		}
		if err := call.Check(); err != nil {
			return fmt.Errorf("校验分析缓存 %q: %w", path, err)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := llm.Structured(ctx, binding, call, out); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".study-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := json.NewEncoder(f).Encode(out); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
