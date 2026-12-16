package update

import (
	"runtime"
	"syscall"
)

// nativeArch is the architecture of the Mac, which under Rosetta is not the binary's.
func nativeArch() string {
	if translated, err := syscall.SysctlUint32("sysctl.proc_translated"); err == nil && translated == 1 {
		return "arm64"
	}
	return runtime.GOARCH
}
