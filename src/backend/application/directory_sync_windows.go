//go:build windows

package application

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func syncDirectory(path string) error {
	handle, err := windows.CreateFile(
		windows.StringToUTF16Ptr(path),
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	if err := windows.FlushFileBuffers(handle); err != nil {
		return fmt.Errorf("flush directory handle: %w", err)
	}
	return nil
}
