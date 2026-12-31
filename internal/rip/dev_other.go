//go:build !linux && !windows

package rip

import (
	"fmt"
	"runtime"
)

// Open is not implemented on this system. On macOS, raw SCSI access to
// optical drives needs the IOKit SCSITaskUserClient interface, which
// landisc-rip does not use yet. Rip the disc on Linux or Windows, or with a
// tool that writes BIN/CUE with raw 2352-byte sectors.
func Open(path string) (Device, error) {
	return nil, fmt.Errorf("landisc-rip cannot access optical drives on %s yet; use Linux or Windows", runtime.GOOS)
}
