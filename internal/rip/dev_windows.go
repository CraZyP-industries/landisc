//go:build windows

package rip

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// IOCTL_SCSI_PASS_THROUGH_DIRECT
const ioctlSCSIPassThroughDirect = 0x4d014

type scsiPassThroughDirect struct {
	Length             uint16
	ScsiStatus         uint8
	PathId             uint8
	TargetId           uint8
	Lun                uint8
	CdbLength          uint8
	SenseInfoLength    uint8
	DataIn             uint8
	DataTransferLength uint32
	TimeOutValue       uint32
	DataBuffer         uintptr
	SenseInfoOffset    uint32
	Cdb                [16]byte
}

type sptWithSense struct {
	spt   scsiPassThroughDirect
	fill  uint32
	sense [32]byte
}

type windowsDevice struct {
	h windows.Handle
}

// Open opens an optical drive such as D: or \\\\.\\D:.
func Open(path string) (Device, error) {
	if len(path) == 2 && path[1] == ':' {
		path = `\\\\.\\` + path
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		// Read-only access is enough for ripping when the drive allows it.
		h, err = windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", path, err)
		}
	}
	return &windowsDevice{h: h}, nil
}

func (d *windowsDevice) Close() error { return windows.CloseHandle(d.h) }

func (d *windowsDevice) Exec(cdb []byte, dataIn int, out []byte) ([]byte, error) {
	var s sptWithSense
	s.spt.Length = uint16(unsafe.Sizeof(s.spt))
	s.spt.CdbLength = uint8(len(cdb))
	s.spt.SenseInfoLength = uint8(len(s.sense))
	s.spt.TimeOutValue = 30
	s.spt.SenseInfoOffset = uint32(unsafe.Offsetof(s.sense))
	copy(s.spt.Cdb[:], cdb)
	buf := make([]byte, dataIn)
	switch {
	case len(out) > 0:
		s.spt.DataIn = 0 // SCSI_IOCTL_DATA_OUT
		s.spt.DataTransferLength = uint32(len(out))
		s.spt.DataBuffer = uintptr(unsafe.Pointer(&out[0]))
	case dataIn > 0:
		s.spt.DataIn = 1 // SCSI_IOCTL_DATA_IN
		s.spt.DataTransferLength = uint32(dataIn)
		s.spt.DataBuffer = uintptr(unsafe.Pointer(&buf[0]))
	default:
		s.spt.DataIn = 2 // SCSI_IOCTL_DATA_UNSPECIFIED
	}
	var ret uint32
	size := uint32(unsafe.Sizeof(s))
	err := windows.DeviceIoControl(d.h, ioctlSCSIPassThroughDirect, (*byte)(unsafe.Pointer(&s)), size, (*byte)(unsafe.Pointer(&s)), size, &ret, nil)
	if err != nil {
		return nil, &CommandError{Op: cdb[0], Underlying: err}
	}
	n := int(s.spt.DataTransferLength)
	if n > len(buf) {
		n = len(buf)
	}
	if s.spt.ScsiStatus != 0 {
		return buf[:n], &CommandError{Op: cdb[0], Key: senseKey(s.sense[:]), ASC: senseASC(s.sense[:]), ASCQ: senseASCQ(s.sense[:])}
	}
	return buf[:n], nil
}
