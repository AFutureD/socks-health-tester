package probe

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	C "github.com/metacubex/mihomo/constant"
	"github.com/miekg/dns"
	"github.com/proxypulse/healthcore/internal/types"
)

// RunProtocol executes Dimension 3: UDP relay & STUN NAT type, DNS health & poisoning,
// IPv4/IPv6 dual-stack & fallback-trap detection, and medium-payload MTU integrity.
func RunProtocol(
	ctx context.Context,
	proxy C.Proxy,
	cfg types.ProbeConfig,
	tlsIntegrity types.TLSIntegrityResult,
) types.ProtocolResult {
	res := types.ProtocolResult{
		TLSIntegrity: tlsIntegrity,
	}
	timeout := time.Duration(cfg.TimeoutMs) * time.Millisecond

	if cfg.EnableUDP {
		res.UDP = probeUDPAndNAT(ctx, proxy, timeout)
	}
	if cfg.EnableDNS {
		res.DNS = probeDNSHealth(ctx, proxy, res.UDP.Supported, timeout)
	}

	// IPv4 & IPv6 dual-stack check
	res.IPv4 = probeIPStack(ctx, proxy, "https://api4.ipify.org", "https://1.1.1.1/cdn-cgi/trace", timeout)
	if cfg.EnableIPv6 {
		res.IPv6 = probeIPStack(ctx, proxy, "https://api6.ipify.org", "https://[2606:4700:4700::1111]/cdn-cgi/trace", minDuration(timeout, 4500*time.Millisecond))
		if res.DNS.Tested && res.DNS.HasAAAA && !res.IPv6.OK {
			res.DualStackTrap = true
		}
		// Silent blackhole: IPv6 hangs waiting for timeout (>=2.5s) instead of returning fast RST/unreachable
		if !res.IPv6.OK && res.IPv6.RTTMs >= 2500 {
			res.IPv6Blackhole = true
		}
	}

	if cfg.EnableMTU {
		res.MTUPayload = probeMTUPayload(ctx, proxy, timeout)
	}

	return res
}

func probeUDPAndNAT(ctx context.Context, proxy C.Proxy, timeout time.Duration) types.UDPResult {
	res := types.UDPResult{
		Tested:  true,
		NATType: "blocked",
	}

	if !proxy.SupportUDP() {
		res.Error = "该代理协议/配置未开启 UDP 转发"
		return res
	}

	// 1. Send 4 UDP DNS packets to 1.1.1.1:53 via ListenPacketContext to measure UDP support & loss
	const packets = 4
	res.PacketsSent = packets

	pc, err := DialPacket(ctx, proxy, "1.1.1.1", 53)
	if err != nil {
		res.Error = fmt.Sprintf("UDP 监听创建失败: %v", err)
		return res
	}
	defer pc.Close()

	dstAddr := &net.UDPAddr{IP: net.ParseIP("1.1.1.1"), Port: 53}
	var sumRtt int64
	buf := make([]byte, 2048)

	for i := 0; i < packets; i++ {
		if ctx.Err() != nil {
			break
		}
		m := new(dns.Msg)
		m.SetQuestion(dns.Fqdn("cloudflare.com"), dns.TypeA)
		m.RecursionDesired = true
		wire, err := m.Pack()
		if err != nil {
			continue
		}

		t0 := time.Now()
		_ = pc.SetDeadline(time.Now().Add(minDuration(timeout, 3*time.Second)))
		if _, err := pc.WriteTo(wire, dstAddr); err != nil {
			if res.Error == "" {
				res.Error = fmt.Sprintf("UDP 发包失败: %v", err)
			}
			continue
		}
		n, _, err := pc.ReadFrom(buf)
		if err != nil {
			if res.Error == "" {
				res.Error = fmt.Sprintf("UDP 收包超时/失败: %v", err)
			}
			continue
		}
		var resp dns.Msg
		if err := resp.Unpack(buf[:n]); err == nil && resp.Id == m.Id {
			res.PacketsReceived++
			sumRtt += time.Since(t0).Milliseconds()
		}
	}

	if res.PacketsSent > 0 {
		res.LossRate = float64(res.PacketsSent-res.PacketsReceived) / float64(res.PacketsSent)
	}
	if res.PacketsReceived > 0 {
		res.Supported = true
		res.Error = ""
		res.AvgRTTMs = sumRtt / int64(res.PacketsReceived)
		res.NATType = "unknown"

		// 2. Probe STUN NAT behavior using two distinct STUN endpoints on a shared UDP socket
		natType, mapped := probeSTUNNAT(ctx, proxy, minDuration(timeout, 3500*time.Millisecond))
		if natType != "" {
			res.NATType = natType
		}
		res.MappedAddr = mapped
	}
	return res
}

// probeSTUNNAT sends RFC 5389 Binding Requests to two distinct STUN IP:ports over the same PacketConn
// to distinguish Endpoint-Independent Mapping ("cone") from Endpoint-Dependent ("symmetric").
func probeSTUNNAT(ctx context.Context, proxy C.Proxy, timeout time.Duration) (string, string) {
	// Well-known public STUN endpoints (Google & Cloudflare)
	endpoints := []struct {
		ip   string
		port int
	}{
		{"74.125.250.129", 19302}, // stun.l.google.com
		{"162.159.207.0", 3478},   // stun.cloudflare.com
	}

	pc, err := DialPacket(ctx, proxy, endpoints[0].ip, uint16(endpoints[0].port))
	if err != nil {
		return "unknown", ""
	}
	defer pc.Close()

	var mappedAddrs []string
	for _, ep := range endpoints {
		if ctx.Err() != nil {
			break
		}
		addr := &net.UDPAddr{IP: net.ParseIP(ep.ip), Port: ep.port}
		mapped, ok := stunBinding(pc, addr, timeout)
		if ok && mapped != "" {
			mappedAddrs = append(mappedAddrs, mapped)
		}
	}

	if len(mappedAddrs) == 0 {
		return "unknown", ""
	}
	if len(mappedAddrs) == 1 {
		return "cone", mappedAddrs[0]
	}
	if mappedAddrs[0] == mappedAddrs[1] {
		return "cone", mappedAddrs[0]
	}
	return "symmetric", mappedAddrs[0]
}

func stunBinding(pc C.PacketConn, dst *net.UDPAddr, timeout time.Duration) (string, bool) {
	// RFC 5389 Binding Request (20 bytes)
	req := make([]byte, 20)
	binary.BigEndian.PutUint16(req[0:2], 0x0001)     // Binding Request
	binary.BigEndian.PutUint16(req[2:4], 0x0000)     // Length = 0
	binary.BigEndian.PutUint32(req[4:8], 0x2112A442) // Magic Cookie
	_, _ = rand.Read(req[8:20])                      // Transaction ID

	_ = pc.SetDeadline(time.Now().Add(timeout))
	if _, err := pc.WriteTo(req, dst); err != nil {
		return "", false
	}

	buf := make([]byte, 1024)
	n, _, err := pc.ReadFrom(buf)
	if err != nil || n < 20 {
		return "", false
	}
	// Verify Binding Success Response (0x0101) and matching Transaction ID
	if binary.BigEndian.Uint16(buf[0:2]) != 0x0101 {
		return "", false
	}
	for i := 8; i < 20; i++ {
		if buf[i] != req[i] {
			return "", false
		}
	}

	// Parse attributes for XOR-MAPPED-ADDRESS (0x0020) or MAPPED-ADDRESS (0x0001)
	offset := 20
	for offset+4 <= n {
		attrType := binary.BigEndian.Uint16(buf[offset : offset+2])
		attrLen := int(binary.BigEndian.Uint16(buf[offset+2 : offset+4]))
		offset += 4
		if offset+attrLen > n {
			break
		}
		val := buf[offset : offset+attrLen]
		if (attrType == 0x0020 || attrType == 0x0001) && attrLen >= 8 {
			family := val[1]
			rawPort := binary.BigEndian.Uint16(val[2:4])
			if attrType == 0x0020 {
				rawPort ^= 0x2112
			}
			if family == 0x01 && attrLen >= 8 { // IPv4
				ipBytes := make([]byte, 4)
				copy(ipBytes, val[4:8])
				if attrType == 0x0020 {
					magic := []byte{0x21, 0x12, 0xA4, 0x42}
					for j := 0; j < 4; j++ {
						ipBytes[j] ^= magic[j]
					}
				}
				return fmt.Sprintf("%s:%d", net.IP(ipBytes).String(), rawPort), true
			}
		}
		// STUN attributes are padded to 4-byte boundaries
		if rem := attrLen % 4; rem != 0 {
			attrLen += 4 - rem
		}
		offset += attrLen
	}
	return "", false
}

func probeDNSHealth(ctx context.Context, proxy C.Proxy, udpSupported bool, timeout time.Duration) types.DNSResult {
	res := types.DNSResult{Tested: true}
	domains := []string{"www.google.com", "github.com"}

	var totalMs int64
	var okQueries int
	var resolved []string
	var hijackReasons []string

	for _, domain := range domains {
		if ctx.Err() != nil {
			break
		}
		ips, rtt, err := queryDNSThroughProxy(ctx, proxy, domain, dns.TypeA, udpSupported, minDuration(timeout, 4*time.Second))
		if err != nil {
			if res.Error == "" {
				res.Error = fmt.Sprintf("DNS 解析 %s 失败: %v", domain, err)
			}
			continue
		}
		okQueries++
		totalMs += rtt
		for _, ipStr := range ips {
			resolved = append(resolved, ipStr)
			ip := net.ParseIP(ipStr)
			if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
				res.Poisoned = true
				hijackReasons = append(hijackReasons, fmt.Sprintf("%s 返回了保留/私有地址 %s", domain, ipStr))
			}
		}
	}

	// Check AAAA record for www.google.com to detect dual-stack trap
	if aaaaIPs, _, err := queryDNSThroughProxy(ctx, proxy, "www.google.com", dns.TypeAAAA, udpSupported, minDuration(timeout, 3*time.Second)); err == nil && len(aaaaIPs) > 0 {
		res.HasAAAA = true
	}

	if okQueries > 0 {
		res.OK = true
		res.Error = ""
		res.AvgRTTMs = totalMs / int64(okQueries)
		res.ResolvedIPs = resolved
	}
	if len(hijackReasons) > 0 {
		res.HijackDetails = strings.Join(hijackReasons, "; ")
	}
	return res
}

func queryDNSThroughProxy(
	ctx context.Context,
	proxy C.Proxy,
	domain string,
	qtype uint16,
	useUDP bool,
	timeout time.Duration,
) ([]string, int64, error) {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(domain), qtype)
	m.RecursionDesired = true

	t0 := time.Now()
	if useUDP {
		if ips, err := exchangeDNSUDP(ctx, proxy, "1.1.1.1", 53, m, timeout); err == nil {
			return ips, time.Since(t0).Milliseconds(), nil
		}
	}
	// TCP DNS fallback over proxy.DialContext (RFC 1035 over TCP)
	ips, err := exchangeDNSTCP(ctx, proxy, "1.1.1.1", 53, m, timeout)
	return ips, time.Since(t0).Milliseconds(), err
}

func exchangeDNSUDP(ctx context.Context, proxy C.Proxy, server string, port uint16, m *dns.Msg, timeout time.Duration) ([]string, error) {
	pc, err := DialPacket(ctx, proxy, server, port)
	if err != nil {
		return nil, err
	}
	defer pc.Close()

	wire, err := m.Pack()
	if err != nil {
		return nil, err
	}
	_ = pc.SetDeadline(time.Now().Add(timeout))
	dst := &net.UDPAddr{IP: net.ParseIP(server), Port: int(port)}
	if _, err := pc.WriteTo(wire, dst); err != nil {
		return nil, err
	}
	buf := make([]byte, 2048)
	n, _, err := pc.ReadFrom(buf)
	if err != nil {
		return nil, err
	}
	var resp dns.Msg
	if err := resp.Unpack(buf[:n]); err != nil {
		return nil, err
	}
	return extractDNSIPs(&resp), nil
}

func exchangeDNSTCP(ctx context.Context, proxy C.Proxy, server string, port uint16, m *dns.Msg, timeout time.Duration) ([]string, error) {
	dCtx, cancel := context.WithTimeout(ctx, timeout)
	conn, err := DialTCP(dCtx, proxy, server, port)
	cancel()
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	wire, err := m.Pack()
	if err != nil {
		return nil, err
	}
	frame := make([]byte, 2+len(wire))
	binary.BigEndian.PutUint16(frame[0:2], uint16(len(wire)))
	copy(frame[2:], wire)
	if _, err := conn.Write(frame); err != nil {
		return nil, err
	}

	var lenBuf [2]byte
	if _, err := io.ReadFull(conn, lenBuf[:]); err != nil {
		return nil, err
	}
	respLen := int(binary.BigEndian.Uint16(lenBuf[:]))
	if respLen <= 0 || respLen > 65535 {
		return nil, fmt.Errorf("异常 DNS TCP 长度: %d", respLen)
	}
	respBuf := make([]byte, respLen)
	if _, err := io.ReadFull(conn, respBuf); err != nil {
		return nil, err
	}
	var resp dns.Msg
	if err := resp.Unpack(respBuf); err != nil {
		return nil, err
	}
	return extractDNSIPs(&resp), nil
}

func extractDNSIPs(resp *dns.Msg) []string {
	var ips []string
	for _, ans := range resp.Answer {
		switch rr := ans.(type) {
		case *dns.A:
			ips = append(ips, rr.A.String())
		case *dns.AAAA:
			ips = append(ips, rr.AAAA.String())
		}
	}
	return ips
}

func probeIPStack(ctx context.Context, proxy C.Proxy, primaryURL, fallbackURL string, timeout time.Duration) types.StackResult {
	res := types.StackResult{Tested: true}
	client := NewHTTPClient(proxy, timeout, true)

	for _, u := range []string{primaryURL, fallbackURL} {
		if ctx.Err() != nil {
			break
		}
		t0 := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", "ProxyPulse-HealthTester/1.0")
		resp, err := client.Do(req)
		elapsed := time.Since(t0).Milliseconds()
		if err != nil {
			res.Error = err.Error()
			if elapsed > res.RTTMs {
				res.RTTMs = elapsed
			}
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if readErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
			continue
		}

		ipStr := extractIPFromBody(string(body))
		if ipStr != "" {
			res.OK = true
			res.Error = ""
			res.ExitIP = ipStr
			res.RTTMs = time.Since(t0).Milliseconds()
			return res
		}
	}
	return res
}

func extractIPFromBody(body string) string {
	trimmed := strings.TrimSpace(body)
	if net.ParseIP(trimmed) != nil {
		return trimmed
	}
	for _, line := range strings.Split(trimmed, "\n") {
		if strings.HasPrefix(line, "ip=") {
			val := strings.TrimSpace(strings.TrimPrefix(line, "ip="))
			if net.ParseIP(val) != nil {
				return val
			}
		}
	}
	return ""
}

// probeMTUPayload fetches a deterministic 32KB payload through the proxy to catch MTU blackholes,
// PMTU fragmentation drops, or mid-stream resets without performing a bandwidth speedtest.
func probeMTUPayload(ctx context.Context, proxy C.Proxy, timeout time.Duration) types.MTUResult {
	const expected = 32768
	res := types.MTUResult{
		Tested:        true,
		ExpectedBytes: expected,
	}

	client := NewHTTPClient(proxy, timeout, true)
	t0 := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://speed.cloudflare.com/__down?bytes=32768", nil)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	req.Header.Set("User-Agent", "ProxyPulse-HealthTester/1.0")
	resp, err := client.Do(req)
	if err != nil {
		res.Error = fmt.Sprintf("中包测试请求失败: %v", err)
		return res
	}
	defer resp.Body.Close()

	n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, expected+1024))
	res.RTTMs = time.Since(t0).Milliseconds()
	res.ReceivedBytes = int(n)
	if err != nil {
		res.Error = fmt.Sprintf("中包读取中断 (MTU/RST 风险): %v", err)
		return res
	}
	if resp.StatusCode == 200 && int(n) >= expected {
		res.OK = true
		return res
	}
	res.Error = fmt.Sprintf("接收字节不足 (%d / %d, HTTP %d)", n, expected, resp.StatusCode)
	return res
}
