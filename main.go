// quicssh-punch: fixed-port UDP hole puncher + relay for quicssh.
// One UDP socket per side is used both for STUN/punch and for the QUIC relay,
// so the NAT mapping that gets punched is the one QUIC actually uses.
package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	stunMagic = 0x2112A442
)

var (
	port        = flag.Int("port", 0, "fixed UDP port to bind")
	target      = flag.String("target", "", "local host:port to relay to (server mode); empty = client mode")
	topic       = flag.String("topic", "", "rendezvous topic on the ntfy server")
	rendezvous  = flag.String("rendezvous", "https://ntfy.sh", "ntfy server base URL for rendezvous (any ntfy-compatible server)")
	role        = flag.String("role", "", "role name, e.g. A or B")
	peerStatic  = flag.String("peer", "", "static peer IP:port (skips rendezvous, for testing)")
	stunServer  = flag.String("stun", "", "STUN server(s), comma-separated; empty uses built-in public fallback list")
	stunServer2 = flag.String("stun2", "", "secondary STUN server(s) for NAT-type detection, comma-separated; empty uses built-in list")
	relay       = flag.String("relay", "", "relay address used when direct punch stalls")
	secret      = flag.String("secret", "", "shared secret for rendezvous auth and punch obfuscation")
	metricsAddr = flag.String("metrics", "", "HTTP listen address for health/metrics (empty disables)")
	tuiMode     = flag.Bool("tui", false, "full-screen terminal dashboard for control and status")
	allowDup    = flag.Bool("allow-duplicate-role", false, "start even if another endpoint last announced this -role")
	vpnMode     = flag.Bool("vpn", false, "enable VPN/TUN tunnel over the punched UDP path")
	vpnAddr     = flag.String("vpn-addr", "", "VPN TUN IPv4 address in CIDR, e.g. 10.250.0.2/24 (optional with -vpn-l2 -vpn-bridge)")
	vpnRoutes   = flag.String("vpn-routes", "", "comma-separated remote CIDRs routed through the VPN TUN")
	vpnPeer     = flag.String("vpn-peer", "", "VPN gateway/peer IP:port override (default: punched peer)")
	vpnTunName  = flag.String("vpn-tun", "qsvpn0", "VPN TUN/TAP interface name (Linux/Windows; macOS uses utun)")
	vpnMTU      = flag.Int("vpn-mtu", 1280, "VPN TUN/TAP MTU")
	vpnPlain    = flag.Bool("vpn-plain", false, "disable VPN encryption for lower overhead (insecure)")
	vpnL2       = flag.Bool("vpn-l2", false, "use Linux/OpenWrt L2 TAP (Ethernet) mode instead of L3 TUN; both ends must enable")
	vpnBridge   = flag.String("vpn-bridge", "", "optional Linux/OpenWrt bridge to attach the L2 TAP to, e.g. br-lan")
)

var defaultSTUNServers = []string{
	"stun.l.google.com:19302",
	"stun.rtc.yandex.net:3478",
	"stun.chat.bilibili.com:3478",
	"stun.nextcloud.com:3478",
	"stun.miwifi.com:3478",
}

var defaultSTUN2Servers = []string{
	"stun1.l.google.com:19302",
	"stun.sipnet.ru:3478",
	"stun.miwifi.com:3478",
	"stun.douyucdn.cn:18000",
	"stun.telnyx.com:3478",
}

// punchMagic is derived from secret when set, otherwise the legacy value.
var punchMagic = "PUN0"

const probeReqMagic = "PNG0"
const probeRespMagic = "PON0"

// lastPeerProbe is set whenever any packet is received from the peer, so
// punchLoop can tell "punch forming" apart from "punch silently blocked".
var lastPeerProbe atomic.Int64

var curPeer atomic.Value       // latest known peer endpoint (mirrors peerEp)
var effectiveRole atomic.Value // role actually used, after duplicate-role renaming

var (
	selfEp        atomic.Value // our public endpoint as ip:port
	peerEp        atomic.Value // latest known peer endpoint
	clientAddr    atomic.Value // address of the local quicssh side
	lastStunReply atomic.Int64 // unix nanos of the latest STUN binding response
)

type endpoint struct {
	ip   string
	port int
}

func (e endpoint) String() string { return fmt.Sprintf("%s:%d", e.ip, e.port) }

// ---- shared state for features (NAT type, peers, metrics) ----
var (
	natType        atomic.Value
	usingRelay     atomic.Bool
	peerTableMu    sync.Mutex
	peerTable      = map[string]string{}
	peerSetMu      sync.Mutex
	peerSet        = map[string]time.Time{}
	peerLastSeen   = map[string]int64{}
	peerLastWarnMu sync.Mutex
	peerLastWarn   = map[string]time.Time{}
	peerLastPkt    = map[string]int64{}            // last packet actually received per endpoint
	peerProbeAt    = map[string]int64{}            // outstanding probe timestamp per endpoint
	peerRTT        = map[string]int64{}            // last measured RTT per endpoint, microseconds
	peerRx         = map[string]int64{}            // data packets received per endpoint
	peerTx         = map[string]int64{}            // data packets sent per endpoint
	peerAnnounce   = map[string]int64{}            // last rendezvous publish per role
	peerSeen       = map[string]map[string]int64{} // recent endpoints per role: role -> endpoint -> time
	punchPaused    atomic.Bool
	relayDisabled  atomic.Bool // user forced relay off; suppresses fallback
	metricPeerPkts atomic.Int64
	metricToPeer   atomic.Int64
	metricLastRTT  atomic.Int64 // microseconds
	metricRVFail   atomic.Int64
)

func main() {
	flag.Parse()
	if *port == 0 || *role == "" {
		log.Fatal("-port and -role are required")
	}
	effectiveRole.Store(*role)
	if *secret != "" {
		h := sha256.Sum256([]byte(*secret))
		punchMagic = string(h[:4])
	}
	conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: *port})
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	log.Printf("listening on udp/%d", *port)
	natType.Store("unknown")

	var targetAddr *net.UDPAddr
	if *peerStatic != "" {
		peerEp.Store(*peerStatic)
		curPeer.Store(*peerStatic)
		addPeer(*peerStatic)
	}
	if *target != "" {
		if targetAddr, err = net.ResolveUDPAddr("udp", *target); err != nil {
			log.Fatal(err)
		}
	}

	if *vpnMode {
		if err := startVPN(conn); err != nil {
			log.Fatalf("vpn: %v", err)
		}
	}

	if *metricsAddr != "" {
		go startMetrics(*metricsAddr)
	}
	if *tuiMode {
		startTUI()
		defer stopTUI()
	}

	go stunLoop(conn)
	if *topic != "" && *peerStatic == "" {
		go rendezvousLoop()
	}
	go punchLoop(conn)
	go detectNAT()

	buf := make([]byte, 65535)
	for {
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			log.Print(err)
			continue
		}
		pkt := buf[:n]

		// probe reply (peer -> us)
		if len(pkt) >= 12 && string(pkt[:4]) == probeRespMagic {
			now := time.Now()
			peerSetMu.Lock()
			if ts := peerProbeAt[src.String()]; ts > 0 {
				rtt := now.Sub(time.Unix(0, ts)).Microseconds()
				peerRTT[src.String()] = rtt
				metricLastRTT.Store(rtt)
				delete(peerProbeAt, src.String())
			}
			peerSetMu.Unlock()
			lastPeerProbe.Store(now.UnixNano())
			touchPeer(src.String())
			continue
		}
		// probe request (peer -> us): echo timestamp
		if len(pkt) >= 12 && string(pkt[:4]) == probeReqMagic {
			resp := make([]byte, 12)
			copy(resp[:4], probeRespMagic)
			copy(resp[4:], pkt[4:12])
			conn.WriteToUDP(resp, src)
			lastPeerProbe.Store(time.Now().UnixNano())
			touchPeer(src.String())
			continue
		}

		if isSTUN(pkt) {
			if ep := parseSTUN(pkt); ep != nil {
				lastStunReply.Store(time.Now().UnixNano())
				s := ep.String()
				if old, _ := selfEp.Load().(string); old != s {
					log.Printf("public endpoint %s", s)
				}
				selfEp.Store(s)
			}
			continue
		}
		if len(pkt) >= 4 && string(pkt[:4]) == punchMagic {
			peerEp.Store(src.String()) // learn the real mapping from the punch itself
			curPeer.Store(src.String())
			lastPeerProbe.Store(time.Now().UnixNano())
			addPeer(src.String())
			touchPeer(src.String())
			if usingRelay.Load() && *relay != "" && src.String() != *relay {
				usingRelay.Store(false)
				log.Printf("direct peer resumed: %s", src.String())
			}
			continue
		}
		if activeVPN != nil && isVPNPacket(pkt) {
			activeVPN.handlePacket(src, pkt)
			lastPeerProbe.Store(time.Now().UnixNano())
			touchPeer(src.String())
			metricPeerPkts.Add(1)
			continue
		}
		if targetAddr != nil && src.String() == targetAddr.String() {
			// reply from local target: broadcast to all peers (multi-peer)
			for _, p := range peerList() {
				if a, err := net.ResolveUDPAddr("udp", p); err == nil {
					if _, err := conn.WriteToUDP(pkt, a); err == nil {
						countPeerPkt(peerTx, p)
					}
				}
			}
			continue
		}
		if isLocal(src.IP) {
			// local quicssh side (client or server)
			clientAddr.Store(src.String())
			metricToPeer.Add(1)
			if p := pickClientPeer(); p != "" {
				if a, err := net.ResolveUDPAddr("udp", p); err == nil {
					if _, err := conn.WriteToUDP(pkt, a); err == nil {
						countPeerPkt(peerTx, p)
					}
				}
			}
			continue
		}
		// external: a peer (multi-peer capable)
		peerEp.Store(src.String())
		addPeer(src.String())
		touchPeer(src.String())
		countPeerPkt(peerRx, src.String())
		lastPeerProbe.Store(time.Now().UnixNano())
		metricPeerPkts.Add(1)
		if targetAddr != nil {
			conn.WriteToUDP(pkt, targetAddr)
		} else if c, _ := clientAddr.Load().(string); c != "" {
			if a, err := net.ResolveUDPAddr("udp", c); err == nil {
				conn.WriteToUDP(pkt, a)
			}
		}
	}
}

func parseSTUNServers(s string, fallback []string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		out = append(out, fallback...)
	}
	return out
}

func stunLoop(conn *net.UDPConn) {
	servers := parseSTUNServers(*stunServer, defaultSTUNServers)
	const replyWait = 2 * time.Second
	const probeGap = 20 * time.Second
	idx := 0
	var raddr *net.UDPAddr
	for {
		if raddr == nil {
			addr, err := net.ResolveUDPAddr("udp", servers[idx])
			if err != nil {
				log.Printf("stun resolve %s: %v", servers[idx], err)
				idx = (idx + 1) % len(servers)
				time.Sleep(time.Second)
				continue
			}
			raddr = addr
		}
		req := make([]byte, 20)
		binary.BigEndian.PutUint16(req[0:], 0x0001) // binding request
		binary.BigEndian.PutUint32(req[4:], stunMagic)
		rand.Read(req[8:])
		sent := time.Now().UnixNano()
		if _, err := conn.WriteToUDP(req, raddr); err != nil {
			log.Printf("stun send %s: %v", servers[idx], err)
			raddr = nil
			idx = (idx + 1) % len(servers)
			time.Sleep(time.Second)
			continue
		}
		time.Sleep(replyWait)
		if lastStunReply.Load() < sent {
			raddr = nil
			idx = (idx + 1) % len(servers)
			continue
		}
		time.Sleep(probeGap - replyWait)
	}
}

var stunProbeTimeout = 2 * time.Second

func stunProbe(server string) (*endpoint, error) {
	raddr, err := net.ResolveUDPAddr("udp", server)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp", nil)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	req := make([]byte, 20)
	binary.BigEndian.PutUint16(req[0:], 0x0001)
	binary.BigEndian.PutUint32(req[4:], stunMagic)
	rand.Read(req[8:])
	if _, err := conn.WriteToUDP(req, raddr); err != nil {
		return nil, err
	}
	conn.SetReadDeadline(time.Now().Add(stunProbeTimeout))
	buf := make([]byte, 2000)
	n, _, err := conn.ReadFromUDP(buf)
	if err != nil {
		return nil, err
	}
	if !isSTUN(buf[:n]) {
		return nil, fmt.Errorf("bad stun response")
	}
	ep := parseSTUN(buf[:n])
	if ep == nil {
		return nil, fmt.Errorf("no mapped address")
	}
	return ep, nil
}

func stunProbeAny(servers []string) (*endpoint, error) {
	var lastErr error
	for _, server := range servers {
		ep, err := stunProbe(server)
		if err == nil {
			return ep, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no stun servers configured")
	}
	return nil, lastErr
}

func detectNAT() {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if s, _ := selfEp.Load().(string); s != "" {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	s, _ := selfEp.Load().(string)
	if s == "" {
		natType.Store("unknown")
		return
	}
	sec, err := stunProbeAny(parseSTUNServers(*stunServer2, defaultSTUN2Servers))
	if err != nil {
		log.Printf("nat detect: %v", err)
		natType.Store("unknown")
		return
	}
	if sec.String() == s {
		natType.Store("cone")
	} else {
		natType.Store("symmetric/restricted")
	}
	log.Printf("NAT type: %s (primary=%s secondary=%s)", natType.Load(), s, sec.String())
}

func punchLoop(conn *net.UDPConn) {
	var lastProbe time.Time
	for {
		if punchPaused.Load() {
			time.Sleep(5 * time.Second)
			continue
		}
		peers := peerList()
		if len(peers) == 0 {
			if p, _ := peerEp.Load().(string); p != "" {
				peers = []string{p}
			}
		}
		if len(peers) == 0 {
			time.Sleep(5 * time.Second)
			continue
		}
		now := time.Now()
		for _, p := range peers {
			if a, err := net.ResolveUDPAddr("udp", p); err == nil {
				conn.WriteToUDP([]byte(punchMagic), a)
			}
		}
		// periodic latency probe (all peers)
		if now.Sub(lastProbe) >= 30*time.Second {
			for _, p := range peers {
				if a, err := net.ResolveUDPAddr("udp", p); err == nil {
					ts := now.UnixNano()
					buf := make([]byte, 12)
					copy(buf[:4], probeReqMagic)
					binary.BigEndian.PutUint64(buf[4:], uint64(ts))
					if _, err := conn.WriteToUDP(buf, a); err == nil {
						peerSetMu.Lock()
						peerProbeAt[p] = ts
						peerSetMu.Unlock()
					}
				}
			}
			lastProbe = now
		}
		// relay fallback (global)
		if *relay != "" && !usingRelay.Load() && !relayDisabled.Load() {
			stalled := false
			for _, p := range peers {
				peerSetMu.Lock()
				last := peerLastSeen[p]
				peerSetMu.Unlock()
				if last == 0 || now.Sub(time.Unix(0, last)) > 2*time.Minute {
					stalled = true
					break
				}
			}
			if stalled {
				log.Printf("direct punch stalled; falling back to relay %s", *relay)
				addPeer(*relay)
				usingRelay.Store(true)
			}
		}
		// per-peer liveness warning
		for _, p := range peers {
			peerSetMu.Lock()
			last := peerLastSeen[p]
			lastW := peerLastWarn[p]
			peerSetMu.Unlock()
			var silent time.Duration
			if last == 0 {
				silent = 2 * time.Minute
			} else {
				silent = now.Sub(time.Unix(0, last))
			}
			if silent > 2*time.Minute && now.Sub(lastW) > 5*time.Minute {
				log.Printf("no packets from peer %s for %v — peer is down or its NAT is dropping our probes", p, silent.Round(time.Minute))
				peerSetMu.Lock()
				peerLastWarn[p] = now
				peerSetMu.Unlock()
			}
		}
		time.Sleep(5 * time.Second)
	}
}

func rendezvousLoop() {
	url := strings.TrimSuffix(*rendezvous, "/") + "/" + *topic
	hc := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			ForceAttemptHTTP2: false, // pin HTTP/1.1
			DialContext:       (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		},
	}
	var failures int
	var firstFail time.Time
	var lastPost time.Time
	var lastConflictWarn time.Time
	var lastSelf string
	var postBlockedUntil time.Time
	const (
		heartbeat      = 1 * time.Hour
		minPostGap     = 15 * time.Minute
		pollInterval   = 20 * time.Second
		postRetryDelay = 60 * time.Second
	)
	runRole := *role
	if !*allowDup {
		newRole, conflict, err := resolveRole(url, hc, *role)
		if err != nil {
			log.Printf("role check skipped: %v", err)
		} else if newRole != *role {
			log.Printf("role %q is active at %s; using generated role %q", *role, conflict, newRole)
			runRole = newRole
		}
	}
	effectiveRole.Store(runRole)
	// ntfy.sh free tier: 250 messages/day/visitor (IP) and 1 req/5s after a
	// 60 burst. Posting every 10s burns the daily cap in ~40 min, which is
	// what silenced rendezvous in the first place. Publish changes only after
	// minPostGap, plus a slow heartbeat, and pull cached messages (12h) so a
	// peer that is currently rate-limited still learns the last endpoint.
	for {
		good := true
		resp, err := hc.Get(url + "/json?poll=1&since=12h")
		if err != nil {
			log.Printf("rv get: %v", err)
			good = false
			time.Sleep(30 * time.Second)
		} else if resp.StatusCode == http.StatusTooManyRequests {
			d := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now(), 60*time.Second)
			log.Printf("rv get: HTTP 429 (rate limited) — backing off %v", d.Round(time.Second))
			resp.Body.Close()
			good = false
			time.Sleep(d)
		} else if resp.StatusCode != http.StatusOK {
			log.Printf("rv get: HTTP %d", resp.StatusCode)
			resp.Body.Close()
			good = false
		} else {
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			body, announces := parseRVFeed(raw)
			recordAnnounces(announces)
			updatePeerTable(body, runRole, *secret)
			pruneStalePeers()
			if txt := roleConflictText(); txt != "" && time.Since(lastConflictWarn) > 10*time.Minute {
				log.Printf("duplicate role announced: %s (give each device a unique -role)", txt)
				lastConflictWarn = time.Now()
			}
			if ep := peerFromLines(body, runRole, *secret); ep != "" {
				if cur, _ := peerEp.Load().(string); cur != ep {
					log.Printf("peer endpoint %s", ep)
				}
				peerEp.Store(ep)
				curPeer.Store(ep)
				addPeer(ep)
			}
		}

		s, _ := selfEp.Load().(string)
		if s != "" && !time.Now().Before(postBlockedUntil) && needPost(s, lastSelf, lastPost, time.Now(), heartbeat, minPostGap) {
			msg := runRole + " " + s
			if *secret != "" {
				msg += " " + signMessage(*secret, runRole, s)
			}
			resp, err := hc.Post(url, "text/plain", strings.NewReader(msg))
			if err != nil {
				log.Printf("rv post: %v", err)
				good = false
				postBlockedUntil = time.Now().Add(postRetryDelay)
			} else if resp.StatusCode == http.StatusTooManyRequests {
				d := parseRetryAfter(resp.Header.Get("Retry-After"), time.Now(), postRetryDelay)
				log.Printf("rv post: HTTP 429 (rate limited) — backing off %v", d.Round(time.Second))
				resp.Body.Close()
				good = false
				postBlockedUntil = time.Now().Add(d)
			} else if resp.StatusCode != http.StatusOK {
				log.Printf("rv post: HTTP %d", resp.StatusCode)
				resp.Body.Close()
				good = false
				postBlockedUntil = time.Now().Add(postRetryDelay)
			} else {
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				lastSelf, lastPost = s, time.Now()
			}
		}

		if good {
			if failures > 0 {
				log.Printf("rendezvous recovered after %v (%d failed cycles)", time.Since(firstFail).Round(time.Second), failures)
				failures = 0
				metricRVFail.Store(0)
			}
		} else {
			if failures == 0 {
				firstFail = time.Now()
			}
			failures++
			metricRVFail.Store(int64(failures))
			if failureShouldWarn(failures) {
				log.Printf("rendezvous failing for %v (%d consecutive cycles)", time.Since(firstFail).Round(time.Second), failures)
			}
		}
		time.Sleep(pollInterval)
	}
}

// parseRetryAfter returns the delay requested by a Retry-After header,
// falling back to def when the header is missing or unparseable.
func parseRetryAfter(v string, now time.Time, def time.Duration) time.Duration {
	v = strings.TrimSpace(v)
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return def
}

func startMetrics(addr string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/peers", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(peersJSON())
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		curEp, _ := curPeer.Load().(string)
		snap := map[string]any{
			"role":                roleName(),
			"configured_role":     *role,
			"mode":                serviceMode(),
			"vpn_mode":            vpnModeName(),
			"public":              selfEp.Load(),
			"nat_type":            natType.Load(),
			"peer":                curEp,
			"using_relay":         usingRelay.Load(),
			"packets_from_peer":   metricPeerPkts.Load(),
			"packets_to_peer":     metricToPeer.Load(),
			"last_peer_packet":    lastPeerProbe.Load(),
			"last_rtt_us":         metricLastRTT.Load(),
			"peer_count":          len(peerList()),
			"peers":               peersJSON(),
			"role_conflicts":      roleConflicts(),
			"rendezvous_failures": metricRVFail.Load(),
			"vpn_enabled":         activeVPN != nil,
		}
		if activeVPN != nil {
			for k, v := range activeVPN.stats() {
				snap["vpn_"+k] = v
			}
		}
		_ = json.NewEncoder(w).Encode(snap)
	})
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Printf("metrics: %v", err)
	}
}

type peerJSON struct {
	Name         string `json:"name"`
	Endpoint     string `json:"endpoint"`
	State        string `json:"state"`
	RTTus        int64  `json:"rtt_us"`
	Rx           int64  `json:"rx"`
	Tx           int64  `json:"tx"`
	LastPacketMs int64  `json:"last_packet_ms"` // -1 if never
	AnnouncedMs  int64  `json:"announced_ms"`   // -1 if never announced
	Online       bool   `json:"online"`
}

// peersJSON is the device roster shown by /peers: one entry per known device,
// latest endpoint per role, no relay infrastructure row.
func peersJSON() []peerJSON {
	rows := tuiPeerRows()
	out := make([]peerJSON, 0, len(rows))
	for _, p := range rows {
		if *relay != "" && p.endpoint == *relay {
			continue
		}
		state, _ := peerState(p.name, p.endpoint)
		peerSetMu.Lock()
		rtt, rx, tx, last := peerRTT[p.endpoint], peerRx[p.endpoint], peerTx[p.endpoint], peerLastPkt[p.endpoint]
		peerSetMu.Unlock()
		ago := int64(-1)
		if last > 0 {
			ago = time.Since(time.Unix(0, last)).Milliseconds()
		}
		announced := int64(-1)
		if age, ok := peerAnnounceAge(p.name); ok {
			announced = age.Milliseconds()
		}
		out = append(out, peerJSON{
			Name: p.name, Endpoint: p.endpoint, State: state,
			RTTus: rtt, Rx: rx, Tx: tx, LastPacketMs: ago,
			AnnouncedMs: announced, Online: peerOnline(p.name, p.endpoint),
		})
	}
	return out
}

func peerTableSnapshot() map[string]string {
	peerTableMu.Lock()
	defer peerTableMu.Unlock()
	out := make(map[string]string, len(peerTable))
	for k, v := range peerTable {
		out[k] = v
	}
	return out
}

type ntfyMsg struct {
	Event   string `json:"event"`
	Time    int64  `json:"time"`
	Message string `json:"message"`
}

// parseRVFeed turns ntfy's polled JSON stream into the plain "role endpoint
// [sig]" lines the rest of the code expects, plus the server timestamp of each
// recent announcement, grouped by role and endpoint.
func parseRVFeed(feed []byte) (string, map[string]map[string]int64) {
	var b strings.Builder
	seen := map[string]map[string]int64{}
	for _, line := range strings.Split(strings.TrimSpace(string(feed)), "\n") {
		var m ntfyMsg
		if json.Unmarshal([]byte(line), &m) != nil || m.Event != "message" || m.Message == "" {
			continue
		}
		b.WriteString(m.Message)
		b.WriteByte('\n')
		f := strings.Fields(m.Message)
		if len(f) < 2 || m.Time <= 0 {
			continue
		}
		if _, err := net.ResolveUDPAddr("udp", f[1]); err != nil {
			continue
		}
		if seen[f[0]] == nil {
			seen[f[0]] = map[string]int64{}
		}
		if ns := m.Time * int64(time.Second); ns > seen[f[0]][f[1]] {
			seen[f[0]][f[1]] = ns
		}
	}
	return b.String(), seen
}

func recordAnnounces(seen map[string]map[string]int64) {
	peerSetMu.Lock()
	for role, eps := range seen {
		if peerSeen[role] == nil {
			peerSeen[role] = map[string]int64{}
		}
		for ep, ts := range eps {
			if ts > peerAnnounce[role] {
				peerAnnounce[role] = ts
			}
			if ts > peerSeen[role][ep] {
				peerSeen[role][ep] = ts
			}
		}
	}
	peerSetMu.Unlock()
}

const (
	peerExpire         = 12 * time.Hour
	roleConflictWindow = 70 * time.Minute
)

// roleConflicts lists roles announced from more than one endpoint recently:
// two live devices are using the same role and will ignore each other.
func roleConflicts() map[string][]string {
	cutoff := time.Now().Add(-roleConflictWindow).UnixNano()
	peerSetMu.Lock()
	defer peerSetMu.Unlock()
	out := map[string][]string{}
	for role, eps := range peerSeen {
		var live []string
		for ep, ts := range eps {
			if ts >= cutoff {
				live = append(live, ep)
			}
		}
		if len(live) > 1 {
			sort.Strings(live)
			out[role] = live
		}
	}
	return out
}

func roleConflictText() string {
	conflicts := roleConflicts()
	if len(conflicts) == 0 {
		return ""
	}
	roles := make([]string, 0, len(conflicts))
	for role := range conflicts {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	parts := make([]string, 0, len(roles))
	for _, role := range roles {
		parts = append(parts, role+" ("+strings.Join(conflicts[role], ", ")+")")
	}
	return strings.Join(parts, "; ")
}

// checkRoleUnique returns the endpoint that most recently announced our role
// when that endpoint is not us. Older cached lines are ignored: the newest
// announcement owns the role.
// resolveRole returns the role to use. If the configured role is currently
// owned by another endpoint, it picks a readable "<role>-<word>" alternative.
func resolveRole(url string, hc *http.Client, configured string) (string, string, error) {
	var self string
	for i := 0; i < 100; i++ {
		self, _ = selfEp.Load().(string)
		if self != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if self == "" {
		return configured, "", fmt.Errorf("no public endpoint yet (STUN blocked?)")
	}
	resp, err := hc.Get(url + "/json?poll=1&since=12h")
	if err != nil {
		return configured, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return configured, "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return configured, "", err
	}
	_, seen := parseRVFeed(raw)
	role, conflict := pickRole(configured, self, seen, time.Now())
	return role, conflict, nil
}

var roleWords = []string{
	"red", "blue", "green", "gold", "mint", "coral", "amber", "teal",
	"fox", "owl", "lynx", "bear", "wolf", "otter", "hare", "crow",
	"pine", "wave", "star", "moon", "rain", "snow", "leaf", "rock",
}

// pickRole keeps the configured role when it is free (or ours), otherwise
// returns a deterministic, readable alternative plus the conflicting endpoint.
func pickRole(configured, self string, seen map[string]map[string]int64, now time.Time) (string, string) {
	owner, at := roleOwner(seen, configured)
	if owner == "" || owner == self || now.Sub(time.Unix(0, at)) > roleConflictWindow {
		return configured, ""
	}
	for attempt := 0; attempt < len(roleWords)+64; attempt++ {
		if cand := roleCandidate(configured, self, attempt); roleAvailable(seen, cand, self, now) {
			return cand, owner
		}
	}
	return configured, owner
}

func roleAvailable(seen map[string]map[string]int64, role, self string, now time.Time) bool {
	owner, at := roleOwner(seen, role)
	return owner == "" || owner == self || now.Sub(time.Unix(0, at)) > roleConflictWindow
}

func roleCandidate(configured, self string, attempt int) string {
	base := configured
	if len(base) > 15 {
		base = base[:15]
	}
	word := roleWords[(roleSeed(configured+"|"+self)+attempt)%len(roleWords)]
	cand := base + "-" + word
	if attempt >= len(roleWords) {
		cand += fmt.Sprintf("%d", attempt/len(roleWords)+1)
	}
	return cand
}

func roleSeed(s string) int {
	h := 0
	for _, r := range s {
		h = h*31 + int(r)
	}
	return h & 0x7fffffff
}

func roleName() string {
	if s, _ := effectiveRole.Load().(string); s != "" {
		return s
	}
	return *role
}

// roleOwner is the endpoint with the most recent announcement for role.
func roleOwner(seen map[string]map[string]int64, role string) (string, int64) {
	var ep string
	var at int64
	for e, ts := range seen[role] {
		if ts > at || (ts == at && e < ep) {
			ep, at = e, ts
		}
	}
	return ep, at
}

// pruneStalePeers drops roles that stopped announcing longer ago than the
// rendezvous cache window, so old networks and endpoints do not linger.
func pruneStalePeers() {
	cutoff := time.Now().Add(-peerExpire).UnixNano()
	fresh := map[string]bool{}
	var stale []string
	peerTableMu.Lock()
	peerSetMu.Lock()
	for role, ep := range peerTable {
		if ts := peerAnnounce[role]; ts > 0 && ts < cutoff {
			stale = append(stale, ep)
		} else {
			fresh[ep] = true
		}
	}
	for role, ts := range peerAnnounce {
		if ts < cutoff {
			delete(peerAnnounce, role)
		}
	}
	conflictCutoff := time.Now().Add(-roleConflictWindow).UnixNano()
	for role, eps := range peerSeen {
		for ep, ts := range eps {
			if ts < conflictCutoff {
				delete(eps, ep)
			}
		}
		if len(eps) == 0 {
			delete(peerSeen, role)
		}
	}
	peerSetMu.Unlock()
	peerTableMu.Unlock()

	for _, ep := range stale {
		if fresh[ep] || ep == *peerStatic || ep == *relay {
			continue
		}
		removePeer(ep)
	}
}

func updatePeerTable(body, role, secret string) {
	lines := strings.Split(strings.TrimSpace(body), "\n")
	var superseded []string
	peerTableMu.Lock()
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] == role {
			continue
		}
		if _, err := net.ResolveUDPAddr("udp", f[1]); err != nil {
			continue
		}
		if secret != "" {
			if len(f) < 3 || !validSig(secret, f[0], f[1], f[2]) {
				continue
			}
		}
		if prev := peerTable[f[0]]; prev != "" && prev != f[1] {
			superseded = append(superseded, prev)
		}
		peerTable[f[0]] = f[1]
		addPeer(f[1])
	}
	inUse := make(map[string]bool, len(peerTable))
	for _, ep := range peerTable {
		inUse[ep] = true
	}
	peerTableMu.Unlock()

	// A role that moved to a new public endpoint must not linger as a second,
	// unnamed device. Keep endpoints another role (or -peer/-relay) still uses.
	for _, ep := range superseded {
		if inUse[ep] || ep == *peerStatic || ep == *relay {
			continue
		}
		removePeer(ep)
	}
}

func addPeer(ep string) {
	if ep == "" {
		return
	}
	if _, err := net.ResolveUDPAddr("udp", ep); err != nil {
		return
	}
	peerSetMu.Lock()
	peerSet[ep] = time.Now()
	// The rendezvous cache is re-read every poll; only start the silence
	// clock on first discovery, not on every line that repeats it.
	if _, ok := peerLastSeen[ep]; !ok {
		peerLastSeen[ep] = time.Now().UnixNano()
	}
	peerSetMu.Unlock()
}

func removePeer(ep string) {
	peerSetMu.Lock()
	delete(peerSet, ep)
	delete(peerLastSeen, ep)
	delete(peerLastPkt, ep)
	delete(peerLastWarn, ep)
	delete(peerProbeAt, ep)
	delete(peerRTT, ep)
	delete(peerRx, ep)
	delete(peerTx, ep)
	peerSetMu.Unlock()
	var roles []string
	peerTableMu.Lock()
	for role, tableEP := range peerTable {
		if tableEP == ep {
			delete(peerTable, role)
			roles = append(roles, role)
		}
	}
	peerTableMu.Unlock()
	if len(roles) > 0 {
		peerSetMu.Lock()
		for _, role := range roles {
			delete(peerAnnounce, role)
			delete(peerSeen, role)
		}
		peerSetMu.Unlock()
	}
	if p, _ := peerEp.Load().(string); p == ep {
		peerEp.Store("")
	}
	if p, _ := curPeer.Load().(string); p == ep {
		curPeer.Store("")
	}
}

func peerList() []string {
	peerSetMu.Lock()
	defer peerSetMu.Unlock()
	out := make([]string, 0, len(peerSet))
	for ep := range peerSet {
		out = append(out, ep)
	}
	sort.Strings(out)
	return out
}

// pickClientPeer selects where local client traffic goes. The server uses
// role "A" by convention; prefer it when present so other announced devices
// (e.g. a phone) don't steal the relay. Fall back to the last known peer.
func pickClientPeer() string {
	peerTableMu.Lock()
	server := peerTable["A"]
	peerTableMu.Unlock()
	if server != "" {
		peerSetMu.Lock()
		_, ok := peerSet[server]
		peerSetMu.Unlock()
		if ok {
			return server
		}
	}
	if peers := peerList(); len(peers) > 0 {
		return peers[len(peers)-1]
	}
	p, _ := curPeer.Load().(string)
	return p
}

func touchPeer(ep string) {
	if ep == "" {
		return
	}
	peerSetMu.Lock()
	if _, ok := peerSet[ep]; ok {
		now := time.Now()
		peerSet[ep] = now
		peerLastSeen[ep] = now.UnixNano()
		peerLastPkt[ep] = now.UnixNano()
	}
	peerSetMu.Unlock()
}

// countPeerPkt bumps a per-device data counter; probe/punch traffic is not counted.
func countPeerPkt(m map[string]int64, ep string) {
	peerSetMu.Lock()
	if _, ok := peerSet[ep]; ok {
		m[ep]++
	}
	peerSetMu.Unlock()
}

func signMessage(secret, role, ep string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(role + " " + ep))
	return hex.EncodeToString(mac.Sum(nil))[:16]
}

func validSig(secret, role, ep, sig string) bool {
	if len(sig) != 16 {
		return false
	}
	return hmac.Equal([]byte(signMessage(secret, role, ep)), []byte(sig))
}

// peerFromLines extracts the latest valid peer endpoint published by a role
// other than self from an ntfy raw body.
func peerFromLines(body, role, secret string) string {
	lines := strings.Split(strings.TrimSpace(body), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		f := strings.Fields(lines[i])
		if len(f) < 2 || f[0] == role {
			continue
		}
		if _, err := net.ResolveUDPAddr("udp", f[1]); err != nil {
			continue
		}
		if secret != "" {
			if len(f) < 3 || !validSig(secret, f[0], f[1], f[2]) {
				continue
			}
		}
		return f[1]
	}
	return ""
}

func needPost(self, lastSelf string, lastPost, now time.Time, heartbeat, minChangeGap time.Duration) bool {
	if self == "" {
		return false
	}
	if lastPost.IsZero() {
		return true
	}
	if self != lastSelf {
		return now.Sub(lastPost) >= minChangeGap
	}
	return now.Sub(lastPost) >= heartbeat
}

func failureShouldWarn(failures int) bool {
	return failures == 3 || (failures > 0 && failures%30 == 0)
}

func peerSilence(peerSince time.Time, lastProbe int64, now time.Time) time.Duration {
	silent := now.Sub(peerSince)
	if lastProbe > 0 {
		silent = now.Sub(time.Unix(0, lastProbe))
	}
	return silent
}

func punchShouldWarn(silent time.Duration, lastWarn, now time.Time) bool {
	return silent > 2*time.Minute && now.Sub(lastWarn) > 5*time.Minute
}

// isLocal identifies the local quicssh client, which connects over loopback.
// Do not classify RFC1918 addresses as local: ZeroTier/LAN/WireGuard peers and
// relay/gateway endpoints often use private addresses and must be treated as
// external peers.
func isLocal(ip net.IP) bool {
	return ip.IsLoopback()
}

func isSTUN(b []byte) bool {
	return len(b) >= 20 && b[0]&0xC0 == 0 && binary.BigEndian.Uint32(b[4:8]) == stunMagic
}

func parseSTUN(b []byte) *endpoint {
	if len(b) < 20 {
		return nil
	}
	total := 20 + int(binary.BigEndian.Uint16(b[2:4]))
	for p := 20; p+4 <= len(b) && p+4 <= total; {
		typ := binary.BigEndian.Uint16(b[p:])
		alen := int(binary.BigEndian.Uint16(b[p+2:]))
		v := b[p+4:]
		if len(v) < alen {
			return nil
		}
		if typ == 0x0020 && alen >= 8 && v[1] == 0x01 { // XOR-MAPPED-ADDRESS
			return &endpoint{
				ip:   net.IPv4(v[4]^0x21, v[5]^0x12, v[6]^0xA4, v[7]^0x42).String(),
				port: int(binary.BigEndian.Uint16(v[2:4]) ^ 0x2112),
			}
		}
		if typ == 0x0001 && alen >= 8 && v[1] == 0x01 { // MAPPED-ADDRESS
			return &endpoint{
				ip:   net.IPv4(v[4], v[5], v[6], v[7]).String(),
				port: int(binary.BigEndian.Uint16(v[2:4])),
			}
		}
		p += 4 + alen + (4-alen%4)%4
	}
	return nil
}
