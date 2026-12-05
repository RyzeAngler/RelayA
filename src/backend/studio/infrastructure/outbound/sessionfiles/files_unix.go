//go:build !windows

package sessionfiles

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func openPublish(root *os.Root, name string) (*os.File, error) { return openRegular(root, name) }
func openRegular(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
}
func openMemoryHandle(root *os.Root, name string, flag int) (*os.File, error) {
	return root.OpenFile(name, flag|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
}
func singleLink(_ *os.File, stats os.FileInfo) bool {
	s, ok := stats.Sys().(*syscall.Stat_t)
	return ok && s.Nlink == 1
}
func syncDirectory(root *os.Root) error {
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}
