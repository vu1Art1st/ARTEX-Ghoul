// Ported from sharenjun/ARTEX-main@cf084b8 evidence/sync_directory_unix.go（B1：证据目录落盘持久化）
//go:build !windows

package evidence

import "os"

func syncEvidenceDirectory(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
