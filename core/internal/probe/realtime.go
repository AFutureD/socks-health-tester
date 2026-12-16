package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	C "github.com/metacubex/mihomo/constant"
	"github.com/proxypulse/healthcore/internal/config"
	"github.com/proxypulse/healthcore/internal/types"
)

type stunEndpoint struct {
	Name string
	IP   string
	Port uint16
}

type uplinkEndpoint struct {
	Name string
	URL  string
}

// Package-level defaults allow deterministic local mocking in unit tests.
var (
	defaultUDPPacingTargets = []stunEndpoint{
		{Name: "Cloudflare STUN (3478)", IP: "162.159.207.0", Port: 3478},
		{Name: "Google STUN (19302)", IP: "74.125.250.129", Port: 19302},
	}
	defaultUplinkTargets = []uplinkEndpoint{
		{Name: "Cloudflare Edge", URL: "https://speed.cloudflare.com/__up"},
		{Name: "HTTPBun Edge", URL: "https://httpbun.com/post"},
		{Name: "Zuplo Echo", URL: "https://echo.zuplo.io/"},
	}
	defaultUplinkSmallBytes     = 512 * 1024  // 512 KB threshold tier
	defaultUplinkSustainedBytes = 1536 * 1024 // 1.5 MB sustained tier (~2 MB total)
	defaultUDPPacingCount       = 48          // 48 x 1196B @ 15ms (~67 pkt/s, ~0.64 Mbps)
	defaultUDPPacingInterval    = 15 * time.Millisecond
)

// RunRealtimeMedia executes a general-purpose real-time media & sustained uplink health check:
// 1. Asynchronous ~1200B padded UDP pacing stream (exposes UoT head-of-line blocking, queue bloat, jitter, UDP MTU drops)
// 2. Tiered sustained uplink (512KB -> 1.5MB) with concurrent UDP Bufferbloat measurement.
// It runs on an isolated proxy instance (when mapping is provided) to avoid interfering with concurrent probes.
func RunRealtimeMedia(
	ctx context.Context,
	mapping map[string]any,
	sharedProxy C.Proxy,
	cfg types.ProbeConfig,
) types.RealtimeMediaResult {
	if !cfg.EnableRealtimeMedia {
		return types.RealtimeMediaResult{Tested: false}
	}

	// If LongConnection is running concurrently, wait past its 3 active heartbeats (~4.5s)
	// so our uplink/UDP stress executes during LongConnection's silent idle window (0 extra wall time, 0 interference).
	if cfg.LongConnDurationSec >= 10 && mapping != nil {
		select {
		case <-ctx.Done():
			return types.RealtimeMediaResult{Tested: false}
		case <-time.After(4500 * time.Millisecond):
		}
	}

	proxy := sharedProxy
	if mapping != nil {
		if iso, err := config.BuildProxy(mapping); err == nil {
			proxy = iso
			defer iso.Close()
		}
	}

	res := types.RealtimeMediaResult{Tested: true}
	timeout := time.Duration(cfg.TimeoutMs) * time.Millisecond

	// 1. Video-frame sized (~1196B) async UDP pacing probe
	if cfg.EnableUDP && ctx.Err() == nil {
		res.UDPPacing = probeUDPPacing(ctx, proxy, timeout)
		if res.UDPPacing.IdleRTTMs > 0 &&
			res.UDPPacing.LatencyRatio >= 2.2 &&
			(res.UDPPacing.P95Ms-res.UDPPacing.IdleRTTMs) >= 60 {
			res.SuspectedUoTBloat = true
		}
	}

	// 2. Tiered sustained uplink + concurrent UDP Bufferbloat probe
	if ctx.Err() == nil {
		res.Uplink = probeUplinkAndBufferbloat(ctx, proxy, cfg.EnableUDP, res.UDPPacing.IdleRTTMs, timeout)
	}

	return res
}

func makePaddedSTUNRequest(seq uint32, padBytes int) ([]byte, [12]byte) {
	attrLen := 0
	if padBytes > 0 {
		if rem := padBytes % 4; rem != 0 {
			padBytes += 4 - rem
		}
		attrLen = 4 + padBytes
	}
	req := make([]byte, 20+attrLen)
	binary.BigEndian.PutUint16(req[0:2], 0x0001)     // Binding Request
	binary.BigEndian.PutUint16(req[2:4], uint16(attrLen))
	binary.BigEndian.PutUint32(req[4:8], 0x2112A442) // Magic Cookie
	var txID [12]byte
	_, _ = rand.Read(txID[:])
	binary.BigEndian.PutUint32(txID[0:4], seq)
	copy(req[8:20], txID[:])
	if padBytes > 0 {
		binary.BigEndian.PutUint16(req[20:22], 0x0026) // RFC 5780 PADDING
		binary.BigEndian.PutUint16(req[22:24], uint16(padBytes))
	}
	return req, txID
}

func stunPingOnce(pc C.PacketConn, dst *net.UDPAddr, seq uint32, padBytes int, timeout time.Duration) (int64, bool) {
	req, txID := makePaddedSTUNRequest(seq, padBytes)
	t0 := time.Now()
	_ = pc.SetDeadline(time.Now().Add(timeout))
	if _, err := pc.WriteTo(req, dst); err != nil {
		return 0, false
	}
	buf := make([]byte, 2048)
	n, _, err := pc.ReadFrom(buf)
	if err != nil || n < 20 {
		return 0, false
	}
	if binary.BigEndian.Uint16(buf[0:2]) != 0x0101 || !bytes.Equal(buf[8:20], txID[:]) {
		return 0, false
	}
	return time.Since(t0).Milliseconds(), true
}

func probeUDPPacing(ctx context.Context, proxy C.Proxy, timeout time.Duration) types.UDPPacingResult {
	const padBytes = 1172 // 20B STUN header + 4B attr header + 1172B padding = 1196B (WebRTC RTP video frame size)
	res := types.UDPPacingResult{
		Tested:      true,
		PacketSize:  20 + 4 + padBytes,
		PacketsSent: defaultUDPPacingCount,
	}

	if !proxy.SupportUDP() {
		res.Error = "该代理协议未启用 UDP 转发"
		return res
	}

	// Pick first reachable STUN endpoint and establish serial 20B idle baseline RTT
	var selected stunEndpoint
	var idleRTTs []int64
	pingTimeout := minDuration(timeout, 1500*time.Millisecond)

	for _, ep := range defaultUDPPacingTargets {
		if ctx.Err() != nil {
			break
		}
		pc, err := DialPacket(ctx, proxy, ep.IP, ep.Port)
		if err != nil {
			res.Error = fmt.Sprintf("UDP 会话创建失败: %v", err)
			continue
		}
		dst := &net.UDPAddr{IP: net.ParseIP(ep.IP), Port: int(ep.Port)}
		var rtts []int64
		for i := 1; i <= 4; i++ {
			if ctx.Err() != nil {
				break
			}
			if rtt, ok := stunPingOnce(pc, dst, uint32(i), 0, pingTimeout); ok {
				rtts = append(rtts, rtt)
			}
		}
		_ = pc.Close()
		if len(rtts) > 0 {
			selected = ep
			idleRTTs = rtts
			res.Error = ""
			break
		}
	}

	if len(idleRTTs) == 0 {
		if res.Error == "" {
			res.Error = "STUN 基准 UDP 探测无响应"
		}
		return res
	}

	sort.Slice(idleRTTs, func(i, j int) bool { return idleRTTs[i] < idleRTTs[j] })
	res.Target = selected.Name
	res.IdleRTTMs = percentile(idleRTTs, 0.50)

	// Open fresh PacketConn for asynchronous 1196B video-frame pacing stream
	pc, err := DialPacket(ctx, proxy, selected.IP, selected.Port)
	if err != nil {
		res.Error = fmt.Sprintf("UDP 推流会话创建失败: %v", err)
		return res
	}
	dst := &net.UDPAddr{IP: net.ParseIP(selected.IP), Port: int(selected.Port)}

	var mu sync.Mutex
	sentAt := make(map[[12]byte]time.Time, defaultUDPPacingCount)
	sentSeq := make(map[[12]byte]uint32, defaultUDPPacingCount)
	var rtts []int64
	var lastSeq uint32
	outOfOrder := 0

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 2048)
		for {
			_ = pc.SetReadDeadline(time.Now().Add(1200 * time.Millisecond))
			n, _, rErr := pc.ReadFrom(buf)
			if rErr != nil {
				return
			}
			if n < 20 || binary.BigEndian.Uint16(buf[0:2]) != 0x0101 {
				continue
			}
			var txID [12]byte
			copy(txID[:], buf[8:20])
			now := time.Now()

			mu.Lock()
			if t0, ok := sentAt[txID]; ok {
				delete(sentAt, txID)
				rtts = append(rtts, now.Sub(t0).Milliseconds())
				seq := sentSeq[txID]
				if seq < lastSeq {
					outOfOrder++
				} else {
					lastSeq = seq
				}
			}
			mu.Unlock()
		}
	}()

	for i := 1; i <= defaultUDPPacingCount; i++ {
		if ctx.Err() != nil {
			break
		}
		req, txID := makePaddedSTUNRequest(uint32(100+i), padBytes)
		mu.Lock()
		sentAt[txID] = time.Now()
		sentSeq[txID] = uint32(i)
		mu.Unlock()
		_ = pc.SetWriteDeadline(time.Now().Add(1 * time.Second))
		_, _ = pc.WriteTo(req, dst)

		if i < defaultUDPPacingCount {
			select {
			case <-ctx.Done():
			case <-time.After(defaultUDPPacingInterval):
			}
		}
	}

	// Drain in-flight responses cleanly
	select {
	case <-ctx.Done():
	case <-time.After(900 * time.Millisecond):
	}
	_ = pc.Close()
	<-readDone

	mu.Lock()
	res.PacketsReceived = len(rtts)
	res.OutOfOrder = outOfOrder
	mu.Unlock()

	if res.PacketsSent > 0 {
		res.LossRate = round2(float64(res.PacketsSent-res.PacketsReceived) / float64(res.PacketsSent))
	}
	if res.PacketsReceived == 0 {
		res.LargeMTUOK = false
		res.OK = false
		res.Error = fmt.Sprintf("1196B 大包 UDP 全部丢失（疑似 UDP MTU 分片黑洞，20B 空载 %dms）", res.IdleRTTMs)
		return res
	}

	sorted := append([]int64(nil), rtts...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	res.P50Ms = percentile(sorted, 0.50)
	res.P95Ms = percentile(sorted, 0.95)
	res.MaxMs = sorted[len(sorted)-1]
	res.JitterMs = computeJitter(rtts)
	if res.IdleRTTMs > 0 {
		res.LatencyRatio = math.Round((float64(res.P95Ms)/float64(res.IdleRTTMs))*10) / 10
	}
	res.LargeMTUOK = res.PacketsReceived*2 >= res.PacketsSent
	res.OK = res.LargeMTUOK && res.LossRate <= 0.25
	if !res.LargeMTUOK {
		res.Error = fmt.Sprintf("1196B 大包丢包严重 (%d/%d)，存在 UDP MTU 或限流风险", res.PacketsReceived, res.PacketsSent)
	}
	return res
}

func newUploadHTTPClient(proxy C.Proxy, timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DisableKeepAlives:     true,
			TLSHandshakeTimeout:   minDuration(timeout, 5*time.Second),
			ResponseHeaderTimeout: timeout,
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS12,
				NextProtos: []string{"http/1.1"},
			},
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, portStr, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				p, err := strconv.Atoi(portStr)
				if err != nil || p <= 0 || p > 65535 {
					return nil, fmt.Errorf("无效端口: %s", portStr)
				}
				return DialTCP(ctx, proxy, host, uint16(p))
			},
		},
	}
}

func postUploadPayload(ctx context.Context, client *http.Client, targetURL string, payload []byte) (int, int64, float64, error) {
	t0 := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(payload))
	if err != nil {
		return 0, 0, 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.ContentLength = int64(len(payload))

	resp, err := client.Do(req)
	dur := time.Since(t0)
	durMs := dur.Milliseconds()
	if err != nil {
		return 0, durMs, 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
	_ = resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, durMs, 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	secs := dur.Seconds()
	if secs < 0.001 {
		secs = 0.001
	}
	mbps := round2((float64(len(payload)) * 8.0 / 1e6) / secs)
	return resp.StatusCode, durMs, mbps, nil
}

func probeUplinkAndBufferbloat(
	ctx context.Context,
	proxy C.Proxy,
	enableUDP bool,
	knownIdleUDPRTT int64,
	timeout time.Duration,
) types.UplinkProbeResult {
	res := types.UplinkProbeResult{
		Tested:         true,
		SmallBytes:     defaultUplinkSmallBytes,
		SustainedBytes: defaultUplinkSustainedBytes,
		IdleUDPRTTMs:   knownIdleUDPRTT,
	}

	smallPayload := make([]byte, defaultUplinkSmallBytes)
	_, _ = rand.Read(smallPayload)

	// Tier 1: 512 KB upload across fallback targets (eliminates single-CDN WAF false positives)
	smallTimeout := minDuration(timeout, 6500*time.Millisecond)
	smallClient := newUploadHTTPClient(proxy, smallTimeout)
	var chosen uplinkEndpoint

	for _, ep := range defaultUplinkTargets {
		if ctx.Err() != nil {
			break
		}
		uCtx, cancel := context.WithTimeout(ctx, smallTimeout)
		_, durMs, mbps, err := postUploadPayload(uCtx, smallClient, ep.URL, smallPayload)
		cancel()
		if err == nil {
			chosen = ep
			res.Endpoint = ep.Name
			res.SmallOK = true
			res.SmallDurationMs = durMs
			res.SmallMbps = mbps
			res.Error = ""
			break
		}
		if res.Error == "" {
			res.Error = fmt.Sprintf("512KB 上行失败 (%s): %v", ep.Name, err)
		}
		res.SmallDurationMs = durMs
	}

	if !res.SmallOK {
		res.Stalled = true
		res.OK = false
		return res
	}

	// Prepare concurrent UDP Bufferbloat monitor during Tier 2 sustained upload
	var udpPC C.PacketConn
	var udpDst *net.UDPAddr
	if enableUDP && proxy.SupportUDP() && ctx.Err() == nil {
		for _, ep := range defaultUDPPacingTargets {
			pc, err := DialPacket(ctx, proxy, ep.IP, ep.Port)
			if err != nil {
				continue
			}
			dst := &net.UDPAddr{IP: net.ParseIP(ep.IP), Port: int(ep.Port)}
			if res.IdleUDPRTTMs <= 0 {
				var base []int64
				for i := 1; i <= 3; i++ {
					if rtt, ok := stunPingOnce(pc, dst, uint32(i), 0, 1200*time.Millisecond); ok {
						base = append(base, rtt)
					}
				}
				if len(base) > 0 {
					sort.Slice(base, func(i, j int) bool { return base[i] < base[j] })
					res.IdleUDPRTTMs = percentile(base, 0.50)
				}
			}
			if res.IdleUDPRTTMs > 0 {
				udpPC = pc
				udpDst = dst
				break
			}
			_ = pc.Close()
		}
	}

	// Tier 2: 1.5 MB sustained upload with concurrent UDP latency sampling
	sustainedPayload := make([]byte, defaultUplinkSustainedBytes)
	_, _ = rand.Read(sustainedPayload)

	sustainedTimeout := minDuration(timeout, 8*time.Second)
	sustainedClient := newUploadHTTPClient(proxy, sustainedTimeout)

	var loadedRTTs []int64
	loadedSent := 0
	stopUDP := make(chan struct{})
	var udpWG sync.WaitGroup

	if udpPC != nil {
		udpWG.Add(1)
		go func() {
			defer udpWG.Done()
			seq := uint32(500)
			for {
				select {
				case <-stopUDP:
					return
				case <-ctx.Done():
					return
				default:
					seq++
					loadedSent++
					if rtt, ok := stunPingOnce(udpPC, udpDst, seq, 0, 1500*time.Millisecond); ok {
						loadedRTTs = append(loadedRTTs, rtt)
					}
					select {
					case <-stopUDP:
						return
					case <-ctx.Done():
						return
					case <-time.After(60 * time.Millisecond):
					}
				}
			}
		}()
	}

	uCtx, cancel := context.WithTimeout(ctx, sustainedTimeout)
	_, durMs, mbps, err := postUploadPayload(uCtx, sustainedClient, chosen.URL, sustainedPayload)
	cancel()

	close(stopUDP)
	if udpPC != nil {
		_ = udpPC.Close() // Unblock any in-flight ReadFrom immediately
	}
	udpWG.Wait()

	res.SustainedDurMs = durMs
	res.LoadedUDPSent = loadedSent
	res.LoadedUDPRecv = len(loadedRTTs)
	if len(loadedRTTs) > 0 {
		sorted := append([]int64(nil), loadedRTTs...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
		res.LoadedUDPP50Ms = percentile(sorted, 0.50)
		res.LoadedUDPP95Ms = percentile(sorted, 0.95)
		res.LoadedUDPMaxMs = sorted[len(sorted)-1]
		if res.IdleUDPRTTMs > 0 && res.LoadedUDPP95Ms > res.IdleUDPRTTMs {
			res.BufferbloatMs = res.LoadedUDPP95Ms - res.IdleUDPRTTMs
		}
	}

	if err != nil {
		res.SustainedOK = false
		res.Stalled = true
		res.OK = false
		res.Error = fmt.Sprintf("1.5MB 持续上行超时/中断 (%s): %v", chosen.Name, err)
		return res
	}

	res.SustainedOK = true
	res.SustainedMbps = mbps
	res.Stalled = mbps < 2.0
	res.OK = !res.Stalled
	if res.Stalled {
		res.Error = fmt.Sprintf("持续上行速率偏低 (%.2f Mbps < 2.0 Mbps)", mbps)
	}
	return res
}
