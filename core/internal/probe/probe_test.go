package probe

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/proxypulse/healthcore/internal/config"
	"github.com/proxypulse/healthcore/internal/types"
)

// startMockSocks5 starts a minimal RFC 1928 SOCKS5 TCP CONNECT proxy on localhost for deterministic tests.
func startMockSocks5(t *testing.T) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock socks5: %v", err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go handleMockSocks5Conn(c)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() { _ = ln.Close() }
}

func handleMockSocks5Conn(c net.Conn) {
	defer c.Close()
	var hdr [2]byte
	if _, err := io.ReadFull(c, hdr[:]); err != nil || hdr[0] != 0x05 {
		return
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return
	}
	// No auth required
	_, _ = c.Write([]byte{0x05, 0x00})

	var reqHdr [4]byte
	if _, err := io.ReadFull(c, reqHdr[:]); err != nil || reqHdr[1] != 0x01 {
		return
	}

	var host string
	switch reqHdr[3] {
	case 0x01: // IPv4
		var ip [4]byte
		if _, err := io.ReadFull(c, ip[:]); err != nil {
			return
		}
		host = net.IP(ip[:]).String()
	case 0x03: // Domain
		var l [1]byte
		if _, err := io.ReadFull(c, l[:]); err != nil {
			return
		}
		dom := make([]byte, l[0])
		if _, err := io.ReadFull(c, dom); err != nil {
			return
		}
		host = string(dom)
	default:
		return
	}

	var portBuf [2]byte
	if _, err := io.ReadFull(c, portBuf[:]); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(portBuf[:])

	remote, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, port), 3*time.Second)
	if err != nil {
		_, _ = c.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer remote.Close()
	_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})

	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(remote, c); done <- struct{}{} }()
	go func() { _, _ = io.Copy(c, remote); done <- struct{}{} }()
	<-done
}

func TestMihomoSocks5ConnectivityBurstAndKeepAlive(t *testing.T) {
	// Target HTTP 204 test server
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()

	socksPort, stopSocks := startMockSocks5(t)
	defer stopSocks()

	proxy, err := config.BuildProxy(map[string]any{
		"name":   "Local-SOCKS5",
		"type":   "socks5",
		"server": "127.0.0.1",
		"port":   socksPort,
	})
	if err != nil {
		t.Fatalf("BuildProxy socks5: %v", err)
	}
	defer proxy.Close()

	cfg := types.ProbeConfig{
		Mode:                types.ProbeModeQuick,
		Rounds:              3,
		BurstConcurrency:    5,
		LongConnDurationSec: 2,
		LongConnIntervalSec: 1,
		TimeoutMs:           4000,
		TargetURL:           ts.URL + "/generate_204",
	}

	ctx := context.Background()
	connRes, _ := RunConnectivity(ctx, proxy, cfg)
	if connRes.Successes != 3 || connRes.SuccessRate != 1.0 {
		t.Fatalf("expected 3/3 connectivity successes, got %+v", connRes)
	}

	burst := RunBurst(ctx, proxy, cfg)
	if burst.Succeeded != 5 || burst.Failed != 0 {
		t.Fatalf("expected 5/5 burst successes, got %+v", burst)
	}

	lc := runPinnedTLSKeepAlive(ctx, proxy, cfg.TargetURL, 2, 700*time.Millisecond, 3*time.Second)
	if !lc.Tested || lc.HeartbeatsAcked < 2 || lc.DropCount > 0 {
		t.Fatalf("expected clean keep-alive heartbeats, got %+v", lc)
	}
}

func TestRealtimeUplinkHealthyAndStalledTiers(t *testing.T) {
	// Healthy mock upload sink
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	// Tier-2 stalled mock sink (512KB passes, larger sustained upload fails with 504)
	stallSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		if n > 200*1024 {
			w.WriteHeader(http.StatusGatewayTimeout)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer stallSrv.Close()

	socksPort, stopSocks := startMockSocks5(t)
	defer stopSocks()

	proxy, err := config.BuildProxy(map[string]any{
		"name":   "Local-SOCKS5-Up",
		"type":   "socks5",
		"server": "127.0.0.1",
		"port":   socksPort,
	})
	if err != nil {
		t.Fatalf("BuildProxy socks5: %v", err)
	}
	defer proxy.Close()

	// Save & restore package defaults
	origTargets := defaultUplinkTargets
	origSmall := defaultUplinkSmallBytes
	origSust := defaultUplinkSustainedBytes
	defer func() {
		defaultUplinkTargets = origTargets
		defaultUplinkSmallBytes = origSmall
		defaultUplinkSustainedBytes = origSust
	}()

	defaultUplinkSmallBytes = 128 * 1024
	defaultUplinkSustainedBytes = 384 * 1024

	// 1. Healthy upload path
	defaultUplinkTargets = []uplinkEndpoint{{Name: "MockOK", URL: okSrv.URL}}
	resOK := probeUplinkAndBufferbloat(context.Background(), proxy, false, 0, 4*time.Second)
	if !resOK.SmallOK || !resOK.SustainedOK || resOK.Stalled || resOK.SustainedMbps <= 0 {
		t.Fatalf("expected healthy tiered uplink, got %+v", resOK)
	}

	// 2. Stalled sustained tier path
	defaultUplinkTargets = []uplinkEndpoint{{Name: "MockStall", URL: stallSrv.URL}}
	resStall := probeUplinkAndBufferbloat(context.Background(), proxy, false, 0, 4*time.Second)
	if !resStall.SmallOK || resStall.SustainedOK || !resStall.Stalled {
		t.Fatalf("expected SmallOK=true & SustainedOK=false & Stalled=true, got %+v", resStall)
	}
}

func TestCheckGeminiResponse(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		body      string
		reachable bool
		blocked   bool
	}{
		{
			name:      "dummy key invalid (supported region)",
			status:    400,
			body:      `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT","details":[{"reason":"API_KEY_INVALID"}]}}`,
			reachable: true,
			blocked:   false,
		},
		{
			name:      "keyless 403 permission denied on service (supported region)",
			status:    403,
			body:      `{"error":{"code":403,"message":"Permission denied on the service.","status":"PERMISSION_DENIED","details":[{"reason":"ACCESS_DENIED"}]}}`,
			reachable: true,
			blocked:   false,
		},
		{
			name:      "region blocked 400",
			status:    400,
			body:      `{"error":{"code":400,"message":"User location is not supported for the API use.","status":"FAILED_PRECONDITION"}}`,
			reachable: false,
			blocked:   true,
		},
		{
			name:      "generic WAF 403",
			status:    403,
			body:      `<html>Forbidden by WAF</html>`,
			reachable: false,
			blocked:   true,
		},
	}

	for _, tc := range cases {
		r, b, note := checkGeminiResponse(tc.status, nil, tc.body)
		if r != tc.reachable || b != tc.blocked {
			t.Errorf("%s: got reachable=%v blocked=%v note=%q; want reachable=%v blocked=%v",
				tc.name, r, b, note, tc.reachable, tc.blocked)
		}
	}
}

func TestProbeTargetServicesBoundedConcurrencyAndRetry(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var flakyHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)

		time.Sleep(40 * time.Millisecond)
		if r.URL.Path == "/flaky" && flakyHits.Add(1) == 1 {
			// Simulate abrupt TCP EOF on first attempt; retry should succeed.
			hj, ok := w.(http.Hijacker)
			if ok {
				conn, _, err := hj.Hijack()
				if err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	targets := make([]serviceTarget, 6)
	for i := range targets {
		path := fmt.Sprintf("/svc-%d", i)
		if i == 0 {
			path = "/flaky"
		}
		targets[i] = serviceTarget{
			Name:     fmt.Sprintf("Svc%d", i),
			Category: "dev",
			URL:      srv.URL + path,
			Check: func(status int, _ http.Header, _ string) (bool, bool, string) {
				return status == 200, false, "ok"
			},
		}
	}

	client := &http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	res := probeTargetServicesList(context.Background(), client, targets, 3)
	if len(res) != 6 {
		t.Fatalf("expected 6 results, got %d", len(res))
	}
	if maxInFlight.Load() > 3 {
		t.Fatalf("expected max concurrency <= 3, observed %d", maxInFlight.Load())
	}
	for _, sc := range res {
		if !sc.Reachable || sc.Blocked {
			t.Fatalf("expected service %s to succeed after retry, got %+v", sc.Name, sc)
		}
	}
	if flakyHits.Load() != 2 {
		t.Fatalf("expected /flaky to be hit twice (1 fail + 1 retry), got %d", flakyHits.Load())
	}
}

func TestProbeMTUPayloadBidirectionalAndUplinkBlackhole(t *testing.T) {
	downPayload := make([]byte, 32768)
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/down" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(downPayload)
			return
		}
		if r.URL.Path == "/small" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	blackholeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/up" {
			hj, ok := w.(http.Hijacker)
			if ok {
				conn, _, err := hj.Hijack()
				if err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer blackholeSrv.Close()

	socksPort, stopSocks := startMockSocks5(t)
	defer stopSocks()
	proxy, err := config.BuildProxy(map[string]any{
		"name":   "Local-SOCKS5-MTU",
		"type":   "socks5",
		"server": "127.0.0.1",
		"port":   socksPort,
	})
	if err != nil {
		t.Fatalf("BuildProxy: %v", err)
	}
	defer proxy.Close()

	origDown := defaultMTUDownlinkURLs
	origUp := defaultMTUUplinkURLs
	origSmall := defaultMTUSmallProbeURL
	defer func() {
		defaultMTUDownlinkURLs = origDown
		defaultMTUUplinkURLs = origUp
		defaultMTUSmallProbeURL = origSmall
	}()

	defaultMTUDownlinkURLs = []string{okSrv.URL + "/down"}
	defaultMTUSmallProbeURL = okSrv.URL + "/small"

	// 1. Bidirectional healthy
	defaultMTUUplinkURLs = []string{okSrv.URL + "/up"}
	resOK := probeMTUPayload(context.Background(), proxy, 3*time.Second)
	if !resOK.OK || !resOK.UplinkTested || !resOK.UplinkOK || resOK.UplinkBlackhole {
		t.Fatalf("expected bidirectional MTU OK, got %+v", resOK)
	}

	// 2. Downlink OK + small packet OK + large uplink EOF -> UplinkBlackhole
	defaultMTUUplinkURLs = []string{blackholeSrv.URL + "/up"}
	resBH := probeMTUPayload(context.Background(), proxy, 3*time.Second)
	if resBH.OK || !resBH.UplinkTested || resBH.UplinkOK || !resBH.UplinkBlackhole {
		t.Fatalf("expected UplinkBlackhole=true and OK=false, got %+v", resBH)
	}
}
