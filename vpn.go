// VPN/TUN mode: carries raw IP packets over the punched UDP socket.
// Frames use a small header (magic + mode byte) and AES-256-GCM by default,
// keyed from -secret; -vpn-plain sends the IP packets unencrypted.
package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	vpnMagic         = "QVPN"
	vpnFlagPlain     = 0
	vpnFlagEncrypted = 1
	vpnNonceSize     = 12
)

type vpnCodec struct {
	plain bool
	aead  cipher.AEAD
}

type vpnDevice interface {
	ReadPacket([]byte) (int, error)
	WritePacket([]byte) (int, error)
	Close() error
	Name() string
}

type vpnState struct {
	codec *vpnCodec
	dev   vpnDevice
	peer  string
	l2    bool
	in    chan []byte

	mu        sync.Mutex
	peerByIP  map[string]string
	macByPeer map[string]string

	rxPkts  atomic.Int64
	txPkts  atomic.Int64
	rxBytes atomic.Int64
	txBytes atomic.Int64
	dropped atomic.Int64
}

var activeVPN *vpnState

func newVPNCodec(secret string, plain bool) (*vpnCodec, error) {
	if plain {
		return &vpnCodec{plain: true}, nil
	}
	if secret == "" {
		return nil, errors.New("VPN encryption requires -secret (or use -vpn-plain for unencrypted mode)")
	}
	sum := sha256.Sum256([]byte("quicssh-punch-vpn-v1\x00" + secret))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &vpnCodec{aead: aead}, nil
}

func (c *vpnCodec) seal(pkt []byte) ([]byte, error) {
	if c.plain {
		out := make([]byte, len(vpnMagic)+1+len(pkt))
		copy(out, vpnMagic)
		out[4] = vpnFlagPlain
		copy(out[5:], pkt)
		return out, nil
	}
	out := make([]byte, len(vpnMagic)+1+vpnNonceSize+len(pkt)+c.aead.Overhead())
	copy(out, vpnMagic)
	out[4] = vpnFlagEncrypted
	nonce := out[5 : 5+vpnNonceSize]
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	ct := c.aead.Seal(out[5+vpnNonceSize:5+vpnNonceSize], nonce, pkt, out[:5])
	return out[:5+vpnNonceSize+len(ct)], nil
}

func (c *vpnCodec) open(pkt []byte) ([]byte, bool) {
	if len(pkt) < len(vpnMagic)+1 || string(pkt[:4]) != vpnMagic {
		return nil, false
	}
	flag := pkt[4]
	if c.plain {
		if flag != vpnFlagPlain {
			return nil, false
		}
		return pkt[5:], len(pkt) > 5
	}
	if flag != vpnFlagEncrypted {
		return nil, false
	}
	if len(pkt) < 5+vpnNonceSize+c.aead.Overhead() {
		return nil, false
	}
	nonce := pkt[5 : 5+vpnNonceSize]
	pt, err := c.aead.Open(nil, nonce, pkt[5+vpnNonceSize:], pkt[:5])
	if err != nil {
		return nil, false
	}
	return pt, true
}

func isVPNPacket(pkt []byte) bool {
	return len(pkt) >= len(vpnMagic)+1 && string(pkt[:4]) == vpnMagic
}

func parseCSVList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func innerSrcIP(pkt []byte) string {
	if len(pkt) < 20 {
		return ""
	}
	switch pkt[0] >> 4 {
	case 4:
		return net.IP(pkt[12:16]).String()
	case 6:
		if len(pkt) < 40 {
			return ""
		}
		return net.IP(pkt[8:24]).String()
	}
	return ""
}

func innerDstIP(pkt []byte) string {
	if len(pkt) < 20 {
		return ""
	}
	switch pkt[0] >> 4 {
	case 4:
		return net.IP(pkt[16:20]).String()
	case 6:
		if len(pkt) < 40 {
			return ""
		}
		return net.IP(pkt[24:40]).String()
	}
	return ""
}

// ethernetIPs extracts the inner IPv4/IPv6 source and destination from an
// Ethernet frame (including optional 802.1Q/802.1ad VLAN tags).
func ethernetIPs(pkt []byte) (src, dst string) {
	if len(pkt) < 14 {
		return "", ""
	}
	off := 14
	et := binary.BigEndian.Uint16(pkt[12:14])
	for (et == 0x8100 || et == 0x88a8) && len(pkt) >= off+4 {
		et = binary.BigEndian.Uint16(pkt[off+2 : off+4])
		off += 4
	}
	switch et {
	case 0x0800:
		if len(pkt) < off+20 || pkt[off]>>4 != 4 {
			return "", ""
		}
		return net.IP(pkt[off+12 : off+16]).String(), net.IP(pkt[off+16 : off+20]).String()
	case 0x86dd:
		if len(pkt) < off+40 || pkt[off]>>4 != 6 {
			return "", ""
		}
		return net.IP(pkt[off+8 : off+24]).String(), net.IP(pkt[off+24 : off+40]).String()
	}
	return "", ""
}

func ethernetMACs(pkt []byte) (dst, src string, ok bool) {
	if len(pkt) < 14 {
		return "", "", false
	}
	return net.HardwareAddr(pkt[:6]).String(), net.HardwareAddr(pkt[6:12]).String(), true
}

func isUnicastMAC(mac string) bool {
	hw, err := net.ParseMAC(mac)
	if err != nil || len(hw) != 6 || hw[0]&1 != 0 {
		return false
	}
	for _, b := range hw {
		if b != 0 {
			return true
		}
	}
	return false
}

func innerIPs(pkt []byte, l2 bool) (src, dst string) {
	if l2 {
		return ethernetIPs(pkt)
	}
	return innerSrcIP(pkt), innerDstIP(pkt)
}

// tunnelGateway returns the other end of the tunnel subnet (network+1 unless
// that is our own address, then network+2).
func tunnelGateway(cidr string) string {
	ip, ipnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return ""
	}
	ip4 := ip.To4()
	base := ipnet.IP.Mask(ipnet.Mask).To4()
	if ip4 == nil || base == nil {
		return ""
	}
	gw := make(net.IP, 4)
	copy(gw, base)
	gw[3]++
	if gw.Equal(ip4) {
		gw[3]++
	}
	return gw.String()
}

func startVPN(conn *net.UDPConn) error {
	addr := strings.TrimSpace(*vpnAddr)
	bridge := strings.TrimSpace(*vpnBridge)
	if bridge != "" && !*vpnL2 {
		return errors.New("-vpn-bridge requires -vpn-l2")
	}
	if *vpnL2 && addr == "" && bridge == "" {
		return errors.New("with -vpn-l2, set -vpn-addr or -vpn-bridge")
	}
	if addr != "" {
		ip, _, err := net.ParseCIDR(addr)
		if err != nil || ip.To4() == nil {
			return fmt.Errorf("invalid -vpn-addr %q: IPv4 CIDR required", addr)
		}
	} else if !*vpnL2 {
		return errors.New("-vpn-addr is required with -vpn")
	}
	if *vpnMTU < 576 || *vpnMTU > 65000 {
		return fmt.Errorf("invalid -vpn-mtu %d (allowed 576-65000)", *vpnMTU)
	}
	codec, err := newVPNCodec(*secret, *vpnPlain)
	if err != nil {
		return err
	}
	routes := parseCSVList(*vpnRoutes)
	for _, r := range routes {
		if _, _, err := net.ParseCIDR(r); err != nil {
			return fmt.Errorf("invalid -vpn-routes entry %q", r)
		}
	}
	peer := strings.TrimSpace(*vpnPeer)
	if peer != "" {
		a, err := net.ResolveUDPAddr("udp", peer)
		if err != nil {
			return fmt.Errorf("invalid -vpn-peer %q: %w", peer, err)
		}
		peer = a.String()
	}
	dev, err := openVPNDevice(*vpnTunName, *vpnMTU, *vpnL2)
	if err != nil {
		return err
	}
	if err := configureVPNDevice(dev.Name(), addr, bridge, routes, *vpnMTU, *vpnL2); err != nil {
		dev.Close()
		return err
	}
	st := &vpnState{
		codec:     codec,
		dev:       dev,
		peer:      peer,
		l2:        *vpnL2,
		in:        make(chan []byte, 512),
		peerByIP:  map[string]string{},
		macByPeer: map[string]string{},
	}
	activeVPN = st
	go st.writeLoop()
	go st.readLoop(conn)
	log.Printf("vpn: %s addr %s mtu %d l2=%v bridge=%q encrypted=%v routes=%v peer=%q", dev.Name(), addr, *vpnMTU, *vpnL2, bridge, !*vpnPlain, routes, peer)
	return nil
}

func (v *vpnState) handlePacket(from *net.UDPAddr, frame []byte) {
	pt, ok := v.codec.open(frame)
	if !ok {
		v.dropped.Add(1)
		return
	}
	minLen := 20
	if v.l2 {
		minLen = 14
	}
	if len(pt) < minLen {
		v.dropped.Add(1)
		return
	}
	if v.l2 {
		if _, srcMAC, ok := ethernetMACs(pt); ok && isUnicastMAC(srcMAC) {
			v.mu.Lock()
			v.macByPeer[srcMAC] = from.String()
			v.mu.Unlock()
		}
	} else if src := innerSrcIP(pt); src != "" {
		v.mu.Lock()
		v.peerByIP[src] = from.String()
		v.mu.Unlock()
	}
	// Keep the shared UDP read loop non-blocking even if the TUN queue stalls.
	pkt := append([]byte(nil), pt...)
	select {
	case v.in <- pkt:
	default:
		v.dropped.Add(1)
	}
}

func (v *vpnState) writeLoop() {
	for pt := range v.in {
		if _, err := v.dev.WritePacket(pt); err != nil {
			log.Printf("vpn: tun write: %v", err)
			v.dropped.Add(1)
			continue
		}
		v.rxPkts.Add(1)
		v.rxBytes.Add(int64(len(pt)))
	}
}

func (v *vpnState) readLoop(conn *net.UDPConn) {
	buf := make([]byte, 65535)
	for {
		n, err := v.dev.ReadPacket(buf)
		if err != nil {
			log.Printf("vpn: tun read: %v", err)
			return
		}
		if n <= 0 {
			continue
		}
		pkt := buf[:n]
		var targets []string
		if v.l2 {
			targets = v.l2Targets(pkt)
		} else if peer := v.peerFor(innerDstIP(pkt)); peer != "" {
			targets = []string{peer}
		}
		if len(targets) == 0 {
			v.dropped.Add(1)
			continue
		}
		frame, err := v.codec.seal(pkt)
		if err != nil {
			log.Printf("vpn: seal: %v", err)
			v.dropped.Add(1)
			continue
		}
		sent := false
		for _, peer := range targets {
			dst, err := net.ResolveUDPAddr("udp", peer)
			if err != nil {
				continue
			}
			if _, err := conn.WriteToUDP(frame, dst); err != nil {
				log.Printf("vpn: write peer %s: %v", peer, err)
				continue
			}
			sent = true
			countPeerPkt(peerTx, peer)
		}
		if !sent {
			v.dropped.Add(1)
			continue
		}
		v.txPkts.Add(1)
		v.txBytes.Add(int64(n))
		metricToPeer.Add(1)
	}
}

func (v *vpnState) peerFor(dstIP string) string {
	if dstIP != "" {
		v.mu.Lock()
		p := v.peerByIP[dstIP]
		v.mu.Unlock()
		if p != "" {
			return p
		}
	}
	if v.peer != "" {
		return v.peer
	}
	return pickClientPeer()
}

func (v *vpnState) l2Targets(pkt []byte) []string {
	dstMAC, _, ok := ethernetMACs(pkt)
	if !ok {
		return nil
	}
	if isUnicastMAC(dstMAC) {
		v.mu.Lock()
		ep := v.macByPeer[dstMAC]
		v.mu.Unlock()
		if ep != "" {
			return []string{ep}
		}
	}
	if v.peer != "" {
		return []string{v.peer}
	}
	if *role == "A" {
		v.mu.Lock()
		seen := map[string]bool{}
		var eps []string
		for _, ep := range v.macByPeer {
			if ep != "" && !seen[ep] {
				seen[ep] = true
				eps = append(eps, ep)
			}
		}
		v.mu.Unlock()
		if len(eps) > 0 {
			return eps
		}
		return peerList()
	}
	if peer := pickClientPeer(); peer != "" {
		return []string{peer}
	}
	return nil
}

func serviceMode() string {
	if activeVPN == nil {
		return "ssh"
	}
	return "vpn"
}

func vpnModeName() string {
	if activeVPN == nil {
		return "off"
	}
	if *vpnL2 {
		return "l2"
	}
	return "l3"
}

func (v *vpnState) stats() map[string]any {
	routes := parseCSVList(*vpnRoutes)
	if routes == nil {
		routes = []string{}
	}
	return map[string]any{
		"interface": v.dev.Name(),
		"addr":      *vpnAddr,
		"bridge":    strings.TrimSpace(*vpnBridge),
		"mtu":       *vpnMTU,
		"routes":    routes,
		"peer":      v.peer,
		"plain":     *vpnPlain,
		"l2":        *vpnL2,
		"rx_pkts":   v.rxPkts.Load(),
		"tx_pkts":   v.txPkts.Load(),
		"rx_bytes":  v.rxBytes.Load(),
		"tx_bytes":  v.txBytes.Load(),
		"dropped":   v.dropped.Load(),
	}
}
