package work

import (
	"errors"

	"golang.org/x/sys/unix"
)

func exclusive(from int, a string, to int, b string) error {
	err := unix.RenameatxNp(from, a, to, b, unix.RENAME_EXCL)
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.ENOTSUP) {
		return errNoWay
	}
	return err
}
