//go:build !windows

// Package lease reserves a platform account until its worker has actually exited.
package lease

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

var identity = regexp.MustCompile(`^(twitch|kick)-[0-9]+$`)

func Acquire(platform, id string) (func(), error) {
	key := platform + "-" + id
	if !identity.MatchString(key) {
		return nil, fmt.Errorf("invalid account identity")
	}
	root, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "streampoint.farmer", "locks")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, key+".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("%s account %s is already owned by another streampoint.farmer instance", platform, id)
	}
	return func() { _ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN); _ = file.Close() }, nil
}
