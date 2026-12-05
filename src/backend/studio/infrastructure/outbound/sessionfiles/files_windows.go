//go:build windows

package sessionfiles

import (
	"os"

	"golang.org/x/sys/windows"
)

func openPublish(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDWR, 0)
}
func openRegular(root *os.Root, name string) (*os.File, error) { return root.Open(name) }
func openMemoryHandle(root *os.Root, name string, flag int) (*os.File, error) {
	return root.OpenFile(name, flag, 0600)
}
func singleLink(f *os.File, _ os.FileInfo) bool {
	var i windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &i) == nil && i.NumberOfLinks == 1
}

// Windows does not support fsync on a directory handle.
func syncDirectory(_ *os.Root) error { return nil }
