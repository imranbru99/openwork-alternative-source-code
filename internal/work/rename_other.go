//go:build !linux && !darwin

package work

func exclusive(int, string, int, string) error { return errNoWay }
