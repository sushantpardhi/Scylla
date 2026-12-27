//go:build arm64 || amd64

package tt

import "unsafe"

//go:noescape
func prefetch(addr unsafe.Pointer)
