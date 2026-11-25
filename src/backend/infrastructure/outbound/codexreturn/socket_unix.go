//go:build unix

package codexreturn

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func trustedFile(path string, socket bool) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0022 != 0 ||
		(socket && info.Mode()&os.ModeSocket == 0) || (!socket && !info.Mode().IsRegular()) {
		return "", &blockedError{reason: "untrusted_local_endpoint_or_config"}
	}
	parent, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	parentStat, ok := parent.Sys().(*syscall.Stat_t)
	if !ok || parentStat.Uid != uint32(os.Geteuid()) || parent.Mode().Perm()&0022 != 0 {
		return "", &blockedError{reason: "untrusted_local_endpoint_or_config"}
	}
	// Include socket incarnation so a replacement runtime cannot inherit bindings.
	return fmt.Sprintf("%d:%d:%d", stat.Dev, stat.Ino, info.ModTime().UnixNano()), nil
}
