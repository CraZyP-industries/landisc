//go:build linux

package rip

import (
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

const sgIO = 0x2285

type sgIoHdr struct {
	interfaceID    int32
	dxferDirection int32
	cmdLen         uint8
	mxSbLen        uint8
	iovecCount     uint16
	dxferLen       uint32
	dxferp         uintptr
	sbp            uintptr
	timeout        uint32
	flags          uint32
	packID         int32
	usrPtr         uintptr
	status         uint8
	maskedStatus   uint8
	msgStatus      uint8
	sbLenWr        uint8
	hostStatus     uint16
	driverStatus   uint16
	resid          int32
	duration       uint32
	info           uint32
}

type linuxDevice struct {
	f *os.File
}

// Open opens an optical drive such as /dev/sr0 or /dev/cdrom.
func Open(path string) (Device, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	return &linuxDevice{f: f}, nil
}

func (d *linuxDevice) Close() error { return d.f.Close() }

func (d *linuxDevice) Exec(cdb []byte, dataIn int, out []byte) ([]byte, error) {
	sense := make([]byte, 32)
	buf := make([]byte, dataIn)
	hdr := sgIoHdr{
		interfaceID: 'S',
		cmdLen:      uint8(len(cdb)),
		mxSbLen:     uint8(len(sense)),
		timeout:     30000,
	}
	hdr.sbp = uintptr(unsafe.Pointer(&sense[0]))
	switch {
	case len(out) > 0:
		hdr.dxferDirection = -2 // SG_DXFER_TO_DEV
		hdr.dxferLen = uint32(len(out))
		hdr.dxferp = uintptr(unsafe.Pointer(&out[0]))
	case dataIn > 0:
		hdr.dxferDirection = -3 // SG_DXFER_FROM_DEV
		hdr.dxferLen = uint32(dataIn)
		hdr.dxferp = uintptr(unsafe.Pointer(&buf[0]))
	default:
		hdr.dxferDirection = -1 // SG_DXFER_NONE
	}
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, d.f.Fd(), sgIO, uintptr(unsafe.Pointer(&hdr))); errno != 0 {
		return nil, &CommandError{Op: cdb[0], Underlying: errno}
	}
	if hdr.status&0x3e == 0x02 || hdr.sbLenWr > 0 && senseKey(sense) != 0 {
		return buf[:transferred(hdr, dataIn)], &CommandError{Op: cdb[0], Key: senseKey(sense), ASC: senseASC(sense), ASCQ: senseASCQ(sense)}
	}
	if hdr.hostStatus != 0 || hdr.driverStatus&0x0f != 0 {
		return nil, &CommandError{Op: cdb[0], Underlying: fmt.Errorf("transport error host %x driver %x", hdr.hostStatus, hdr.driverStatus)}
	}
	return buf[:transferred(hdr, dataIn)], nil
}

func transferred(h sgIoHdr, n int) int {
	t := n - int(h.resid)
	if t < 0 {
		return 0
	}
	if t > n {
		return n
	}
	return t
}
