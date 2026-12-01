package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	// Linux generic ioctl numbers from <asm-generic/ioctls.h> and <asm-generic/ioctl.h>:
	// https://github.com/torvalds/linux/blob/master/include/uapi/asm-generic/ioctls.h
	ioctlTIOCSWINSZ = 0x5414
	ioctlTIOCGPTN   = 0x80045430
	ioctlTIOCSPTLCK = 0x40045431
)

type winsize struct {
	rows uint16
	cols uint16
	xpix uint16
	ypix uint16
}

func openPTY(rows, cols uint16) (*os.File, *os.File, error) {
	masterFD, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open /dev/ptmx: %w", err)
	}
	master := os.NewFile(uintptr(masterFD), "/dev/ptmx")

	var unlock int32
	if _, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		master.Fd(),
		ioctlTIOCSPTLCK,
		uintptr(unsafe.Pointer(&unlock)),
	); errno != 0 {
		_ = master.Close()
		return nil, nil, fmt.Errorf("unlock pty: %w", errno)
	}

	var ptyNum uint32
	if _, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		master.Fd(),
		ioctlTIOCGPTN,
		uintptr(unsafe.Pointer(&ptyNum)),
	); errno != 0 {
		_ = master.Close()
		return nil, nil, fmt.Errorf("get pty number: %w", errno)
	}

	slavePath := fmt.Sprintf("/dev/pts/%d", ptyNum)
	slaveFD, err := syscall.Open(slavePath, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("open %s: %w", slavePath, err)
	}
	slave := os.NewFile(uintptr(slaveFD), slavePath)

	ws := winsize{rows: rows, cols: cols}
	if _, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		master.Fd(),
		ioctlTIOCSWINSZ,
		uintptr(unsafe.Pointer(&ws)),
	); errno != 0 {
		_ = slave.Close()
		_ = master.Close()
		return nil, nil, fmt.Errorf("set pty window size: %w", errno)
	}

	return master, slave, nil
}
