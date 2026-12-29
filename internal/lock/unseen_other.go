//go:build !linux

package lock

func unseen() bool { return false }
