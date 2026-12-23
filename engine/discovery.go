package engine

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Malzu22/flick/third_party/wormhole/wormhole"
)

type udpMsg struct {
	Flick int `json:"flick"`
	DeviceInfo
	Ann bool `json:"ann"`
}

func (e *Engine) startDiscovery() {
	if !e.opt.NoUDP {
		if err := e.openUDP(); err != nil {
			e.logf("discovery packets unavailable (%v); using network scan", err)
		}
	}
	go e.helloLoop()
	go func() {
		select {
		case <-time.After(1200 * time.Millisecond):
		case <-e.ctx.Done():
			return
		}
		e.helloKnown()
		e.Scan()
	}()
}

func (e *Engine) openUDP() error {
	lc := net.ListenConfig{Control: udpControl}
	pc, err := lc.ListenPacket(e.ctx, "udp4", ":"+strconv.Itoa(DiscoveryPort))
	if err != nil {
		return err
	}
	conn := pc.(*net.UDPConn)
	_ = conn.SetReadBuffer(1 << 20)
	group := net.ParseIP(MulticastIP).To4()
	for _, ip := range localIPv4s() {
		joinGroup(conn, group, ip.IP)
	}
	e.udp = conn
	go e.udpRead(conn)
	go e.announceLoop(conn)
	return nil
}

func (e *Engine) udpRead(conn *net.UDPConn) {
	buf := make([]byte, 4096)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			if e.ctx.Err() != nil {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		var m udpMsg
		if json.Unmarshal(buf[:n], &m) != nil || m.Flick != 1 || m.ID == "" || m.ID == e.id {
			continue
		}
		if idFromFP(m.FP) != m.ID {
			continue
		}
		if !e.cfg.settings().Discoverable && !e.isTrusted(m.ID) {
			// Hidden: still learn about others, but don't answer strangers.
			e.seen(m.DeviceInfo, from.IP.String(), true)
			continue
		}
		e.seen(m.DeviceInfo, from.IP.String(), true)
		if m.Ann {
			e.sendUDP(conn, &net.UDPAddr{IP: from.IP, Port: DiscoveryPort}, false)
		}
	}
}

func (e *Engine) isTrusted(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.peers[id]
	return p != nil && p.Trusted
}

func (e *Engine) sendUDP(conn *net.UDPConn, to *net.UDPAddr, ann bool) {
	if conn == nil {
		return
	}
	b, _ := json.Marshal(udpMsg{Flick: 1, DeviceInfo: e.Info(), Ann: ann})
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = conn.WriteToUDP(b, to)
}

// Announce shouts "I'm here" on every network.
func (e *Engine) Announce() {
	conn := e.udp
	if conn == nil || !e.cfg.settings().Discoverable {
		return
	}
	e.sendUDP(conn, &net.UDPAddr{IP: net.ParseIP(MulticastIP), Port: DiscoveryPort}, true)
	sent := map[string]bool{}
	for _, n := range localIPv4s() {
		b := broadcastAddr(n)
		if b == nil || sent[b.String()] {
			continue
		}
		sent[b.String()] = true
		e.sendUDP(conn, &net.UDPAddr{IP: b, Port: DiscoveryPort}, true)
	}
	e.sendUDP(conn, &net.UDPAddr{IP: net.IPv4bcast, Port: DiscoveryPort}, true)
}

func (e *Engine) announceLoop(conn *net.UDPConn) {
	e.Announce()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-t.C:
			if e.udp != conn {
				return
			}
			e.Announce()
		}
	}
}

// helloLoop keeps devices that we can't hear via packets (iPhones, networks
// that block multicast) fresh, and rescans now and then.
func (e *Engine) helloLoop() {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	n, tick := 0, 0
	net0 := addressKey()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-t.C:
			// Joined Wi-Fi, or moved to another network: look around right away.
			if now := addressKey(); now != net0 {
				net0 = now
				if now != "" {
					go e.networkChanged()
				}
			}
			if tick++; tick%3 != 0 {
				continue
			}
			n++
			e.mu.Lock()
			var targets []Peer
			for _, p := range e.peers {
				recent := time.Since(p.LastSeen) < 2*time.Minute || p.Trusted || p.Manual
				noUDP := time.Since(p.udpSeen) > 20*time.Second
				if recent && noUDP && p.Addr != "" {
					targets = append(targets, *p)
				}
			}
			e.mu.Unlock()
			for _, p := range targets {
				go e.hello(p.Addr, p.FP)
			}
			every := 20 // ~5 min
			if e.opt.NoUDP || e.udp == nil {
				every = 4 // ~1 min
			}
			if n%every == 0 {
				e.Scan()
			}
		}
	}
}

// addressKey identifies the networks this device is on.
func addressKey() string {
	var a []string
	for _, n := range localIPv4s() {
		a = append(a, n.String())
	}
	sort.Strings(a)
	return strings.Join(a, " ")
}

func (e *Engine) networkChanged() {
	if conn := e.udp; conn != nil {
		group := net.ParseIP(MulticastIP).To4()
		for _, n := range localIPv4s() {
			joinGroup(conn, group, n.IP)
		}
	}
	e.emit(Event{T: "reset"}) // the interface shows this device's address
	e.Announce()
	e.helloKnown()
	e.Scan()
}

func (e *Engine) helloKnown() {
	for _, k := range e.cfg.known() {
		if k.Addr != "" {
			go e.hello(k.Addr, k.FP)
		}
	}
}

// hello introduces us to addr and learns who is there.
func (e *Engine) hello(addr, expectFP string) (*DeviceInfo, error) {
	ctx, cancel := context.WithTimeout(e.ctx, 4*time.Second)
	defer cancel()
	body, _ := json.Marshal(e.Info())
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+addr+"/api/hello", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.helloClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.TLS == nil || len(resp.TLS.PeerCertificates) == 0 {
		return nil, errStatus(resp)
	}
	var info DeviceInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&info); err != nil {
		return nil, err
	}
	fp := fingerprint(resp.TLS.PeerCertificates[0].Raw)
	if info.FP != fp || idFromFP(fp) != info.ID {
		return nil, errBadIdentity
	}
	if expectFP != "" && fp != expectFP {
		return nil, errBadIdentity
	}
	host, _, _ := net.SplitHostPort(addr)
	e.seen(info, host, false)
	return &info, nil
}

// Scan probes the local subnet for devices (needed on iPhone, and on
// networks that block discovery packets).
func (e *Engine) Scan() {
	e.scanMu.Lock()
	if e.scanning {
		e.scanMu.Unlock()
		return
	}
	e.scanning = true
	e.scanMu.Unlock()
	e.emit(Event{T: "scan", Data: true})
	defer func() {
		e.scanMu.Lock()
		e.scanning = false
		e.scanMu.Unlock()
		e.emit(Event{T: "scan", Data: false})
	}()
	var hosts []string
	seenHost := map[string]bool{}
	for _, n := range localIPv4s() {
		for _, h := range subnetHosts(n) {
			s := h.String()
			if !seenHost[s] {
				seenHost[s] = true
				hosts = append(hosts, s)
			}
		}
	}
	e.mu.Lock()
	known := map[string]bool{}
	for _, p := range e.peers {
		if time.Since(p.LastSeen) < 20*time.Second {
			if h, _, err := net.SplitHostPort(p.Addr); err == nil {
				known[h] = true
			}
		}
	}
	e.mu.Unlock()
	jobs := make(chan string)
	var wg sync.WaitGroup
	for i := 0; i < 48; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for h := range jobs {
				if e.ctx.Err() != nil {
					continue
				}
				d := net.Dialer{Timeout: 600 * time.Millisecond}
				c, err := d.DialContext(e.ctx, "tcp4", net.JoinHostPort(h, strconv.Itoa(DefaultPort)))
				if err != nil {
					continue
				}
				c.Close()
				_, _ = e.hello(net.JoinHostPort(h, strconv.Itoa(DefaultPort)), "")
			}
		}()
	}
	for _, h := range hosts {
		if !known[h] {
			jobs <- h
		}
	}
	close(jobs)
	wg.Wait()
}

// AddByAddress connects to a device by IP (for other networks, VPNs, etc).
func (e *Engine) AddByAddress(addr string) (*DeviceInfo, error) {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, strconv.Itoa(DefaultPort))
	}
	info, err := e.hello(addr, "")
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	if p := e.peers[info.ID]; p != nil {
		p.Manual = true
		cp := *p
		e.mu.Unlock()
		e.cfg.remember(&cp)
	} else {
		e.mu.Unlock()
	}
	e.emitPeers()
	return info, nil
}

// ---------- network helpers ----------

// systemAddresses, when set, asks the phone for its addresses ("ip/prefix", one
// per line). Android 11 and later refuse net.Interfaces.
var systemAddresses func() string

func useSystemAddresses(f func() string) {
	systemAddresses = f
	wormhole.LocalAddresses = func() []string {
		var out []string
		for _, n := range localIPv4s() {
			out = append(out, n.IP.String())
		}
		return out
	}
}

func parseAddresses(s string) []*net.IPNet {
	var out []*net.IPNet
	for _, l := range strings.Fields(s) {
		ip, n, err := net.ParseCIDR(l)
		if err != nil {
			continue
		}
		if ip4 := ip.To4(); ip4 != nil && !ip4.IsLinkLocalUnicast() && !ip4.IsLoopback() {
			out = append(out, &net.IPNet{IP: ip4, Mask: n.Mask})
		}
	}
	return out
}

func localIPv4s() []*net.IPNet {
	if systemAddresses != nil {
		return parseAddresses(systemAddresses())
	}
	var out []*net.IPNet
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := n.IP.To4()
			if ip4 == nil || ip4.IsLinkLocalUnicast() || ip4.IsLoopback() {
				continue
			}
			out = append(out, &net.IPNet{IP: ip4, Mask: n.Mask})
		}
	}
	return out
}

func broadcastAddr(n *net.IPNet) net.IP {
	ip := n.IP.To4()
	mask := n.Mask
	if len(mask) == 16 {
		mask = mask[12:]
	}
	if ip == nil || len(mask) != 4 {
		return nil
	}
	ones, _ := net.IPMask(mask).Size()
	if ones >= 31 {
		return nil
	}
	b := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		b[i] = ip[i] | ^mask[i]
	}
	return b
}

// subnetHosts lists addresses to probe: the whole subnet when it is small,
// otherwise the /24 around our address.
func subnetHosts(n *net.IPNet) []net.IP {
	ip := n.IP.To4()
	mask := n.Mask
	if len(mask) == 16 {
		mask = mask[12:]
	}
	ones, _ := net.IPMask(mask).Size()
	if ones < 23 {
		ones = 24
		mask = net.CIDRMask(24, 32)
	}
	if ones >= 31 {
		return nil
	}
	base := binary.BigEndian.Uint32(ip) & binary.BigEndian.Uint32(mask)
	size := uint32(1) << (32 - ones)
	self := binary.BigEndian.Uint32(ip)
	out := make([]net.IP, 0, size)
	for i := uint32(1); i < size-1; i++ {
		v := base + i
		if v == self {
			continue
		}
		b := make(net.IP, 4)
		binary.BigEndian.PutUint32(b, v)
		out = append(out, b)
	}
	return out
}
