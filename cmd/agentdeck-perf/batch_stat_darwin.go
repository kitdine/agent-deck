package main

import "syscall"

func sourceChangeTime(stat *syscall.Stat_t) int64 { return stat.Ctimespec.Nano() }
