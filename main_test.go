package main

import (
	"encoding/binary"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIsSTUN(t *testing.T) {
	b := make([]byte, 20)
	binary.BigEndian.PutUint16(b[0:], 0x0001)
	binary.BigEndian.PutUint32(b[4:], stunMagic)
	if !isSTUN(b) {
		t.Fatal("valid binding request not recognized")
	}
	if isSTUN([]byte{1, 2, 3}) {
		t.Fatal("short bytes reported as STUN")
	}
}

func makeSTUN(attrType uint16, port int, ip net.IP, xor bool) []byte {
	b := make([]byte, 32)
	binary.BigEndian.PutUint16(b[0:], 0x0101)
	binary.BigEndian.PutUint16(b[2:], 8)
	binary.BigEndian.PutUint32(b[4:], stunMagic)
	binary.BigEndian.PutUint16(b[20:], attrType)
	binary.BigEndian.PutUint16(b[22:], 8)
	b[24] = 0
	b[25] = 0x01
	p := port
	i := ip.To4()
	if xor {
		binary.BigEndian.PutUint16(b[26:], uint16(p)^0x2112)
		b[28] = i[0] ^ 0x21
		b[29] = i[1] ^ 0x12
		b[30] = i[2] ^ 0xA4
		b[31] = i[3] ^ 0x42
	} else {
		binary.BigEndian.PutUint16(b[26:], uint16(p))
		copy(b[28:], i)
	}
	return b
}

func TestParseSTUN(t *testing.T) {
	xor := makeSTUN(0x0020, 12345, net.IPv4(203, 0, 113, 9), true)
	ep := parseSTUN(xor)
	if ep == nil || ep.ip != "203.0.113.9" || ep.port != 12345 {
		t.Fatalf("xor-mapped: got %+v", ep)
	}
	mapped := makeSTUN(0x0001, 54321, net.IPv4(198, 51, 100, 7), false)
	ep = parseSTUN(mapped)
	if ep == nil || ep.ip != "198.51.100.7" || ep.port != 54321 {
		t.Fatalf("mapped: got %+v", ep)
	}
	if parseSTUN([]byte{1, 2, 3}) != nil {
		t.Fatal("short bytes should return nil")
	}
}

func TestParseSTUNServers(t *testing.T) {
	fallback := []string{"a:1", "b:2"}
	cases := []struct {
		in   string
		want string
	}{
		{"", "a:1,b:2"},
		{"  ", "a:1,b:2"},
		{"x:3", "x:3"},
		{" x:3 , , y:4 ", "x:3,y:4"},
	}
	for _, tc := range cases {
		got := strings.Join(parseSTUNServers(tc.in, fallback), ",")
		if got != tc.want {
			t.Fatalf("parseSTUNServers(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSTUNProbeAnyFallsBack(t *testing.T) {
	old := stunProbeTimeout
	stunProbeTimeout = 150 * time.Millisecond
	defer func() { stunProbeTimeout = old }()

	silent, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()

	good, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer good.Close()
	go func() {
		buf := make([]byte, 256)
		if n, addr, err := good.ReadFromUDP(buf); err == nil && n >= 20 {
			good.WriteToUDP(makeSTUN(0x0020, 4242, net.IPv4(203, 0, 113, 8), true), addr)
		}
	}()

	ep, err := stunProbeAny([]string{silent.LocalAddr().String(), good.LocalAddr().String()})
	if err != nil {
		t.Fatalf("stunProbeAny: %v", err)
	}
	if ep.ip != "203.0.113.8" || ep.port != 4242 {
		t.Fatalf("got %+v", ep)
	}
}

func TestIsLocal(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"127.0.0.1", true},
		{"::1", true},
		{"10.0.0.1", false},
		{"192.168.1.1", false},
		{"8.8.8.8", false},
	}
	for _, c := range cases {
		if got := isLocal(net.ParseIP(c.ip)); got != c.want {
			t.Errorf("isLocal(%s) = %v, want %v", c.ip, got, c.want)
		}
	}
}

func TestPeerFromLines(t *testing.T) {
	body := "A 1.1.1.1:1000\nB 2.2.2.2:2000\nA 3.3.3.3:3000\n"
	if got := peerFromLines(body, "A", ""); got != "2.2.2.2:2000" {
		t.Fatalf("got %q", got)
	}
	if got := peerFromLines("A 1.1.1.1:1000\n", "A", ""); got != "" {
		t.Fatalf("got %q, want empty", got)
	}
	if got := peerFromLines("A not-an-addr\nB 4.4.4.4:4000\n", "A", ""); got != "4.4.4.4:4000" {
		t.Fatalf("got %q", got)
	}
	// latest valid entry for a peer role wins
	body2 := "B 5.5.5.5:5000\nB 6.6.6.6:6000\n"
	if got := peerFromLines(body2, "A", ""); got != "6.6.6.6:6000" {
		t.Fatalf("got %q", got)
	}
}

func TestNeedPost(t *testing.T) {
	now := time.Unix(1000, 0)
	hb := time.Hour
	gap := 15 * time.Minute
	if !needPost("self", "", time.Time{}, now, hb, gap) {
		t.Fatal("first publish should post")
	}
	if needPost("self", "self", now, now, hb, gap) {
		t.Fatal("unchanged within heartbeat should not post")
	}
	if needPost("new", "self", now, now, hb, gap) {
		t.Fatal("changed endpoint within min gap should not post")
	}
	if !needPost("new", "self", now.Add(-gap), now, hb, gap) {
		t.Fatal("changed endpoint after min gap should post")
	}
	if !needPost("self", "self", now.Add(-2*time.Hour), now, hb, gap) {
		t.Fatal("heartbeat elapsed should post")
	}
	if needPost("", "self", now, now, hb, gap) {
		t.Fatal("empty self should not post")
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Unix(1000, 0)
	if got := parseRetryAfter("9209", now, time.Minute); got != 9209*time.Second {
		t.Fatalf("seconds = %v", got)
	}
	if got := parseRetryAfter("", now, time.Minute); got != time.Minute {
		t.Fatalf("missing = %v", got)
	}
	if got := parseRetryAfter("garbage", now, time.Minute); got != time.Minute {
		t.Fatalf("invalid = %v", got)
	}
	date := now.Add(2 * time.Minute).UTC().Format(http.TimeFormat)
	if got := parseRetryAfter(date, now, time.Minute); got != 2*time.Minute {
		t.Fatalf("http date = %v", got)
	}
	if got := parseRetryAfter(now.Add(-time.Minute).UTC().Format(http.TimeFormat), now, time.Minute); got != time.Minute {
		t.Fatalf("past date = %v", got)
	}
}

func TestFailureShouldWarn(t *testing.T) {
	for _, f := range []int{1, 2, 29, 31, 32} {
		if failureShouldWarn(f) {
			t.Errorf("should not warn at %d", f)
		}
	}
	for _, f := range []int{3, 30, 60} {
		if !failureShouldWarn(f) {
			t.Errorf("should warn at %d", f)
		}
	}
}

func TestPeerSilenceAndPunchWarn(t *testing.T) {
	now := time.Unix(1000, 0)
	peerSince := now.Add(-30 * time.Second)
	if punchShouldWarn(peerSilence(peerSince, 0, now), time.Time{}, now) {
		t.Fatal("should not warn under 2min")
	}
	probe := now.Add(-3 * time.Minute).UnixNano()
	silent := peerSilence(peerSince, probe, now)
	if silent != 3*time.Minute {
		t.Fatalf("silent = %v", silent)
	}
	lastWarn := now.Add(-10 * time.Minute)
	if !punchShouldWarn(silent, lastWarn, now) {
		t.Fatal("should warn after 2min silence")
	}
	if punchShouldWarn(silent, now.Add(-1*time.Minute), now) {
		t.Fatal("should respect 5min re-warn cadence")
	}
}

func TestAddPeerKeepsSilenceClock(t *testing.T) {
	const ep = "198.51.100.77:44433"
	removePeer(ep)
	defer removePeer(ep)

	addPeer(ep)
	peerSetMu.Lock()
	first := peerLastSeen[ep]
	peerSetMu.Unlock()
	if first == 0 {
		t.Fatal("new peer has no silence timestamp")
	}

	time.Sleep(20 * time.Millisecond)
	addPeer(ep) // rendezvous repeats the same line every poll
	peerSetMu.Lock()
	again := peerLastSeen[ep]
	peerSetMu.Unlock()
	if again != first {
		t.Fatal("re-learning a known peer reset its silence clock")
	}

	touchPeer(ep) // an actual packet does count
	peerSetMu.Lock()
	afterPacket := peerLastPkt[ep]
	peerRTT[ep] = 4242
	peerSetMu.Unlock()
	if afterPacket == 0 {
		t.Fatal("packet did not update last-packet time")
	}

	countPeerPkt(peerRx, ep)
	countPeerPkt(peerTx, ep)
	countPeerPkt(peerRx, "198.51.100.99:1") // unknown peers are not counted
	peerSetMu.Lock()
	rx, tx := peerRx[ep], peerTx[ep]
	unknown := peerRx["198.51.100.99:1"]
	peerSetMu.Unlock()
	if rx != 1 || tx != 1 || unknown != 0 {
		t.Fatalf("per-peer counters = %d/%d, unknown = %d", rx, tx, unknown)
	}

	removePeer(ep)
	peerSetMu.Lock()
	_, hasRTT := peerRTT[ep]
	peerSetMu.Unlock()
	if hasRTT {
		t.Fatal("removePeer left per-peer RTT behind")
	}
}

func TestTUIPeerRowsOnePerRole(t *testing.T) {
	a, c := "198.51.100.21:44433", "198.51.100.22:44433"
	for _, ep := range []string{a, c} {
		removePeer(ep)
		defer removePeer(ep)
		addPeer(ep)
	}
	peerTableMu.Lock()
	peerTable["TUI-A"], peerTable["TUI-C"] = a, c
	peerTableMu.Unlock()
	defer func() {
		peerTableMu.Lock()
		delete(peerTable, "TUI-A")
		delete(peerTable, "TUI-C")
		peerTableMu.Unlock()
	}()

	var named []tuiPeer
	for _, row := range tuiPeerRows() {
		if row.endpoint == a || row.endpoint == c {
			named = append(named, row)
		}
	}
	if len(named) != 2 || named[0].name != "TUI-A" || named[1].name != "TUI-C" {
		t.Fatalf("device rows = %+v", named)
	}
}

func TestPeersJSON(t *testing.T) {
	const ep = "198.51.100.41:44433"
	removePeer(ep)
	defer removePeer(ep)
	addPeer(ep)
	peerTableMu.Lock()
	peerTable["JSON-A"] = ep
	peerTableMu.Unlock()
	defer func() {
		peerTableMu.Lock()
		delete(peerTable, "JSON-A")
		peerTableMu.Unlock()
	}()
	peerSetMu.Lock()
	peerRTT[ep], peerRx[ep], peerTx[ep] = 1500, 3, 4
	peerLastPkt[ep] = time.Now().UnixNano()
	peerSetMu.Unlock()

	found := false
	for _, row := range peersJSON() {
		if row.Endpoint != ep {
			continue
		}
		found = true
		if row.Name != "JSON-A" || row.State != "connected" || row.RTTus != 1500 || row.Rx != 3 || row.Tx != 4 || row.LastPacketMs < 0 {
			t.Fatalf("peer row = %+v", row)
		}
	}
	if !found {
		t.Fatal("peer missing from /peers JSON")
	}

	oldRelay := *relay
	*relay = ep
	defer func() { *relay = oldRelay }()
	for _, row := range peersJSON() {
		if row.Endpoint == ep {
			t.Fatal("relay endpoint listed as a device")
		}
	}
}

func TestPeerEndpointChangeReplacesDevice(t *testing.T) {
	const moved1, moved2, shared2 = "198.51.100.61:44433", "198.51.100.62:44433", "198.51.100.63:44433"
	for _, ep := range []string{moved1, moved2, shared2} {
		removePeer(ep)
		defer removePeer(ep)
	}
	defer func() {
		peerTableMu.Lock()
		delete(peerTable, "MOVER")
		delete(peerTable, "SHARED")
		peerTableMu.Unlock()
	}()

	updatePeerTable("MOVER "+moved1+"\nSHARED "+moved1, "B", "")
	updatePeerTable("MOVER "+moved2+"\nSHARED "+moved1, "B", "")

	// MOVER changed IP but SHARED still uses the old endpoint: keep it.
	if !hasPeer(moved1) || !hasPeer(moved2) {
		t.Fatal("shared old endpoint was pruned")
	}
	if n := namedCount(peersJSON(), "MOVER"); n != 1 {
		t.Fatalf("MOVER rows = %d", n)
	}

	updatePeerTable("MOVER "+moved2+"\nSHARED "+shared2, "B", "")

	if hasPeer(moved1) {
		t.Fatal("superseded endpoint still in peer set")
	}
	if !hasPeer(moved2) || !hasPeer(shared2) {
		t.Fatal("current endpoints missing")
	}
	rows := peersJSON()
	if namedCount(rows, "MOVER") != 1 || namedCount(rows, "SHARED") != 1 {
		t.Fatalf("device rows = %+v", rows)
	}
	for _, row := range rows {
		if row.Name != "" && row.Endpoint == moved1 && row.Name != "SHARED" {
			t.Fatalf("old endpoint still visible: %+v", row)
		}
	}
}

func hasPeer(ep string) bool {
	for _, p := range peerList() {
		if p == ep {
			return true
		}
	}
	return false
}

func TestPickClientPeerPrefersServerRole(t *testing.T) {
	const server, phone = "198.51.100.71:44433", "198.51.100.72:44433"
	for _, ep := range []string{server, phone} {
		removePeer(ep)
		defer removePeer(ep)
		addPeer(ep)
	}
	peerTableMu.Lock()
	oldServer, oldPhone := peerTable["A"], peerTable["phone"]
	peerTable["A"], peerTable["phone"] = server, phone
	peerTableMu.Unlock()
	defer func() {
		peerTableMu.Lock()
		if oldServer == "" {
			delete(peerTable, "A")
		} else {
			peerTable["A"] = oldServer
		}
		if oldPhone == "" {
			delete(peerTable, "phone")
		} else {
			peerTable["phone"] = oldPhone
		}
		peerTableMu.Unlock()
	}()

	if got := pickClientPeer(); got != server {
		t.Fatalf("client peer = %q, want server %q", got, server)
	}

	peerTableMu.Lock()
	delete(peerTable, "A")
	peerTableMu.Unlock()
	if got := pickClientPeer(); got != phone {
		t.Fatalf("client peer without server = %q, want fallback %q", got, phone)
	}
}

func namedCount(rows []peerJSON, name string) int {
	n := 0
	for _, row := range rows {
		if row.Name == name {
			n++
		}
	}
	return n
}

func TestParseRVFeed(t *testing.T) {
	feed := []byte(`{"event":"open","time":1794750000}
{"event":"message","time":1794750100,"message":"A 203.0.113.10:1111"}
{"event":"message","time":1794750300,"message":"A 203.0.113.10:1111"}
{"event":"message","time":1794750200,"message":"C 203.0.113.20:2222"}
{"event":"keepalive"}`)
	body, announces := parseRVFeed(feed)
	want := "A 203.0.113.10:1111\nA 203.0.113.10:1111\nC 203.0.113.20:2222\n"
	if body != want {
		t.Fatalf("body = %q", body)
	}
	if got := announces["A"]["203.0.113.10:1111"]; got != 1794750300*int64(time.Second) {
		t.Fatalf("A announce = %d", got)
	}
	if got := announces["C"]["203.0.113.20:2222"]; got != 1794750200*int64(time.Second) {
		t.Fatalf("C announce = %d", got)
	}
	if _, ok := announces[""]; ok {
		t.Fatal("non-message event recorded")
	}
}

func TestRoleConflicts(t *testing.T) {
	const role = "DUP"
	ep1, ep2 := "198.51.100.101:44433", "198.51.100.102:44433"
	peerSetMu.Lock()
	peerSeen[role] = map[string]int64{ep1: time.Now().UnixNano(), ep2: time.Now().UnixNano()}
	peerSetMu.Unlock()
	defer func() {
		peerSetMu.Lock()
		delete(peerSeen, role)
		peerSetMu.Unlock()
	}()

	if got := roleConflicts()[role]; len(got) != 2 {
		t.Fatalf("conflict endpoints = %v", got)
	}

	peerSetMu.Lock()
	peerSeen[role][ep2] = time.Now().Add(-roleConflictWindow - time.Minute).UnixNano()
	peerSetMu.Unlock()
	if got := roleConflicts()[role]; len(got) != 0 {
		t.Fatalf("stale endpoint still conflicts: %v", got)
	}
}

func TestPeerLiveness(t *testing.T) {
	const role, ep = "LIVE", "198.51.100.71:44433"
	removePeer(ep)
	defer removePeer(ep)
	addPeer(ep)
	peerTableMu.Lock()
	peerTable[role] = ep
	peerTableMu.Unlock()
	defer func() {
		peerTableMu.Lock()
		delete(peerTable, role)
		peerTableMu.Unlock()
	}()
	peerSetMu.Lock()
	peerAnnounce[role] = time.Now().UnixNano()
	peerSetMu.Unlock()

	if !peerOnline(role, ep) {
		t.Fatal("fresh announce not online")
	}
	if state, _ := peerState(role, ep); state != "online" {
		t.Fatalf("state = %s", state)
	}
	if got := lastSeenText(role, ep); got == "never" {
		t.Fatal("announce not shown as last seen")
	}

	peerSetMu.Lock()
	peerAnnounce[role] = time.Now().Add(-peerAliveWindow - time.Minute).UnixNano()
	peerSetMu.Unlock()
	if peerOnline(role, ep) {
		t.Fatal("stale announce reported online")
	}
	if state, _ := peerState(role, ep); state != "waiting" {
		t.Fatalf("stale state = %s", state)
	}

	peerSetMu.Lock()
	peerLastPkt[ep] = time.Now().UnixNano()
	peerSetMu.Unlock()
	if !peerOnline(role, ep) {
		t.Fatal("recent packet not online")
	}
	if state, _ := peerState(role, ep); state != "connected" {
		t.Fatalf("packet state = %s", state)
	}

	removePeer(ep)
	peerSetMu.Lock()
	_, hasAnnounce := peerAnnounce[role]
	peerSetMu.Unlock()
	if hasAnnounce {
		t.Fatal("removePeer left announce time behind")
	}
}

func TestPruneStalePeers(t *testing.T) {
	const staleRole, freshRole = "STALE", "FRESH"
	staleEP, freshEP := "198.51.100.81:44433", "198.51.100.82:44433"
	for _, ep := range []string{staleEP, freshEP} {
		removePeer(ep)
		defer removePeer(ep)
		addPeer(ep)
	}
	peerTableMu.Lock()
	peerTable[staleRole], peerTable[freshRole] = staleEP, freshEP
	peerTableMu.Unlock()
	defer func() {
		peerTableMu.Lock()
		delete(peerTable, staleRole)
		delete(peerTable, freshRole)
		peerTableMu.Unlock()
	}()
	peerSetMu.Lock()
	peerAnnounce[staleRole] = time.Now().Add(-peerExpire - time.Minute).UnixNano()
	peerAnnounce[freshRole] = time.Now().UnixNano()
	peerSetMu.Unlock()

	pruneStalePeers()

	if hasPeer(staleEP) {
		t.Fatal("stale endpoint still listed")
	}
	if !hasPeer(freshEP) {
		t.Fatal("fresh endpoint was pruned")
	}
	peerSetMu.Lock()
	_, hasStale := peerAnnounce[staleRole]
	_, hasFresh := peerAnnounce[freshRole]
	peerSetMu.Unlock()
	if hasStale || !hasFresh {
		t.Fatalf("announce times: stale=%v fresh=%v", hasStale, hasFresh)
	}
}

func TestTUIPeerRowsDropsOwnEndpoint(t *testing.T) {
	const selfEP, otherEP = "198.51.100.91:44433", "198.51.100.92:44433"
	old, _ := selfEp.Load().(string)
	selfEp.Store(selfEP)
	defer selfEp.Store(old)
	for _, ep := range []string{selfEP, otherEP} {
		removePeer(ep)
		defer removePeer(ep)
		addPeer(ep)
	}
	peerTableMu.Lock()
	peerTable["OWN"] = selfEP
	peerTable["OTHER"] = otherEP
	peerTableMu.Unlock()
	defer func() {
		peerTableMu.Lock()
		delete(peerTable, "OWN")
		delete(peerTable, "OTHER")
		peerTableMu.Unlock()
	}()

	foundOther := false
	for _, row := range tuiPeerRows() {
		if row.endpoint == selfEP {
			t.Fatalf("own endpoint listed as peer: %+v", row)
		}
		if row.endpoint == otherEP {
			foundOther = true
		}
	}
	if !foundOther {
		t.Fatal("real peer was dropped")
	}
}

func TestRoleOwner(t *testing.T) {
	seen := map[string]map[string]int64{
		"B": {
			"198.51.100.1:1": 100,
			"198.51.100.2:2": 300,
			"198.51.100.3:3": 200,
		},
	}
	if ep, at := roleOwner(seen, "B"); ep != "198.51.100.2:2" || at != 300 {
		t.Fatalf("owner = %s@%d", ep, at)
	}
	if ep, at := roleOwner(seen, "C"); ep != "" || at != 0 {
		t.Fatalf("unknown role owner = %s@%d", ep, at)
	}
}

func TestPickRole(t *testing.T) {
	now := time.Now()
	const self, other = "198.51.100.200:44433", "198.51.100.201:44433"
	seen := map[string]map[string]int64{"B": {other: now.UnixNano()}}

	role, conflict := pickRole("B", self, seen, now)
	if role == "B" || conflict != other || !strings.HasPrefix(role, "B-") {
		t.Fatalf("pickRole = %q conflict %q", role, conflict)
	}
	if len(role) > 24 {
		t.Fatalf("generated role too long: %q", role)
	}
	if again, _ := pickRole("B", self, seen, now); again != role {
		t.Fatalf("not deterministic: %q then %q", role, again)
	}

	seen[role] = map[string]int64{other: now.UnixNano()}
	if next, _ := pickRole("B", self, seen, now); next == role || next == "B" {
		t.Fatalf("taken candidate reused: %q", next)
	}

	if free, c := pickRole("B", self, map[string]map[string]int64{}, now); free != "B" || c != "" {
		t.Fatalf("free role changed: %q %q", free, c)
	}
	ours := map[string]map[string]int64{"B": {self: now.UnixNano()}}
	if own, c := pickRole("B", self, ours, now); own != "B" || c != "" {
		t.Fatalf("own role changed: %q %q", own, c)
	}
}

func TestVPNCodecEncryptedRoundTrip(t *testing.T) {
	codec, err := newVPNCodec("s3cret", false)
	if err != nil {
		t.Fatal(err)
	}
	ipPkt := makeIPv4Packet(net.IPv4(10, 250, 0, 2), net.IPv4(10, 250, 0, 1), 8, 64)
	frame, err := codec.seal(ipPkt)
	if err != nil {
		t.Fatal(err)
	}
	if !isVPNPacket(frame) || string(frame[:4]) != vpnMagic || frame[4] != vpnFlagEncrypted {
		t.Fatalf("bad frame header: %x", frame[:5])
	}
	if strings.Contains(string(frame), string(ipPkt[20:])) {
		t.Fatal("payload not encrypted")
	}
	got, ok := codec.open(frame)
	if !ok || string(got) != string(ipPkt) {
		t.Fatalf("open = ok %v, len %d", ok, len(got))
	}
	tampered := append([]byte(nil), frame...)
	tampered[len(tampered)-1] ^= 0xff
	if _, ok := codec.open(tampered); ok {
		t.Fatal("tampered frame accepted")
	}
	other, _ := newVPNCodec("different", false)
	if _, ok := other.open(frame); ok {
		t.Fatal("frame accepted with wrong key")
	}
}

func TestVPNCodecPlain(t *testing.T) {
	codec, err := newVPNCodec("", true)
	if err != nil {
		t.Fatal(err)
	}
	ipPkt := makeIPv4Packet(net.IPv4(10, 250, 0, 2), net.IPv4(10, 250, 0, 1), 8, 64)
	frame, err := codec.seal(ipPkt)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame) != 5+len(ipPkt) || frame[4] != vpnFlagPlain {
		t.Fatalf("plain frame len=%d flag=%d", len(frame), frame[4])
	}
	got, ok := codec.open(frame)
	if !ok || string(got) != string(ipPkt) {
		t.Fatalf("plain open = ok %v len %d", ok, len(got))
	}
	enc, _ := newVPNCodec("s3cret", false)
	if _, ok := enc.open(frame); ok {
		t.Fatal("plain frame accepted by encrypted codec")
	}
	if _, ok := codec.open([]byte("QVPN\x00")); ok {
		t.Fatal("empty plain payload accepted")
	}
}

func TestVPNRequiresSecretUnlessPlain(t *testing.T) {
	if _, err := newVPNCodec("", false); err == nil {
		t.Fatal("encrypted mode accepted empty secret")
	}
	if _, err := newVPNCodec("", true); err != nil {
		t.Fatalf("plain mode with empty secret: %v", err)
	}
}

func TestVPNInnerIPs(t *testing.T) {
	pkt := makeIPv4Packet(net.IPv4(10, 250, 0, 2), net.IPv4(10, 250, 0, 1), 8, 64)
	if got := innerSrcIP(pkt); got != "10.250.0.2" {
		t.Fatalf("src = %q", got)
	}
	if got := innerDstIP(pkt); got != "10.250.0.1" {
		t.Fatalf("dst = %q", got)
	}
	if innerSrcIP([]byte{1, 2, 3}) != "" || innerDstIP([]byte{0x40, 1}) != "" {
		t.Fatal("short/invalid packet returned an IP")
	}
}

func TestVPNL2Ethernet(t *testing.T) {
	eth := make([]byte, 14+28)
	copy(eth[:6], []byte{0x02, 0, 0, 0, 0, 3})
	copy(eth[6:12], []byte{0x02, 0, 0, 0, 0, 2})
	eth[12], eth[13] = 0x08, 0x00
	copy(eth[14:], makeIPv4Packet(net.IPv4(192, 168, 1, 10), net.IPv4(192, 168, 88, 20), 17, 64))
	dstMAC, srcMAC, ok := ethernetMACs(eth)
	if !ok || dstMAC != "02:00:00:00:00:03" || srcMAC != "02:00:00:00:00:02" {
		t.Fatalf("macs = %q %q %v", dstMAC, srcMAC, ok)
	}
	if !isUnicastMAC(srcMAC) || isUnicastMAC("ff:ff:ff:ff:ff:ff") || isUnicastMAC("01:00:5e:00:00:01") {
		t.Fatal("unicast MAC classification wrong")
	}
	src, dst := ethernetIPs(eth)
	if src != "192.168.1.10" || dst != "192.168.88.20" {
		t.Fatalf("ethernet IPs = %q -> %q", src, dst)
	}
	vlan := make([]byte, 18+28)
	copy(vlan[:12], eth[:12])
	vlan[12], vlan[13] = 0x81, 0x00
	vlan[16], vlan[17] = 0x08, 0x00
	copy(vlan[18:], eth[14:])
	if s, d := ethernetIPs(vlan); s != src || d != dst {
		t.Fatalf("VLAN ethernet IPs = %q -> %q", s, d)
	}
	arp := make([]byte, 42)
	arp[12], arp[13] = 0x08, 0x06
	if s, d := ethernetIPs(arp); s != "" || d != "" {
		t.Fatalf("ARP returned IPs: %q %q", s, d)
	}
	if s, d := ethernetIPs([]byte{1, 2, 3}); s != "" || d != "" {
		t.Fatalf("short frame returned IPs: %q %q", s, d)
	}
}

func TestVPNL2Targets(t *testing.T) {
	oldRole := *role
	*role = "A"
	defer func() { *role = oldRole }()

	peer := "192.0.2.2:45502"
	st := &vpnState{
		l2:        true,
		peer:      "192.0.2.9:45509",
		macByPeer: map[string]string{"02:00:00:00:00:02": peer},
	}
	frame := make([]byte, 14)
	copy(frame[:6], []byte{0x02, 0, 0, 0, 0, 2})
	copy(frame[6:12], []byte{0x02, 0, 0, 0, 0, 1})
	if got := st.l2Targets(frame); len(got) != 1 || got[0] != peer {
		t.Fatalf("known unicast targets = %v", got)
	}
	// Broadcast on the gateway floods to learned L2 peers; explicit vpn-peer
	// takes precedence when configured.
	copy(frame[:6], []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff})
	if got := st.l2Targets(frame); len(got) != 1 || got[0] != st.peer {
		t.Fatalf("explicit peer targets = %v", got)
	}
	st.peer = ""
	if got := st.l2Targets(frame); len(got) != 1 || got[0] != peer {
		t.Fatalf("broadcast targets = %v", got)
	}
	st.macByPeer = map[string]string{}
	st.peer = "192.0.2.7:45507"
	copy(frame[:6], []byte{0x02, 0, 0, 0, 0, 9})
	if got := st.l2Targets(frame); len(got) != 1 || got[0] != st.peer {
		t.Fatalf("unknown unicast targets = %v", got)
	}
}

type testVPNDev struct{ name string }

func (d testVPNDev) ReadPacket([]byte) (int, error)    { return 0, nil }
func (d testVPNDev) WritePacket(p []byte) (int, error) { return len(p), nil }
func (d testVPNDev) Close() error                      { return nil }
func (d testVPNDev) Name() string                      { return d.name }

func TestVPNModeAndStats(t *testing.T) {
	oldActive := activeVPN
	oldAddr, oldBridge, oldRoutes, oldPeer, oldMTU, oldL2 := *vpnAddr, *vpnBridge, *vpnRoutes, *vpnPeer, *vpnMTU, *vpnL2
	defer func() {
		activeVPN = oldActive
		*vpnAddr, *vpnBridge, *vpnRoutes, *vpnPeer, *vpnMTU, *vpnL2 = oldAddr, oldBridge, oldRoutes, oldPeer, oldMTU, oldL2
	}()
	activeVPN = nil
	if serviceMode() != "ssh" || vpnModeName() != "off" {
		t.Fatalf("disabled mode = %q/%q", serviceMode(), vpnModeName())
	}
	*vpnAddr, *vpnBridge, *vpnRoutes, *vpnPeer, *vpnMTU, *vpnL2 = "", "br-lan", "192.168.1.0/24,192.168.2.0/24", "192.168.1.2:44433", 1400, true
	st := &vpnState{dev: testVPNDev{name: "qvtap0"}, peer: "192.168.1.2:44433", l2: true}
	activeVPN = st
	if serviceMode() != "vpn" || vpnModeName() != "l2" {
		t.Fatalf("vpn mode = %q/%q", serviceMode(), vpnModeName())
	}
	snap := st.stats()
	if snap["interface"] != "qvtap0" || snap["bridge"] != "br-lan" || snap["mtu"] != 1400 || snap["peer"] != "192.168.1.2:44433" || snap["l2"] != true {
		t.Fatalf("stats = %#v", snap)
	}
	if routes, ok := snap["routes"].([]string); !ok || len(routes) != 2 || routes[0] != "192.168.1.0/24" {
		t.Fatalf("stats routes = %#v", snap["routes"])
	}
	*vpnL2 = false
	if vpnModeName() != "l3" {
		t.Fatalf("l3 mode = %q", vpnModeName())
	}
}

func TestParseCSVListAndTunnelGateway(t *testing.T) {
	got := strings.Join(parseCSVList(" 10.144.0.0/16 , , 192.168.88.0/24 "), ",")
	if got != "10.144.0.0/16,192.168.88.0/24" {
		t.Fatalf("parseCSVList = %q", got)
	}
	if gw := tunnelGateway("10.250.0.2/24"); gw != "10.250.0.1" {
		t.Fatalf("client gateway = %q", gw)
	}
	if gw := tunnelGateway("10.250.0.1/24"); gw != "10.250.0.2" {
		t.Fatalf("server gateway = %q", gw)
	}
	if gw := tunnelGateway("not-a-cidr"); gw != "" {
		t.Fatalf("bad cidr gateway = %q", gw)
	}
}

func makeIPv4Packet(src, dst net.IP, proto byte, ttl byte) []byte {
	pkt := make([]byte, 28)
	pkt[0] = 0x45
	pkt[8] = ttl
	pkt[9] = proto
	copy(pkt[12:16], src.To4())
	copy(pkt[16:20], dst.To4())
	copy(pkt[20:], []byte("payload"))
	return pkt
}

func openwrtInitStart(t *testing.T, metrics string) string {
	t.Helper()
	initPath := "packaging/openwrt/files/quicssh-punch.init"
	out := filepath.Join(t.TempDir(), "out")
	script := `
config_get_bool() {
	case "$3" in
		enabled) eval "$1=1" ;;
		*) eval "$1=0" ;;
	esac
}
config_get() {
	case "$3" in
		port) eval "$1=44433" ;;
		role) eval "$1=A" ;;
		metrics) eval "$1=\"$METRICS\"" ;;
		mode) eval "$1=\"${MODE:-$4}\"" ;;
		vpn_addr) eval "$1=\"${VPN_ADDR:-}\"" ;;
		vpn_routes) eval "$1=\"${VPN_ROUTES:-}\"" ;;
		*) eval "$1=\"$4\"" ;;
	esac
}
logger() { echo "LOG $*" >> "$OUT"; }
procd_open_instance() { echo "OPEN $*" >> "$OUT"; }
procd_set_param() { echo "PARAM $*" >> "$OUT"; }
procd_append_param() { echo "APPEND $*" >> "$OUT"; }
procd_close_instance() { echo "CLOSE" >> "$OUT"; }
. "$INIT"
start_instance main
`
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(), "INIT="+initPath, "OUT="+out, "METRICS="+metrics)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("init harness: %v\n%s", err, b)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func TestOpenWrtInitDefaults(t *testing.T) {
	cfg, err := os.ReadFile("packaging/openwrt/files/quicssh-punch.config")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), "option enabled '1'") {
		t.Fatal("default config does not enable the service")
	}

	text := openwrtInitStart(t, "127.0.0.1:9090")
	if !strings.Contains(text, "PARAM command /usr/bin/quicssh-punch -port 44433 -role A") {
		t.Fatalf("procd command missing base args, got:\n%s", text)
	}
	if !strings.Contains(text, "APPEND command -metrics 127.0.0.1:9090") {
		t.Fatalf("procd command missing -metrics, got:\n%s", text)
	}
	if strings.Contains(text, "not starting") {
		t.Fatalf("service refused to start without topic/peer:\n%s", text)
	}
}

func TestOpenWrtInitEmptyMetrics(t *testing.T) {
	text := openwrtInitStart(t, "")
	if !strings.Contains(text, "PARAM command /usr/bin/quicssh-punch -port 44433 -role A") {
		t.Fatalf("procd command missing base args, got:\n%s", text)
	}
	if strings.Contains(text, "-metrics") {
		t.Fatalf("empty metrics option still passed -metrics, got:\n%s", text)
	}
}

func TestOpenWrtInitVPN(t *testing.T) {
	cfg, err := os.ReadFile("packaging/openwrt/files/quicssh-punch.config")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), "option mode 'vpn'") {
		t.Fatal("default config does not enable VPN mode")
	}
	if !strings.Contains(string(cfg), "option vpn_addr '10.250.0.1/24'") {
		t.Fatal("default config missing vpn_addr")
	}
	if !strings.Contains(string(cfg), "option vpn_l2 '0'") || !strings.Contains(string(cfg), "option vpn_bridge ''") {
		t.Fatal("default config missing vpn_l2/vpn_bridge")
	}

	// Default mode from config is ssh in the init when option is absent.
	text := openwrtInitStart(t, "127.0.0.1:9090")
	if strings.Contains(text, "-vpn") {
		t.Fatalf("init passed -vpn without mode=vpn, got:\n%s", text)
	}

	initPath := "packaging/openwrt/files/quicssh-punch.init"
	out := filepath.Join(t.TempDir(), "out")
	script := `
config_get_bool() {
	case "$3" in
		enabled) eval "$1=1" ;;
		vpn_plain) eval "$1=1" ;;
		vpn_l2) eval "$1=1" ;;
		*) eval "$1=0" ;;
	esac
}
config_get() {
	case "$3" in
		port) eval "$1=44433" ;;
		role) eval "$1=A" ;;
		secret) eval "$1=testsecret" ;;
		mode) eval "$1=vpn" ;;
		vpn_addr) eval "$1=10.250.0.1/24" ;;
		vpn_routes) eval "$1=10.144.0.0/16,192.168.88.0/24" ;;
		vpn_peer) eval "$1=10.144.0.1:44433" ;;
		vpn_bridge) eval "$1=br-lan" ;;
		*) eval "$1=" ;;
	esac
}
sysctl() { echo "SYSCTL $*" >> "$OUT"; }
procd_open_instance() { :; }
procd_set_param() { echo "PARAM $*" >> "$OUT"; }
procd_append_param() { echo "APPEND $*" >> "$OUT"; }
procd_close_instance() { :; }
. "$INIT"
start_instance main
`
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(), "INIT="+initPath, "OUT="+out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("init harness: %v\n%s", err, b)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	text = string(got)
	for _, want := range []string{
		"SYSCTL -w net.ipv4.conf.all.send_redirects=0",
		"APPEND command -vpn",
		"APPEND command -vpn-addr 10.250.0.1/24",
		"APPEND command -vpn-routes 10.144.0.0/16,192.168.88.0/24",
		"APPEND command -vpn-peer 10.144.0.1:44433",
		"APPEND command -vpn-l2",
		"APPEND command -vpn-bridge br-lan",
		"APPEND command -vpn-plain",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("procd command missing %q, got:\n%s", want, text)
		}
	}
}
