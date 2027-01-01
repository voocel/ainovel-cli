package store

import "golang.org/x/sys/windows"

// Windows 不能对只读目录句柄执行 Sync。暂存与目标同卷，改名时要求写穿。
func publishObject(staging, target, _ string, exists bool) error {
	if exists {
		return nil
	}
	from, err := windows.UTF16PtrFromString(staging)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}
