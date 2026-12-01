//go:build !darwin

package session

import "syscall"

const openNoFollow = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

func foreignMounts() ([]string, bool) { return nil, true }
