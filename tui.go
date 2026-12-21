// Full-screen terminal dashboard for the punch. It reuses the running
// process's state (no second binary, no dependencies) and reads single keys
// from /dev/tty in raw mode via stty, or line-buffered console input elsewhere.
package main

import (
	"bufio"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type logRing struct {
	mu    sync.Mutex
	lines []string
}

func (r *logRing) Write(p []byte) (int, error) {
	s := strings.TrimRight(string(p), "\n")
	if s != "" {
		r.mu.Lock()
		r.lines = append(r.lines, s)
		if len(r.lines) > 200 {
			r.lines = r.lines[len(r.lines)-200:]
		}
		r.mu.Unlock()
	}
	return len(p), nil
}

func (r *logRing) tail(n int) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) < n {
		n = len(r.lines)
	}
	return append([]string(nil), r.lines[len(r.lines)-n:]...)
}

var (
	tuiLogs   logRing
	tuiTTY    *os.File
	tuiRaw    bool
	tuiStop   = make(chan struct{})
	tuiClosed atomic.Bool
	prompting atomic.Bool
)

func startTUI() {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		// Windows has no /dev/tty; a console stdin still allows
		// line-buffered keys (press a key, then Enter).
		if fi, serr := os.Stdin.Stat(); serr != nil || fi.Mode()&os.ModeCharDevice == 0 {
			log.Printf("tui disabled: %v", err)
			return
		}
		tty = os.Stdin
	} else {
		tuiRaw = true
		tuiStty("raw", "-echo")
	}
	tuiTTY = tty
	fmt.Print("\x1b[?1049h\x1b[?25l") // alternate screen, hide cursor
	log.SetOutput(&tuiLogs)
	log.Printf("tui: udp/%d role %s", *port, roleName())
	go func() {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
		<-ch
		stopTUI()
		os.Exit(0)
	}()
	drawTUI()
	go tuiRender()
	go tuiInput()
}

func stopTUI() {
	if tuiTTY == nil {
		return
	}
	if tuiClosed.CompareAndSwap(false, true) {
		close(tuiStop)
	}
	tuiStty("sane")
	fmt.Print("\x1b[?25h\x1b[?1049l")
	tuiTTY = nil
}

func tuiStty(args ...string) {
	if !tuiRaw || tuiTTY == nil {
		return
	}
	c := exec.Command("stty", args...)
	c.Stdin = tuiTTY
	if err := c.Run(); err != nil {
		log.Printf("tui: stty %v: %v", args, err)
	}
}

func tuiRender() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-tuiStop:
			return
		case <-tick.C:
			if !prompting.Load() {
				drawTUI()
			}
		}
	}
}

func drawTUI() {
	self, _ := selfEp.Load().(string)
	if self == "" {
		self = "discovering"
	}
	punch := "active"
	if punchPaused.Load() {
		punch = "PAUSED"
	}
	relayState := "off"
	switch {
	case *relay == "":
		relayState = "not configured"
	case relayDisabled.Load():
		relayState = "disabled by user"
	case usingRelay.Load():
		relayState = "ON " + *relay
	}
	client, _ := clientAddr.Load().(string)
	devices := tuiPeerRows()
	online, known := 0, 0
	for _, p := range devices {
		if p.name == "relay" {
			continue // infrastructure row, not a device
		}
		known++
		if peerOnline(p.name, p.endpoint) {
			online++
		}
	}

	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J")
	fmt.Fprintf(&b, "\x1b[1mquicssh-punch\x1b[0m  role %s   udp/%d   %d device(s), %d online   punch %s\n",
		roleName(), *port, known, online, punch)
	fmt.Fprintf(&b, "public %s   nat %s\n", self, natType.Load())
	fmt.Fprintf(&b, "relay %s   rendezvous %s   local client %s\n", relayState, rvState(), orDash(client))
	fmt.Fprintf(&b, "traffic rx %d   tx %d   rtt %s\n", metricPeerPkts.Load(), metricToPeer.Load(), rttText())
	if txt := roleConflictText(); txt != "" {
		fmt.Fprintf(&b, "\x1b[31mduplicate role announced: %s — use a unique -role\x1b[0m\n", txt)
	}

	b.WriteString("\n")
	fmt.Fprintf(&b, "\x1b[1m%-12s %-22s %-10s %-8s %-11s %s\x1b[0m\n", "NAME", "ENDPOINT", "STATE", "RTT", "RX/TX", "LAST SEEN")
	if len(devices) == 0 {
		b.WriteString("  no peers known yet - waiting for rendezvous, or press a to add one\n")
	}
	for _, p := range devices {
		state, color := peerState(p.name, p.endpoint)
		fmt.Fprintf(&b, "%-12s %-22s %s%-10s\x1b[0m %-8s %-11s %s\n",
			trunc(orDash(p.name), 12), trunc(p.endpoint, 22), color, state,
			peerRTTText(p.endpoint), peerTrafficText(p.endpoint), lastSeenText(p.name, p.endpoint))
	}

	b.WriteString("\n\x1b[1mLOG\x1b[0m\n")
	for _, line := range tuiLogs.tail(7) {
		fmt.Fprintf(&b, "  %s\n", trunc(line, 140))
	}
	b.WriteString("\n\x1b[7m q quit | p pause/resume | r relay | a add peer | d remove peer \x1b[0m\n")
	os.Stdout.WriteString(b.String())
}

func rvState() string {
	if *topic == "" {
		return "not configured"
	}
	n := metricRVFail.Load()
	if n == 0 {
		return "ok"
	}
	return fmt.Sprintf("failing %dx", n)
}

func rttText() string {
	us := metricLastRTT.Load()
	if us <= 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.1f ms", float64(us)/1000)
}

type tuiPeer struct {
	name     string
	endpoint string
}

// tuiPeerRows is device-centric: one row per rendezvous role (its latest
// endpoint), plus endpoints known only from packets or -peer.
func tuiPeerRows() []tuiPeer {
	table := peerTableSnapshot()
	self, _ := selfEp.Load().(string)
	seen := make(map[string]bool, len(table))
	rows := make([]tuiPeer, 0, len(table))
	for name, ep := range table {
		if self != "" && ep == self {
			continue // a role announcing our own NAT mapping is an old self
		}
		rows = append(rows, tuiPeer{name: name, endpoint: ep})
		seen[ep] = true
	}
	for _, ep := range peerList() {
		if seen[ep] || (self != "" && ep == self) {
			continue
		}
		name := "-"
		if *relay != "" && ep == *relay {
			name = "relay"
		}
		rows = append(rows, tuiPeer{name: name, endpoint: ep})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].name == rows[j].name {
			return rows[i].endpoint < rows[j].endpoint
		}
		return rows[i].name < rows[j].name
	})
	return rows
}

const peerAliveWindow = 3 * time.Hour

// peerState is the link state: connected means a real packet arrived recently,
// online means the peer still announces itself on the rendezvous.
func peerState(name, ep string) (string, string) {
	if *relay != "" && ep == *relay {
		return "relay", "\x1b[33m"
	}
	last := peerLastPacket(ep)
	if last > 0 && time.Since(time.Unix(0, last)) < 2*time.Minute {
		return "connected", "\x1b[32m"
	}
	if age, ok := peerAnnounceAge(name); ok && age < peerAliveWindow {
		return "online", "\x1b[36m"
	}
	if last > 0 {
		return "silent", "\x1b[31m"
	}
	return "waiting", "\x1b[90m"
}

func peerAnnounceAge(name string) (time.Duration, bool) {
	peerSetMu.Lock()
	ts := peerAnnounce[name]
	peerSetMu.Unlock()
	if ts <= 0 {
		return 0, false
	}
	return time.Since(time.Unix(0, ts)), true
}

func peerOnline(name, ep string) bool {
	if last := peerLastPacket(ep); last > 0 && time.Since(time.Unix(0, last)) < 2*time.Minute {
		return true
	}
	age, ok := peerAnnounceAge(name)
	return ok && age < peerAliveWindow
}

func peerLastPacket(ep string) int64 {
	peerSetMu.Lock()
	defer peerSetMu.Unlock()
	return peerLastPkt[ep]
}

func peerRTTText(ep string) string {
	peerSetMu.Lock()
	us := peerRTT[ep]
	peerSetMu.Unlock()
	if us <= 0 {
		return "-"
	}
	if us < 950 {
		return fmt.Sprintf("%d us", us)
	}
	return fmt.Sprintf("%.1f ms", float64(us)/1000)
}

func peerTrafficText(ep string) string {
	peerSetMu.Lock()
	rx, tx := peerRx[ep], peerTx[ep]
	peerSetMu.Unlock()
	return fmt.Sprintf("%d/%d", rx, tx)
}

func lastSeenText(name, ep string) string {
	last := peerLastPacket(ep)
	if age, ok := peerAnnounceAge(name); ok {
		if ts := time.Now().Add(-age).UnixNano(); ts > last {
			last = ts
		}
	}
	if last == 0 {
		return "never"
	}
	return shortAge(time.Since(time.Unix(0, last))) + " ago"
}

func shortAge(d time.Duration) string {
	if d < time.Second {
		return "0s"
	}
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

func tuiInput() {
	tty := tuiTTY
	if tty == nil {
		return
	}
	b := make([]byte, 1)
	for {
		n, err := tty.Read(b)
		if err != nil {
			return
		}
		if n == 0 {
			continue
		}
		switch b[0] {
		case 'q', 'Q', 3: // 3 = ctrl-c in raw mode
			stopTUI()
			os.Exit(0)
		case 'p', 'P':
			paused := !punchPaused.Load()
			punchPaused.Store(paused)
			if paused {
				log.Printf("punch paused")
			} else {
				log.Printf("punch resumed")
			}
		case 'r', 'R':
			toggleRelay()
		case 'a', 'A':
			ep := tuiPrompt("add peer ip:port")
			if ep == "" {
				continue
			}
			if _, err := net.ResolveUDPAddr("udp", ep); err != nil {
				log.Printf("add peer %q: %v", ep, err)
				continue
			}
			addPeer(ep)
			log.Printf("peer added: %s", ep)
		case 'd', 'D':
			ep := tuiPrompt("remove peer ip:port")
			if ep == "" {
				continue
			}
			removePeer(ep)
			log.Printf("peer removed: %s (rendezvous may re-add it)", ep)
		}
	}
}

func tuiPrompt(label string) string {
	prompting.Store(true)
	defer prompting.Store(false)
	tuiStty("sane")
	defer tuiStty("raw", "-echo")
	fmt.Fprintf(tuiTTY, "\r\n\x1b[1m%s\x1b[0m [blank cancels]: ", label)
	line, _ := bufio.NewReader(tuiTTY).ReadString('\n')
	fmt.Fprint(tuiTTY, "\r\x1b[K")
	return strings.TrimSpace(line)
}

func toggleRelay() {
	if *relay == "" {
		log.Printf("relay: no -relay configured")
		return
	}
	if usingRelay.Load() {
		usingRelay.Store(false)
		relayDisabled.Store(true)
		removePeer(*relay)
		log.Printf("relay: off (manual override)")
		return
	}
	addPeer(*relay)
	usingRelay.Store(true)
	relayDisabled.Store(false)
	log.Printf("relay: on -> %s", *relay)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
