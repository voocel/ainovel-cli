//go:build !windows

package config

import "os"

func createPrivateConfig(dir string) (*os.File, error) {
	return os.CreateTemp(dir, ".config-*")
}
