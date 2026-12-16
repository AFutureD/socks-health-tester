package probe

import (
	"context"
	"crypto/tls"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	C "github.com/metacubex/mihomo/constant"
	"github.com/proxypulse/healthcore/internal/types"
)

type probeOrigin struct {
	Name        string
	URL         string
	AcceptCodes func(code int) bool
}

const defaultTargetURL = "https://www.gstatic.com/generate_204"

func buildProbeOrigins(targetURL string) []probeOrigin {
	// If caller supplied a custom target URL (e.g. unit test localhost or custom endpoint), probe only that URL.
	if targetURL != "" && targetURL != defaultTargetURL {
		return []probeOrigin{
			{
				Name:        "自定义目标",
				URL:         targetURL,
				AcceptCodes: func(c int) bool { return c >= 200 && c < 400 },
			},
		}
	}
	// Multi-origin matrix simulating real dev + AI workloads (catches GitHub/AI TLS timeouts missed by gstatic alone)
	return []probeOrigin{
		{
			Name:        "Google Edge",
			URL:         "https://www.gstatic.com/generate_204",
			AcceptCodes: func(c int) bool { return c == 204 || c == 200 },
		},
		{
			Name:        "GitHub API",
			URL:         "https://api.github.com/zen",
			AcceptCodes: func(c int) bool { return c == 200 || c == 403 || c == 401 },
		},
		{
			Name:        "GitHub Web",
			URL:         "https://github.com/robots.txt",
			AcceptCodes: func(c int) bool { return c >= 200 && c < 400 },
		},
		{
			Name:        "OpenAI API",
			URL:         "https://api.openai.com/v1/models",
			AcceptCodes: func(c int) bool { return c == 200 || c == 401 },
		},
		{
			Name:        "Claude API",
			URL:         "https://api.anthropic.com/v1/messages",
			AcceptCodes: func(c int) bool { return c == 200 || c == 400 || c == 401 || c == 405 },
		},
	}
}

// RunConnectivity executes Dimension 1: multi-origin fresh end-to-end TLS + HTTP handshake probes
// (computing P50/P95/P99, jitter, dial/TLS/TTFB breakdown, per-origin TLS reliability) and captures TLS integrity.
func RunConnectivity(ctx context.Context, proxy C.Proxy, cfg types.ProbeConfig) (types.ConnectivityResult, types.TLSIntegrityResult) {
	rounds := cfg.Rounds
	if rounds <= 0 {
		rounds = 10
	}
	timeout := time.Duration(cfg.TimeoutMs) * time.Millisecond
	origins := buildProbeOrigins(cfg.TargetURL)

	res := types.ConnectivityResult{
		Attempts: rounds,
		Samples:  make([]types.LatencySample, 0, rounds),
	}
	tlsRes := types.TLSIntegrityResult{
		Tested: strings.HasPrefix(strings.ToLower(origins[0].URL), "https://"),
	}

	type originAccum struct {
		origin    probeOrigin
		attempts  int
		successes int
		totals    []int64
		sumTLS    int64
		lastErr   string
	}
	accumMap := make([]*originAccum, len(origins))
	for i, o := range origins {
		accumMap[i] = &originAccum{origin: o}
	}

	var totals []int64
	var sumDial, sumTLS, sumTTFB, sumTotal int64

	for i := 1; i <= rounds; i++ {
		if ctx.Err() != nil {
			break
		}
		oIdx := (i - 1) % len(origins)
		orig := origins[oIdx]
		acc := accumMap[oIdx]
		acc.attempts++

		rCtx, cancel := context.WithTimeout(ctx, timeout)
		out := TimedHTTPProbe(rCtx, proxy, orig.URL)
		cancel()

		sample := types.LatencySample{
			Round:          i,
			Origin:         orig.Name,
			ProxyDialMs:    out.ProxyDialMs,
			TLSHandshakeMs: out.TLSHandshakeMs,
			TTFBMs:         out.TTFBMs,
			TotalMs:        out.TotalMs,
			HTTPStatus:     out.HTTPStatus,
		}
		if out.Error != nil {
			sample.OK = false
			sample.Error = out.Error.Error()
			acc.lastErr = sample.Error
			res.Failures++
			lowerErr := strings.ToLower(sample.Error)
			if strings.Contains(lowerErr, "tls") || strings.Contains(lowerErr, "bad record mac") || strings.Contains(lowerErr, "handshake") {
				res.TLSErrorCount++
			}
			if strings.Contains(lowerErr, "timeout") || strings.Contains(lowerErr, "deadline exceeded") {
				res.TimeoutCount++
			}
			if tlsRes.Tested && !tlsRes.OK && tlsRes.Error == "" && strings.Contains(lowerErr, "tls") {
				tlsRes.Error = out.Error.Error()
				if strings.Contains(lowerErr, "x509") || strings.Contains(lowerErr, "certificate") {
					tlsRes.MITMSuspected = true
				}
			}
		} else if orig.AcceptCodes(out.HTTPStatus) {
			sample.OK = true
			res.Successes++
			acc.successes++
			acc.totals = append(acc.totals, out.TotalMs)
			acc.sumTLS += out.TLSHandshakeMs

			totals = append(totals, out.TotalMs)
			sumDial += out.ProxyDialMs
			sumTLS += out.TLSHandshakeMs
			sumTTFB += out.TTFBMs
			sumTotal += out.TotalMs

			if out.TLSState != nil && !tlsRes.OK {
				populateTLSIntegrity(&tlsRes, out.TLSState)
			}
		} else {
			sample.OK = false
			sample.Error = "非预期 HTTP 状态码"
			acc.lastErr = sample.Error
			res.Failures++
		}

		res.Samples = append(res.Samples, sample)

		// Short spacing between rounds so jitter reflects real network variance
		if i < rounds && ctx.Err() == nil {
			select {
			case <-ctx.Done():
			case <-time.After(120 * time.Millisecond):
			}
		}
	}

	res.Attempts = len(res.Samples)
	if res.Attempts > 0 {
		res.SuccessRate = float64(res.Successes) / float64(res.Attempts)
	}

	// Build per-origin telemetry summary
	for _, acc := range accumMap {
		if acc.attempts == 0 {
			continue
		}
		st := types.OriginStat{
			Name:        acc.origin.Name,
			URL:         acc.origin.URL,
			Attempts:    acc.attempts,
			Successes:   acc.successes,
			SuccessRate: float64(acc.successes) / float64(acc.attempts),
			LastError:   acc.lastErr,
		}
		if len(acc.totals) > 0 {
			sorted := make([]int64, len(acc.totals))
			copy(sorted, acc.totals)
			sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
			st.P95Ms = percentile(sorted, 0.95)
			st.AvgTLSMs = acc.sumTLS / int64(len(acc.totals))
		}
		res.OriginStats = append(res.OriginStats, st)
	}

	if len(totals) > 0 {
		sorted := make([]int64, len(totals))
		copy(sorted, totals)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })

		res.MinMs = sorted[0]
		res.MaxMs = sorted[len(sorted)-1]
		res.AvgMs = sumTotal / int64(len(totals))
		res.P50Ms = percentile(sorted, 0.50)
		res.P95Ms = percentile(sorted, 0.95)
		res.P99Ms = percentile(sorted, 0.99)
		// Compute true within-origin jitter so different geographic origins don't inflate baseline delta
		var withinDiffs float64
		var withinPairs int
		for _, acc := range accumMap {
			for k := 1; k < len(acc.totals); k++ {
				withinDiffs += math.Abs(float64(acc.totals[k] - acc.totals[k-1]))
				withinPairs++
			}
		}
		if withinPairs > 0 {
			res.JitterMs = int64(math.Round(withinDiffs / float64(withinPairs)))
		} else {
			res.JitterMs = computeJitter(totals)
		}
		res.AvgProxyDialMs = sumDial / int64(len(totals))
		res.AvgTLSHandshakeMs = sumTLS / int64(len(totals))
		res.AvgTTFBMs = sumTTFB / int64(len(totals))
	}

	return res, tlsRes
}

// RunBurst launches N concurrent lightweight HTTPS TLS handshakes across mixed real upstreams
// simultaneously over the same proxy to expose AnyTLS/SS mux stalls, socket exhaustion, and TLS handshake timeouts.
func RunBurst(ctx context.Context, proxy C.Proxy, cfg types.ProbeConfig) types.BurstResult {
	n := cfg.BurstConcurrency
	if n <= 0 {
		return types.BurstResult{Tested: false}
	}
	timeout := time.Duration(cfg.TimeoutMs) * time.Millisecond
	origins := buildProbeOrigins(cfg.TargetURL)

	res := types.BurstResult{
		Tested:      true,
		Concurrency: n,
	}

	var mu sync.Mutex
	var wg sync.WaitGroup
	var sumMs int64
	errSet := make(map[string]struct{})

	for i := 0; i < n; i++ {
		orig := origins[i%len(origins)]
		wg.Add(1)
		go func(o probeOrigin) {
			defer wg.Done()
			rCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()

			out := TimedHTTPProbe(rCtx, proxy, o.URL)
			mu.Lock()
			defer mu.Unlock()
			if out.Error == nil && o.AcceptCodes(out.HTTPStatus) {
				res.Succeeded++
				sumMs += out.TotalMs
				if out.TotalMs > res.MaxMs {
					res.MaxMs = out.TotalMs
				}
			} else {
				res.Failed++
				msg := o.Name + ": 请求失败"
				if out.Error != nil {
					msg = o.Name + ": " + out.Error.Error()
				}
				if _, exists := errSet[msg]; !exists && len(res.Errors) < 5 {
					errSet[msg] = struct{}{}
					res.Errors = append(res.Errors, msg)
				}
			}
		}(orig)
	}

	wg.Wait()
	if res.Succeeded > 0 {
		res.AvgMs = sumMs / int64(res.Succeeded)
	}
	return res
}

func populateTLSIntegrity(dst *types.TLSIntegrityResult, st *tls.ConnectionState) {
	dst.Tested = true
	dst.OK = st.HandshakeComplete
	dst.TLSVersion = tlsVersionName(st.Version)
	dst.CipherSuite = tls.CipherSuiteName(st.CipherSuite)
	if len(st.PeerCertificates) > 0 {
		leaf := st.PeerCertificates[0]
		dst.Subject = leaf.Subject.CommonName
		dst.Issuer = leaf.Issuer.CommonName
		if dst.Issuer == "" && len(leaf.Issuer.Organization) > 0 {
			dst.Issuer = leaf.Issuer.Organization[0]
		}
		if leaf.Subject.CommonName != "" && leaf.Subject.CommonName == leaf.Issuer.CommonName {
			dst.MITMSuspected = true
		}
		lowerIssuer := strings.ToLower(dst.Issuer)
		for _, bad := range []string{"mitm", "fiddler", "charles", "burp", "localhost"} {
			if strings.Contains(lowerIssuer, bad) {
				dst.MITMSuspected = true
				break
			}
		}
	}
}

func percentile(sorted []int64, p float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := p * float64(len(sorted)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	frac := idx - float64(lo)
	return int64(math.Round(float64(sorted[lo])*(1-frac) + float64(sorted[hi])*frac))
}

// computeJitter computes RFC 3550-style mean absolute delta between consecutive samples.
func computeJitter(samples []int64) int64 {
	if len(samples) < 2 {
		return 0
	}
	var sumDiff float64
	for i := 1; i < len(samples); i++ {
		sumDiff += math.Abs(float64(samples[i] - samples[i-1]))
	}
	return int64(math.Round(sumDiff / float64(len(samples)-1)))
}
