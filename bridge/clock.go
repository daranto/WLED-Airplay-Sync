package main

import (
	"syscall"
	"time"
	"unsafe"
)

const clockMonotonicRaw = 4

// now liefert CLOCK_MONOTONIC_RAW in ns, dieselbe Uhr wie Shairport-Syncs play_time.
func now() int64 {
	var ts syscall.Timespec
	if _, _, e := syscall.Syscall(syscall.SYS_CLOCK_GETTIME, clockMonotonicRaw, uintptr(unsafe.Pointer(&ts)), 0); e != 0 {
		panic("clock_gettime: " + e.Error())
	}
	return ts.Nano()
}

func ms(v float64) int64 { return int64(v * float64(time.Millisecond)) }
