package work

import (
	"errors"

	"golang.org/x/sys/unix"
)

func exclusive(from int, a string, to int, b string) error {
	err := unix.Renameat2(from, a, to, b, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EOPNOTSUPP) {
		return errNoWay
	}
	return err
}
