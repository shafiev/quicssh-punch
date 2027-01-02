//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

const (
	tunSetIFF = 0x400454ca
	iffTun    = 0x0001
	iffTap    = 0x0002
	iffNoPI   = 0x1000
)

type linuxIfReq struct {
	Name  [16]byte
	Flags uint16
	Pad   [22]byte
}

type linuxTUN struct {
	f    *os.File
	name string
}

func openVPNDevice(name string, _ int, l2 bool) (vpnDevice, error) {
	if name == "" {
		name = "qsvpn0"
	}
	if len(name) >= 16 {
		return nil, fmt.Errorf("interface name too long: %q", name)
	}
	fd, err := syscall.Open("/dev/net/tun", syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/net/tun: %w", err)
	}
	var ifr linuxIfReq
	copy(ifr.Name[:], name)
	if l2 {
		ifr.Flags = iffTap | iffNoPI
	} else {
		ifr.Flags = iffTun | iffNoPI
	}
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), tunSetIFF, uintptr(unsafe.Pointer(&ifr)))
	if errno != 0 {
		syscall.Close(fd)
		kind := "TUN"
		if l2 {
			kind = "TAP"
		}
		return nil, fmt.Errorf("%sSETIFF %s: %w", kind, name, errno)
	}
	actual := string(ifr.Name[:])
	if i := strings.IndexByte(actual, 0); i >= 0 {
		actual = actual[:i]
	}
	return &linuxTUN{f: os.NewFile(uintptr(fd), "/dev/net/tun"), name: actual}, nil
}

func (t *linuxTUN) ReadPacket(p []byte) (int, error)  { return t.f.Read(p) }
func (t *linuxTUN) WritePacket(p []byte) (int, error) { return t.f.Write(p) }
func (t *linuxTUN) Close() error                      { return t.f.Close() }
func (t *linuxTUN) Name() string                      { return t.name }

func configureVPNDevice(name, cidr, bridge string, routes []string, mtu int, l2 bool) error {
	ipPath := "ip"
	if _, err := exec.LookPath(ipPath); err != nil {
		if _, serr := os.Stat("/sbin/ip"); serr == nil {
			ipPath = "/sbin/ip"
		}
	}
	run := func(args ...string) error {
		out, err := exec.Command(ipPath, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("ip %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	if err := run("link", "set", "dev", name, "mtu", strconv.Itoa(mtu)); err != nil {
		return err
	}
	if l2 && bridge != "" {
		if err := run("link", "set", "dev", name, "master", bridge); err != nil {
			return err
		}
	}
	if err := run("link", "set", "dev", name, "up"); err != nil {
		return err
	}
	if cidr != "" {
		if err := run("addr", "add", cidr, "dev", name); err != nil {
			return err
		}
	}
	for _, r := range routes {
		if err := run("route", "replace", r, "dev", name); err != nil {
			return err
		}
	}
	return nil
}
