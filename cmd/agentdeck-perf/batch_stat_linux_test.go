package main

import (
	"syscall"
	"testing"
)

func TestLinuxSourceChangeTimeIncludesNanoseconds(t *testing.T) {
	stat := syscall.Stat_t{Ctim: syscall.Timespec{Sec: 12, Nsec: 345}}
	if got := sourceChangeTime(&stat); got != 12_000_000_345 {
		t.Fatalf("source change time = %d, want 12000000345", got)
	}
}
