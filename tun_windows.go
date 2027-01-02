//go:build windows

package main

import (
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	wintunDLL = syscall.NewLazyDLL("wintun.dll")
	kernel32  = syscall.NewLazyDLL("kernel32.dll")

	wintunCreateAdapter      = wintunDLL.NewProc("WintunCreateAdapter")
	wintunOpenAdapter        = wintunDLL.NewProc("WintunOpenAdapter")
	wintunCloseAdapter       = wintunDLL.NewProc("WintunCloseAdapter")
	wintunStartSession       = wintunDLL.NewProc("WintunStartSession")
	wintunEndSession         = wintunDLL.NewProc("WintunEndSession")
	wintunReceivePacket      = wintunDLL.NewProc("WintunReceivePacket")
	wintunReleaseReceivePkt  = wintunDLL.NewProc("WintunReleaseReceivePacket")
	wintunAllocateSendPacket = wintunDLL.NewProc("WintunAllocateSendPacket")
	wintunSendPacket         = wintunDLL.NewProc("WintunSendPacket")
	wintunGetReadWaitEvent   = wintunDLL.NewProc("WintunGetReadWaitEvent")
	waitForSingleObject      = kernel32.NewProc("WaitForSingleObject")
)

const errorNoMoreItems = syscall.Errno(259)

type windowsTUN struct {
	adapter   uintptr
	session   uintptr
	readEvent uintptr
	name      string
	closed    atomic.Bool
}

func wintunString(s string) (*uint16, error) {
	return syscall.UTF16PtrFromString(s)
}

func openVPNDevice(name string, _ int, l2 bool) (vpnDevice, error) {
	if l2 {
		return nil, errors.New("VPN L2/TAP mode is only supported on Linux/OpenWrt")
	}
	if name == "" {
		name = "qsvpn0"
	}
	if err := wintunDLL.Load(); err != nil {
		return nil, fmt.Errorf("wintun.dll not found (place it next to quicssh-punch.exe or in PATH): %w", err)
	}
	pName, err := wintunString(name)
	if err != nil {
		return nil, err
	}
	pType, err := wintunString("quicssh-punch")
	if err != nil {
		return nil, err
	}
	adapter, _, err := wintunCreateAdapter.Call(uintptr(unsafe.Pointer(pName)), uintptr(unsafe.Pointer(pType)), 0)
	if adapter == 0 {
		adapter, _, err = wintunOpenAdapter.Call(uintptr(unsafe.Pointer(pName)))
	}
	if adapter == 0 {
		return nil, fmt.Errorf("WintunCreateAdapter: %w", err)
	}
	session, _, err := wintunStartSession.Call(adapter, uintptr(0x400000))
	if session == 0 {
		wintunCloseAdapter.Call(adapter)
		return nil, fmt.Errorf("WintunStartSession: %w", err)
	}
	readEvent, _, _ := wintunGetReadWaitEvent.Call(session)
	return &windowsTUN{adapter: adapter, session: session, readEvent: readEvent, name: name}, nil
}

func (t *windowsTUN) ReadPacket(p []byte) (int, error) {
	for {
		if t.closed.Load() {
			return 0, errors.New("tunnel closed")
		}
		var size uint32
		pkt, _, err := wintunReceivePacket.Call(t.session, uintptr(unsafe.Pointer(&size)))
		if pkt != 0 {
			n := int(size)
			if n > len(p) {
				n = len(p)
			}
			src := unsafe.Slice((*byte)(unsafe.Pointer(pkt)), n)
			copy(p, src)
			wintunReleaseReceivePkt.Call(t.session, pkt)
			return n, nil
		}
		if errno, ok := err.(syscall.Errno); ok && errno == errorNoMoreItems {
			if t.readEvent != 0 {
				waitForSingleObject.Call(t.readEvent, 500)
			} else {
				time.Sleep(time.Millisecond)
			}
			continue
		}
		return 0, fmt.Errorf("WintunReceivePacket: %w", err)
	}
}

func (t *windowsTUN) WritePacket(p []byte) (int, error) {
	if t.closed.Load() {
		return 0, errors.New("tunnel closed")
	}
	pkt, _, err := wintunAllocateSendPacket.Call(t.session, uintptr(len(p)))
	if pkt == 0 {
		return 0, fmt.Errorf("WintunAllocateSendPacket: %w", err)
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(pkt)), len(p)), p)
	wintunSendPacket.Call(t.session, pkt)
	return len(p), nil
}

func (t *windowsTUN) Close() error {
	if t.closed.CompareAndSwap(false, true) {
		wintunEndSession.Call(t.session)
		wintunCloseAdapter.Call(t.adapter)
	}
	return nil
}

func (t *windowsTUN) Name() string { return t.name }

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
	run := func(args ...string) error {
		out, err := exec.Command("netsh", args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("netsh %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	if err := run("interface", "ipv4", "set", "address", "name="+name,
		"static", ip4.String(), net.IP(mask).String()); err != nil {
		return err
	}
	_ = run("interface", "ipv4", "set", "interface", "name="+name, "mtu="+strconv.Itoa(mtu))
	gw := tunnelGateway(cidr)
	for _, r := range routes {
		args := []string{"interface", "ipv4", "add", "route", "prefix=" + r, "interface=" + name, "metric=5"}
		if gw != "" {
			args = append(args, "nexthop="+gw)
		}
		if err := run(args...); err != nil {
			return err
		}
	}
	return nil
}
