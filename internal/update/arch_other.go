//go:build !darwin

package update

import "runtime"

func nativeArch() string { return runtime.GOARCH }
