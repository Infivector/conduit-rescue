package main

import "syscall"

func atimeOf(st *syscall.Stat_t) (int64, int64) { return int64(st.Atim.Sec), int64(st.Atim.Nsec) }
