//go:build !windows

package work

import (
	"os"

	"golang.org/x/sys/unix"
)

// hold keeps other programs of this kind out of a folder while a run goes on, also when they have another home.
func hold(dir string) (func(), bool) {
	f, err := os.Open(dir)
	if err != nil {
		return func() {}, true
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err == unix.EWOULDBLOCK {
		_ = f.Close()
		return nil, false
	}
	return func() { _ = f.Close() }, true
}
