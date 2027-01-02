//go:build darwin

package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	darwinAFSystem      = 32
	darwinSockDgram     = 2
	darwinSysprotoCtl   = 2
	darwinAFSysControl  = 2
	darwinCtlIOCGInfo   = 0xc0644e03
	darwinUTUNOptIfname = 2
	darwinUTUNHeaderLen = 4
)

type darwinCtlInfo struct {
	ID   uint32
	Name [96]byte
}

type darwinSockaddrCtl struct {
	Len    uint8
	Family uint8
	Sys    uint16
	ID     uint32
	Unit   uint32
	Resv   [5]uint32
}

type darwinTUN struct {
	f    *os.File
	name string
}

func openVPNDevice(_ string, _ int, l2 bool) (vpnDevice, error) {
	if l2 {
		return nil, errors.New("VPN L2/TAP mode is only supported on Linux/OpenWrt")
	}
	fd, err := syscall.Socket(darwinAFSystem, darwinSockDgram, darwinSysprotoCtl)
	if err != nil {
		return nil, fmt.Errorf("socket utun: %w", err)
	}
	var info darwinCtlInfo
	copy(info.Name[:], "com.apple.net.utun_control")
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), darwinCtlIOCGInfo, uintptr(unsafe.Pointer(&info))); errno != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("CTLIOCGINFO: %w", errno)
	}
	sa := darwinSockaddrCtl{Len: uint8(unsafe.Sizeof(darwinSockaddrCtl{})), Family: darwinAFSystem, Sys: darwinAFSysControl, ID: info.ID}
	if _, _, errno := syscall.Syscall(syscall.SYS_CONNECT, uintptr(fd), uintptr(unsafe.Pointer(&sa)), uintptr(sa.Len)); errno != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("connect utun: %w", errno)
	}
	var nameBuf [32]byte
	nameLen := uint32(len(nameBuf))
	if _, _, errno := syscall.Syscall6(syscall.SYS_GETSOCKOPT, uintptr(fd), darwinSysprotoCtl, darwinUTUNOptIfname,
		uintptr(unsafe.Pointer(&nameBuf[0])), uintptr(unsafe.Pointer(&nameLen)), 0); errno != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("getsockopt utun name: %w", errno)
	}
	name := strings.TrimRight(string(nameBuf[:nameLen]), "\x00")
	if name == "" {
		syscall.Close(fd)
		return nil, errors.New("utun returned an empty interface name")
	}
	return &darwinTUN{f: os.NewFile(uintptr(fd), "utun"), name: name}, nil
}

func (t *darwinTUN) ReadPacket(p []byte) (int, error) {
	buf := make([]byte, len(p)+darwinUTUNHeaderLen)
	n, err := t.f.Read(buf)
	if err != nil {
		return 0, err
	}
	if n <= darwinUTUNHeaderLen {
		return 0, nil
	}
	payload := buf[darwinUTUNHeaderLen:n]
	if len(payload) > len(p) {
		payload = payload[:len(p)]
	}
	return copy(p, payload), nil
}

func (t *darwinTUN) WritePacket(p []byte) (int, error) {
	if len(p) < 1 {
		return 0, nil
	}
	var af uint32
	switch p[0] >> 4 {
	case 4:
		af = 2
	case 6:
		af = 30
	default:
		return 0, fmt.Errorf("unsupported IP version %d", p[0]>>4)
	}
	buf := make([]byte, darwinUTUNHeaderLen+len(p))
	binary.BigEndian.PutUint32(buf[:4], af)
	copy(buf[4:], p)
	if _, err := t.f.Write(buf); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (t *darwinTUN) Close() error { return t.f.Close() }
func (t *darwinTUN) Name() string { return t.name }

func configureVPNDevice(name, cidr, _ string, routes []string, mtu int, l2 bool) error {
	if l2 {
		return errors.New("VPN L2/TAP mode is only supported on Linux/OpenWrt")
	}
	ip, ipnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return err
	}
	ip4, mask := ip.To4(), ipnet.Mask
	if ip4 == nil || len(mask) != 4 {
		return fmt.Errorf("invalid IPv4 CIDR %q", cidr)
	}
	peer := tunnelGateway(cidr)
	if peer == "" || peer == ip4.String() {
		peer = ip4.String()
	}
	run := func(args ...string) error {
		out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	maskStr := net.IP(mask).String()
	if err := run("ifconfig", name, "inet", ip4.String(), peer, "netmask", maskStr, "mtu", strconv.Itoa(mtu), "up"); err != nil {
		return err
	}
	for _, r := range routes {
		if err := run("route", "-n", "add", "-net", r, "-interface", name); err != nil {
			return err
		}
	}
	return nil
}
