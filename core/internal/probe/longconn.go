package probe

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	C "github.com/metacubex/mihomo/constant"
	"github.com/proxypulse/healthcore/internal/types"
)

// RunLongConnection executes Dimension 2 using a two-phase realistic resilience probe:
// Phase 1: Active stream heartbeats (verifying baseline RTT & jitter).
// Phase 2: Idle-silence hold (zero traffic for ~65% of PlannedSec, then resuming on the SAME socket)
// to catch NAT / AnyTLS silent idle drops, half-open freezes, and TCP RSTs missed by rapid pings.
func RunLongConnection(ctx context.Context, proxy C.Proxy, cfg types.ProbeConfig) types.LongConnResult {
	if cfg.LongConnDurationSec <= 0 {
		return types.LongConnResult{Tested: false}
	}

	interval := time.Duration(cfg.LongConnIntervalSec) * time.Second
	if interval < time.Second {
		interval = 2 * time.Second
	}
	timeout := time.Duration(cfg.TimeoutMs) * time.Millisecond

	wsTargets := []string{
		"wss://ws.postman-echo.com/raw",
		"wss://echo.websocket.org",
	}
	for _, target := range wsTargets {
		if ctx.Err() != nil {
			break
		}
		if res, ok := runWebSocketKeepAlive(ctx, proxy, target, cfg.LongConnDurationSec, interval, timeout); ok {
			return res
		}
	}

	return runPinnedTLSKeepAlive(ctx, proxy, cfg.TargetURL, cfg.LongConnDurationSec, interval, timeout)
}

func computeIdleWindowSec(plannedSec int) int {
	if plannedSec < 8 {
		return 0
	}
	idle := int(float64(plannedSec) * 0.65)
	if idle < 6 {
		idle = 6
	}
	if idle > plannedSec-4 {
		idle = plannedSec - 4
	}
	return idle
}

func runWebSocketKeepAlive(
	ctx context.Context,
	proxy C.Proxy,
	wsURL string,
	plannedSec int,
	interval time.Duration,
	timeout time.Duration,
) (types.LongConnResult, bool) {
	httpClient := NewHTTPClient(proxy, timeout, false)
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	wsConn, _, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPClient: httpClient,
	})
	cancel()
	if err != nil {
		return types.LongConnResult{}, false
	}
	defer wsConn.CloseNow()

	idleSec := computeIdleWindowSec(plannedSec)
	res := types.LongConnResult{
		Tested:          true,
		Protocol:        "wss-echo+idle",
		Target:          wsURL,
		PlannedSec:      plannedSec,
		IdleTested:      idleSec > 0,
		IdleDurationSec: idleSec,
	}

	start := time.Now()
	var rtts []int64
	seq := 0

	sendEcho := func(isPostIdle bool) error {
		seq++
		hbStart := time.Now()
		hbCtx, hbCancel := context.WithTimeout(ctx, minDuration(timeout, 6*time.Second))
		payload := fmt.Sprintf("proxypulse-hb-%d", seq)
		hbErr := wsConn.Write(hbCtx, websocket.MessageText, []byte(payload))
		if hbErr == nil {
			_, _, hbErr = wsConn.Read(hbCtx)
		}
		hbCancel()

		rttMs := time.Since(hbStart).Milliseconds()
		elapsed := time.Since(start).Seconds()
		res.HeartbeatsSent++

		if hbErr != nil {
			res.Beats = append(res.Beats, types.HeartbeatSample{
				Seq:        seq,
				ElapsedSec: round2(elapsed),
				OK:         false,
				RTTMs:      rttMs,
				IsPostIdle: isPostIdle,
				Error:      hbErr.Error(),
			})
			return hbErr
		}

		res.HeartbeatsAcked++
		rtts = append(rtts, rttMs)
		if isPostIdle {
			res.IdleSurvived = true
			res.PostIdleRTTMs = rttMs
		}
		res.Beats = append(res.Beats, types.HeartbeatSample{
			Seq:        seq,
			ElapsedSec: round2(elapsed),
			OK:         true,
			RTTMs:      rttMs,
			IsPostIdle: isPostIdle,
		})
		return nil
	}

	// Phase 1: 3 active heartbeats spaced by min(interval, 2s)
	activeBeats := 3
	if plannedSec < 6 {
		activeBeats = 2
	}
	activeSpacing := minDuration(interval, 2*time.Second)

	for i := 0; i < activeBeats; i++ {
		if ctx.Err() != nil {
			res.DisconnectReason = "用户手动中止"
			finalizeLongConn(&res, start, rtts)
			return res, true
		}
		if err := sendEcho(false); err != nil {
			if seq == 1 {
				return types.LongConnResult{}, false
			}
			classifyDisconnect(&res, err)
			finalizeLongConn(&res, start, rtts)
			return res, true
		}
		if i < activeBeats-1 {
			select {
			case <-ctx.Done():
				res.DisconnectReason = "用户手动中止"
				finalizeLongConn(&res, start, rtts)
				return res, true
			case <-time.After(activeSpacing):
			}
		}
	}

	// Phase 2: Pure idle-silence hold (zero traffic!) then resume on the exact same WebSocket
	if idleSec > 0 && ctx.Err() == nil {
		select {
		case <-ctx.Done():
			res.DisconnectReason = "用户手动中止"
		case <-time.After(time.Duration(idleSec) * time.Second):
			if err := sendEcho(true); err != nil {
				classifyDisconnect(&res, fmt.Errorf("静默 %ds 后连接失效: %w", idleSec, err))
			}
		}
	}

	finalizeLongConn(&res, start, rtts)
	return res, true
}

func runPinnedTLSKeepAlive(
	ctx context.Context,
	proxy C.Proxy,
	targetURL string,
	plannedSec int,
	interval time.Duration,
	timeout time.Duration,
) types.LongConnResult {
	u, err := url.Parse(targetURL)
	if err != nil || u.Hostname() == "" {
		u, _ = url.Parse("https://www.gstatic.com/generate_204")
	}
	host := u.Hostname()
	isHTTPS := strings.EqualFold(u.Scheme, "https")
	port := uint16(80)
	if isHTTPS {
		port = 443
	}
	if u.Port() != "" {
		if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 && p <= 65535 {
			port = uint16(p)
		}
	}
	reqPath := u.RequestURI()
	if reqPath == "" {
		reqPath = "/"
	}

	idleSec := computeIdleWindowSec(plannedSec)
	res := types.LongConnResult{
		Tested:          true,
		Protocol:        "tls-keepalive+idle",
		Target:          fmt.Sprintf("%s:%d", host, port),
		PlannedSec:      plannedSec,
		IdleTested:      idleSec > 0,
		IdleDurationSec: idleSec,
	}

	dialCtx, dialCancel := context.WithTimeout(ctx, timeout)
	rawConn, err := DialTCP(dialCtx, proxy, host, port)
	dialCancel()
	if err != nil {
		res.DropCount = 1
		res.DisconnectReason = fmt.Sprintf("长连接建连失败: %v", err)
		return res
	}
	defer rawConn.Close()

	var conn net.Conn = rawConn
	if isHTTPS {
		tlsConn := tls.Client(rawConn, &tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS12,
			NextProtos: []string{"http/1.1"},
		})
		hsCtx, hsCancel := context.WithTimeout(ctx, timeout)
		err := tlsConn.HandshakeContext(hsCtx)
		hsCancel()
		if err != nil {
			res.DropCount = 1
			res.DisconnectReason = fmt.Sprintf("长连接 TLS 握手失败: %v", err)
			return res
		}
		conn = tlsConn
	}

	br := bufio.NewReader(conn)
	reqPayload := fmt.Sprintf(
		"GET %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: ProxyPulse-KeepAlive/1.0\r\nConnection: keep-alive\r\n\r\n",
		reqPath, u.Host,
	)

	start := time.Now()
	var rtts []int64
	seq := 0

	sendKeepAlive := func(isPostIdle bool) error {
		seq++
		hbStart := time.Now()
		_ = conn.SetDeadline(time.Now().Add(minDuration(timeout, 6*time.Second)))

		_, writeErr := io.WriteString(conn, reqPayload)
		var hbErr error
		if writeErr != nil {
			hbErr = writeErr
		} else {
			resp, readErr := http.ReadResponse(br, nil)
			if readErr != nil {
				hbErr = readErr
			} else {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
				if resp.Close {
					hbErr = errors.New("远端主动关闭 keep-alive 连接")
				}
			}
		}

		rttMs := time.Since(hbStart).Milliseconds()
		elapsed := time.Since(start).Seconds()
		res.HeartbeatsSent++

		if hbErr != nil {
			res.Beats = append(res.Beats, types.HeartbeatSample{
				Seq:        seq,
				ElapsedSec: round2(elapsed),
				OK:         false,
				RTTMs:      rttMs,
				IsPostIdle: isPostIdle,
				Error:      hbErr.Error(),
			})
			return hbErr
		}

		res.HeartbeatsAcked++
		rtts = append(rtts, rttMs)
		if isPostIdle {
			res.IdleSurvived = true
			res.PostIdleRTTMs = rttMs
		}
		res.Beats = append(res.Beats, types.HeartbeatSample{
			Seq:        seq,
			ElapsedSec: round2(elapsed),
			OK:         true,
			RTTMs:      rttMs,
			IsPostIdle: isPostIdle,
		})
		return nil
	}

	activeBeats := 3
	if plannedSec < 6 {
		activeBeats = 2
	}
	activeSpacing := minDuration(interval, 2*time.Second)

	for i := 0; i < activeBeats; i++ {
		if ctx.Err() != nil {
			res.DisconnectReason = "用户手动中止"
			finalizeLongConn(&res, start, rtts)
			return res
		}
		if err := sendKeepAlive(false); err != nil {
			classifyDisconnect(&res, err)
			finalizeLongConn(&res, start, rtts)
			return res
		}
		if i < activeBeats-1 {
			select {
			case <-ctx.Done():
				res.DisconnectReason = "用户手动中止"
				finalizeLongConn(&res, start, rtts)
				return res
			case <-time.After(activeSpacing):
			}
		}
	}

	// Phase 2: Pure idle-silence hold
	if idleSec > 0 && ctx.Err() == nil {
		// Clear deadline during intentional idle sleep
		_ = conn.SetDeadline(time.Time{})
		select {
		case <-ctx.Done():
			res.DisconnectReason = "用户手动中止"
		case <-time.After(time.Duration(idleSec) * time.Second):
			if err := sendKeepAlive(true); err != nil {
				classifyDisconnect(&res, fmt.Errorf("静默 %ds 后连接失效: %w", idleSec, err))
			}
		}
	}

	finalizeLongConn(&res, start, rtts)
	return res
}

func classifyDisconnect(res *types.LongConnResult, err error) {
	msg := strings.ToLower(err.Error())
	res.DisconnectReason = err.Error()
	var netErr net.Error
	switch {
	case errors.As(err, &netErr) && netErr.Timeout(), strings.Contains(msg, "deadline exceeded"), strings.Contains(msg, "timeout"):
		res.HangCount++
	case strings.Contains(msg, "reset by peer"), strings.Contains(msg, "broken pipe"), strings.Contains(msg, "rst"):
		res.RSTCount++
	default:
		res.DropCount++
	}
}

func finalizeLongConn(res *types.LongConnResult, start time.Time, rtts []int64) {
	held := time.Since(start).Seconds()
	if res.PlannedSec > 0 && held > float64(res.PlannedSec) {
		held = float64(res.PlannedSec)
	}
	res.HeldSec = round2(held)
	if res.PlannedSec > 0 {
		ratio := held / float64(res.PlannedSec)
		if ratio > 1.0 {
			ratio = 1.0
		}
		if res.DropCount == 0 && res.RSTCount == 0 && res.HangCount == 0 && res.HeartbeatsAcked > 0 {
			if !res.IdleTested || res.IdleSurvived {
				ratio = 1.0
			}
		}
		res.HoldRatio = round2(ratio)
	}
	if len(rtts) > 0 {
		var sum, maxVal int64
		for _, v := range rtts {
			sum += v
			if v > maxVal {
				maxVal = v
			}
		}
		res.AvgHeartbeatMs = sum / int64(len(rtts))
		res.MaxHeartbeatMs = maxVal
		res.JitterMs = computeJitter(rtts)
	}
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}
