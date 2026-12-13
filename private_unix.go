//go:build !windows

package main

import (
	"os"
	"syscall"
)

func configBase() (string, error)  { return os.UserConfigDir() }
func makePrivate(dir string) error { return os.Mkdir(dir, 0700) }
func privateDir(dir string) bool {
	info, err := os.Lstat(dir)
	return err == nil && info.IsDir() && info.Mode().Perm()&0077 == 0 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}
