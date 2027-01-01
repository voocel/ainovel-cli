//go:build !windows

package store

import (
	"os"
	"path/filepath"
)

func publishObject(staging, target, root string, exists bool) error {
	if !exists {
		if err := os.Rename(staging, target); err != nil {
			return err
		}
	}
	// 重用上次同步失败后留下的对象时，也要同步分片目录及其父目录。
	for _, path := range []string{filepath.Dir(target), filepath.Join(root, "objects"), root, filepath.Dir(root)} {
		dir, err := os.Open(path)
		if err != nil {
			return err
		}
		err = dir.Sync()
		dir.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
