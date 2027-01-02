//go:build !linux && !darwin && !windows

package main

import "fmt"

func openVPNDevice(name string, mtu int, l2 bool) (vpnDevice, error) {
	if l2 {
		return nil, fmt.Errorf("VPN L2/TAP mode is only supported on Linux/OpenWrt")
	}
	return nil, fmt.Errorf("VPN mode is not supported on this platform")
}

func configureVPNDevice(name, cidr, bridge string, routes []string, mtu int, l2 bool) error {
	if l2 {
		return fmt.Errorf("VPN L2/TAP mode is only supported on Linux/OpenWrt")
	}
	return fmt.Errorf("VPN mode is not supported on this platform")
}
