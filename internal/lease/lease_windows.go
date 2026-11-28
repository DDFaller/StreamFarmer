//go:build windows

package lease

import (
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"regexp"
)

func Acquire(platform, id string) (func(), error) {
	key := platform + "-" + id
	if !regexp.MustCompile(`^(twitch|kick)-[0-9]+$`).MatchString(key) {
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
	overlapped := &windows.Overlapped{}
	if err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, overlapped); err != nil {
		file.Close()
		return nil, fmt.Errorf("account already owned by another instance")
	}
	return func() { _ = windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, overlapped); _ = file.Close() }, nil
}
