package files

import "syscall"

func quieten() { _ = syscall.Setpriority(syscall.PRIO_PROCESS, syscall.Gettid(), 15) }
