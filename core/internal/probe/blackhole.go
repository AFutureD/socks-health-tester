package probe

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	C "github.com/metacubex/mihomo/constant"
	"github.com/proxypulse/healthcore/internal/config"
	"github.com/proxypulse/healthcore/internal/types"
)

// RunStallAndBlackhole specifically diagnoses "link hangs forever -> retry opens instantly" issues:
// 1. Cold-Domain First-Hit vs Immediate Second-Hit asymmetry (remote DNS/route cold stall)
// 2. Zombie Session Pool Reuse after silent idle gap (crossing AnyTLS/NAT idle boundaries on an isolated proxy instance)
// 3. Burst Tail-Spike Ratio (BurstMax / P50) & total blackhole/retry-recovered counts.
func RunStallAndBlackhole(
	ctx context.Context,
	mapping map[string]any,
	sharedProxy C.Proxy,
	cfg types.ProbeConfig,
	conn types.ConnectivityResult,
) types.StallBlackholeResult {
	res := types.StallBlackholeResult{
		Tested: true,
	}

	// Compute concurrent burst tail-spike ratio (e.g. P50=230ms vs BurstMax=4541ms -> 19.7x)
	if conn.P50Ms > 0 && conn.Burst.Tested && conn.Burst.MaxMs > 0 {
		res.BurstSpikeRatio = math.Round((float64(conn.Burst.MaxMs)/float64(conn.P50Ms))*10) / 10
	}
	// Count baseline blackhole events (>=3000ms or timeout/error)
	for _, s := range conn.Samples {
		if !s.OK || s.TotalMs >= 3000 {
			res.BlackholeEvents++
		}
	}
	if conn.Burst.Tested {
		res.BlackholeEvents += conn.Burst.Failed
		if conn.Burst.MaxMs >= 3000 {
			res.BlackholeEvents++
		}
	}

	timeout := time.Duration(cfg.TimeoutMs) * time.Millisecond
	if timeout > 6*time.Second {
		timeout = 6 * time.Second
	}

	var wg sync.WaitGroup

	// A. Cold-Domain First-Hit vs Second-Hit probe
	wg.Add(1)
	go func() {
		defer wg.Done()
		runColdDomainProbe(ctx, sharedProxy, timeout, &res)
	}()

	// B. Isolated Zombie Session Pool Reuse probe (only when long-conn / idle probing is enabled)
	poolIdleSec := 0
	if cfg.Mode == types.ProbeModeLongConn {
		poolIdleSec = 32 // Explicitly crosses AnyTLS default 30s idle-session-timeout boundary!
	} else if cfg.LongConnDurationSec >= 10 {
		poolIdleSec = 12 // Runs concurrently alongside LongConnection so adds ~0 extra wall time
	}

	if poolIdleSec > 0 && mapping != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runZombiePoolReuseProbe(ctx, mapping, poolIdleSec, timeout, &res)
		}()
	}

	wg.Wait()

	res.BlackholeEvents += res.PoolReuseStalls + res.PoolReuseFailures + res.ColdStalls
	res.RetryRecoveredTotal = res.PoolRetryRecovered + res.ColdRetryRecovered
	return res
}

func runColdDomainProbe(ctx context.Context, proxy C.Proxy, timeout time.Duration, dst *types.StallBlackholeResult) {
	// Diverse cold public domains rarely hot-cached on proxy exit DNS
	targets := []struct {
		domain string
		url    string
	}{
		{"registry.npmjs.org", "https://registry.npmjs.org/-/ping"},
		{"pypi.org", "https://pypi.org/robots.txt"},
		{"news.ycombinator.com", "https://news.ycombinator.com/robots.txt"},
		{"cdn.jsdelivr.net", "https://cdn.jsdelivr.net/robots.txt"},
	}

	dst.ColdDomainTested = true
	dst.ColdAttempts = len(targets)
	samples := make([]types.ColdDomainSample, len(targets))

	var sumFirst, sumSecond int64
	var okFirst, okSecond int64

	for i, t := range targets {
		if ctx.Err() != nil {
			break
		}
		s := types.ColdDomainSample{Domain: t.domain}

		// Hit #1 (cold DNS / cold route)
		c1, cancel1 := context.WithTimeout(ctx, timeout)
		out1 := TimedHTTPProbe(c1, proxy, t.url)
		cancel1()
		s.FirstMs = out1.TotalMs
		s.FirstOK = out1.Error == nil && out1.HTTPStatus >= 200 && out1.HTTPStatus < 500
		if out1.Error != nil {
			s.Error = out1.Error.Error()
		}

		// Hit #2 (immediate retry — tests warm cache / fresh stream recovery)
		c2, cancel2 := context.WithTimeout(ctx, timeout)
		out2 := TimedHTTPProbe(c2, proxy, t.url)
		cancel2()
		s.SecondMs = out2.TotalMs
		s.SecondOK = out2.Error == nil && out2.HTTPStatus >= 200 && out2.HTTPStatus < 500

		if s.FirstOK {
			sumFirst += s.FirstMs
			okFirst++
		}
		if s.SecondOK {
			sumSecond += s.SecondMs
			okSecond++
		}

		// Detect "first hit hung/failed -> immediate retry opened fast"
		firstStalled := !s.FirstOK || s.FirstMs >= 2200
		if firstStalled {
			dst.ColdStalls++
			if s.SecondOK && s.SecondMs <= 900 && (!s.FirstOK || float64(s.FirstMs) >= float64(s.SecondMs)*2.5) {
				s.StalledThenFast = true
				dst.ColdRetryRecovered++
			}
		}
		samples[i] = s
	}

	dst.ColdSamples = samples
	if okFirst > 0 {
		dst.ColdFirstAvgMs = sumFirst / okFirst
	}
	if okSecond > 0 {
		dst.ColdSecondAvgMs = sumSecond / okSecond
	}
}

// runZombiePoolReuseProbe creates a dedicated isolated mihomo C.Proxy instance, warms up its
// internal session pool (e.g. AnyTLS idle session pool), leaves it 100% silent for idleSec,
// and then fires fresh requests reusing the pooled sessions, retrying any stall immediately
// to detect "hangs forever on stale pooled session -> retry opens instantly".
func runZombiePoolReuseProbe(
	ctx context.Context,
	mapping map[string]any,
	idleSec int,
	timeout time.Duration,
	dst *types.StallBlackholeResult,
) {
	isolatedProxy, err := config.BuildProxy(mapping)
	if err != nil {
		return
	}
	defer isolatedProxy.Close()

	dst.PoolReuseTested = true
	dst.PoolIdleSec = idleSec

	// Phase 1: Warm up the proxy's internal session pool with 3 parallel requests
	var warmWG sync.WaitGroup
	warmURLs := []string{
		"https://www.gstatic.com/generate_204",
		"https://api.github.com/zen",
		"https://github.com/robots.txt",
	}
	for _, u := range warmURLs {
		warmWG.Add(1)
		go func(target string) {
			defer warmWG.Done()
			wCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			_ = TimedHTTPProbe(wCtx, isolatedProxy, target)
		}(u)
	}
	warmWG.Wait()

	// Phase 2: Complete silence — allow NAT / intermediate firewall / AnyTLS idle pool to age
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Duration(idleSec) * time.Second):
	}

	// Phase 3: Reuse the aged session pool with 4 new requests; immediately retry any stall/failure
	reuseTargets := []probeOrigin{
		{Name: "GitHub API", URL: "https://api.github.com/zen", AcceptCodes: func(c int) bool { return c == 200 || c == 403 || c == 401 }},
		{Name: "GitHub Web", URL: "https://github.com/robots.txt", AcceptCodes: func(c int) bool { return c >= 200 && c < 400 }},
		{Name: "Google Edge", URL: "https://www.gstatic.com/generate_204", AcceptCodes: func(c int) bool { return c == 204 || c == 200 }},
		{Name: "OpenAI API", URL: "https://api.openai.com/v1/models", AcceptCodes: func(c int) bool { return c == 200 || c == 401 }},
	}

	dst.PoolReuseAttempts = len(reuseTargets)
	var mu sync.Mutex
	var reuseWG sync.WaitGroup

	for _, orig := range reuseTargets {
		reuseWG.Add(1)
		go func(o probeOrigin) {
			defer reuseWG.Done()
			rCtx, cancel := context.WithTimeout(ctx, timeout)
			out := TimedHTTPProbe(rCtx, isolatedProxy, o.URL)
			cancel()

			ok := out.Error == nil && o.AcceptCodes(out.HTTPStatus)
			stalled := ok && out.TotalMs >= 2500

			mu.Lock()
			if out.TotalMs > dst.PoolReuseMaxMs {
				dst.PoolReuseMaxMs = out.TotalMs
			}
			if !ok {
				dst.PoolReuseFailures++
				if out.Error != nil && len(dst.PoolErrors) < 4 {
					dst.PoolErrors = append(dst.PoolErrors, fmt.Sprintf("%s: %v", o.Name, out.Error))
				}
			} else if stalled {
				dst.PoolReuseStalls++
			}
			mu.Unlock()

			// Immediate retry if first attempt over aged pool failed or stalled >= 2.5s
			if (!ok || stalled) && ctx.Err() == nil {
				retryCtx, retryCancel := context.WithTimeout(ctx, timeout)
				retryOut := TimedHTTPProbe(retryCtx, isolatedProxy, o.URL)
				retryCancel()
				if retryOut.Error == nil && o.AcceptCodes(retryOut.HTTPStatus) && retryOut.TotalMs <= 1000 {
					mu.Lock()
					dst.PoolRetryRecovered++
					mu.Unlock()
				}
			}
		}(orig)
	}
	reuseWG.Wait()
}
