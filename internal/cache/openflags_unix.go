//go:build unix

package cache

import (
	"fmt"
	"os"
	"syscall"
)

// openFlags makes opening a FIFO in place of the cache return immediately
// instead of blocking until a writer appears; the regular-file check then
// rejects it.
const openFlags = syscall.O_NONBLOCK

// checkLockDir refuses a lock directory that is a symlink or owned by
// someone else (relevant for the shared temporary-directory fallback).
func checkLockDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("lock directory %s is not a directory", dir)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("lock directory %s is owned by another user", dir)
	}
	return nil
}
