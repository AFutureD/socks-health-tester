package probe

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	C "github.com/metacubex/mihomo/constant"
)

// DialTCP opens a TCP stream through a mihomo proxy to host:port.
func DialTCP(ctx context.Context, proxy C.Proxy, host string, port uint16) (net.Conn, error) {
	md := buildMetadata(C.TCP, host, port)
	return proxy.DialContext(ctx, md)
}

// DialPacket opens a UDP packet connection through a mihomo proxy.
func DialPacket(ctx context.Context, proxy C.Proxy, host string, port uint16) (C.PacketConn, error) {
	md := buildMetadata(C.UDP, host, port)
	return proxy.ListenPacketContext(ctx, md)
}

func buildMetadata(network C.NetWork, host string, port uint16) *C.Metadata {
	cleanHost := strings.Trim(strings.TrimSpace(host), "[]")
	md := &C.Metadata{
		NetWork: network,
		DstPort: port,
	}
	if ip, err := netip.ParseAddr(cleanHost); err == nil {
		md.DstIP = ip.Unmap()
	} else {
		md.Host = cleanHost
	}
	return md
}

// NewHTTPClient builds an http.Client whose TCP connections are dialed directly through the mihomo proxy.
func NewHTTPClient(proxy C.Proxy, timeout time.Duration, disableKeepAlives bool) *http.Client {
	transport := &http.Transport{
		DisableKeepAlives:     disableKeepAlives,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		ExpectContinueTimeout: 2 * time.Second,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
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
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// TimedProbeOutput holds granular timing and TLS state for a single HTTP(S) probe.
type TimedProbeOutput struct {
	ProxyDialMs    int64
	TLSHandshakeMs int64
	TTFBMs         int64
	TotalMs        int64
	HTTPStatus     int
	TLSState       *tls.ConnectionState
	Error          error
}

// TimedHTTPProbe performs a fresh end-to-end TCP -> (TLS) -> HTTP request directly over mihomo
// so proxy dial latency, TLS handshake latency, and TTFB are measured cleanly without pooling distortion.
func TimedHTTPProbe(ctx context.Context, proxy C.Proxy, rawURL string) TimedProbeOutput {
	var out TimedProbeOutput
	u, err := url.Parse(rawURL)
	if err != nil {
		out.Error = fmt.Errorf("目标 URL 无效: %w", err)
		return out
	}

	isHTTPS := strings.EqualFold(u.Scheme, "https")
	host := u.Hostname()
	port := uint16(80)
	if isHTTPS {
		port = 443
	}
	if u.Port() != "" {
		if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 && p <= 65535 {
			port = uint16(p)
		}
	}

	t0 := time.Now()
	rawConn, err := DialTCP(ctx, proxy, host, port)
	if err != nil {
		out.TotalMs = time.Since(t0).Milliseconds()
		out.Error = fmt.Errorf("代理建连失败: %w", err)
		return out
	}
	tDial := time.Now()
	out.ProxyDialMs = tDial.Sub(t0).Milliseconds()
	defer rawConn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = rawConn.SetDeadline(deadline)
	}

	var conn net.Conn = rawConn
	if isHTTPS {
		tlsConn := tls.Client(rawConn, &tls.Config{
			ServerName: host,
			MinVersion: tls.VersionTLS12,
			NextProtos: []string{"http/1.1"},
		})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			out.TLSHandshakeMs = time.Since(tDial).Milliseconds()
			out.TotalMs = time.Since(t0).Milliseconds()
			out.Error = fmt.Errorf("TLS 握手失败: %w", err)
			return out
		}
		tTLS := time.Now()
		out.TLSHandshakeMs = tTLS.Sub(tDial).Milliseconds()
		st := tlsConn.ConnectionState()
		out.TLSState = &st
		conn = tlsConn
	}

	tReq := time.Now()
	reqPath := u.RequestURI()
	if reqPath == "" {
		reqPath = "/"
	}
	reqLine := fmt.Sprintf(
		"GET %s HTTP/1.1\r\nHost: %s\r\nUser-Agent: ProxyPulse-HealthTester/1.0\r\nAccept: */*\r\nConnection: close\r\n\r\n",
		reqPath, u.Host,
	)
	if _, err := io.WriteString(conn, reqLine); err != nil {
		out.TotalMs = time.Since(t0).Milliseconds()
		out.Error = fmt.Errorf("发送 HTTP 请求失败: %w", err)
		return out
	}

	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		out.TotalMs = time.Since(t0).Milliseconds()
		out.Error = fmt.Errorf("读取响应首字节失败: %w", err)
		return out
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	tDone := time.Now()
	out.TTFBMs = tDone.Sub(tReq).Milliseconds()
	out.TotalMs = tDone.Sub(t0).Milliseconds()
	out.HTTPStatus = resp.StatusCode
	return out
}

func tlsVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS10:
		return "TLS 1.0"
	case tls.VersionTLS11:
		return "TLS 1.1"
	case tls.VersionTLS12:
		return "TLS 1.2"
	case tls.VersionTLS13:
		return "TLS 1.3"
	default:
		return fmt.Sprintf("0x%04x", v)
	}
}
