// Package assets 只负责把官方内置内容在编译期打包进二进制（§9.1），不含逻辑。
package assets

import (
	"embed"
	"io/fs"
)

//go:embed packs
var packs embed.FS

// Packs 以目录名作为内置包标识，清单在加载时校验。
func Packs() map[string]fs.FS {
	entries, err := packs.ReadDir("packs")
	if err != nil {
		panic(err)
	}
	result := make(map[string]fs.FS)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		root, err := fs.Sub(packs, "packs/"+entry.Name())
		if err != nil {
			panic(err)
		}
		result[entry.Name()] = root
	}
	return result
}
