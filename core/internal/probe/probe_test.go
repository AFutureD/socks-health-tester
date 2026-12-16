package probe

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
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
