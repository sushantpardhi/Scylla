//go:build !arm64 && !amd64

package tt

import "unsafe"

func prefetch(_ unsafe.Pointer) {}
