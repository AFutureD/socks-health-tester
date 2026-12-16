package netenv

import (
	"net"
	"net/netip"
	"sort"
	"strings"

	"github.com/metacubex/mihomo/component/dialer"
	"github.com/metacubex/mihomo/component/iface"
	"github.com/metacubex/mihomo/component/resolver"
	"github.com/metacubex/mihomo/dns"
)

// EnvInfo summarizes the detected host uplink configuration used by mihomo.
type EnvInfo struct {
	PhysicalInterface string `json:"physicalInterface"`
	DetectedTun       string `json:"detectedTun,omitempty"`
	BypassingTun      bool   `json:"bypassingTun"`
}

// Init configures mihomo's default outbound interface and direct DNS resolver
// so proxy probes bypass any active host TUN / Fake-IP (198.18.0.0/15) VPN.
func Init() EnvInfo {
	phys, tunName := detectInterfaces()
	info := EnvInfo{
		PhysicalInterface: phys,
		DetectedTun:       tunName,
		BypassingTun:      phys != "" && tunName != "",
	}

	if phys != "" {
		iface.FlushCache()
		dialer.DefaultInterface.Store(phys)
	}

	// Build a direct mihomo DNS resolver that uses IP-based upstreams dialed via dialer.DefaultInterface,
	// avoiding OS DNS Fake-IP (198.18.0.0/15) hijacking when a host TUN proxy is active.
	mainNS := []dns.NameServer{
		{Net: "udp", Addr: "223.5.5.5:53"},
		{Net: "udp", Addr: "119.29.29.29:53"},
		{Net: "udp", Addr: "1.1.1.1:53"},
	}
	fallbackNS := []dns.NameServer{
		{Net: "tcp", Addr: "223.5.5.5:53"},
		{Net: "tcp", Addr: "8.8.8.8:53"},
	}

	r := dns.NewResolver(dns.Config{
		Main:        mainNS,
		Default:     mainNS,
		Fallback:    fallbackNS,
		ProxyServer: mainNS,
		DirectServer: mainNS,
		IPv6:        false,
	})
	resolver.DefaultResolver = r
	resolver.ProxyServerHostResolver = r.Resolver
	resolver.DirectHostResolver = r.Resolver
	resolver.DisableIPv6 = false

	return info
}

func detectInterfaces() (physical string, detectedTun string) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", ""
	}

	fakeIPPrefix := netip.MustParsePrefix("198.18.0.0/15")

	type candidate struct {
		name  string
		score int
	}
	var cands []candidate

	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := ifi.Name
		lower := strings.ToLower(name)

		addrs, err := ifi.Addrs()
		if err != nil || len(addrs) == 0 {
			continue
		}

		hasFakeIP := false
		hasRealIPv4 := false
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil {
				continue
			}
			addr, ok := netip.AddrFromSlice(ip4)
			if !ok {
				continue
			}
			if fakeIPPrefix.Contains(addr) {
				hasFakeIP = true
				continue
			}
			if addr.IsLinkLocalUnicast() || addr.IsLoopback() || addr.IsUnspecified() {
				continue
			}
			hasRealIPv4 = true
		}

		if strings.HasPrefix(lower, "utun") || strings.HasPrefix(lower, "tun") || strings.HasPrefix(lower, "tap") || hasFakeIP {
			if hasFakeIP || (detectedTun == "" && (strings.HasPrefix(lower, "utun") || strings.HasPrefix(lower, "tun"))) {
				if hasFakeIP {
					detectedTun = name
				}
			}
			continue
		}

		// Skip virtual/Apple peer-to-peer/bridge interfaces
		if strings.HasPrefix(lower, "awdl") ||
			strings.HasPrefix(lower, "llw") ||
			strings.HasPrefix(lower, "bridge") ||
			strings.HasPrefix(lower, "ap") ||
			strings.HasPrefix(lower, "gif") ||
			strings.HasPrefix(lower, "stf") ||
			strings.HasPrefix(lower, "anpi") ||
			strings.HasPrefix(lower, "vmnet") ||
			strings.HasPrefix(lower, "vbox") ||
			strings.HasPrefix(lower, "docker") {
			continue
		}

		if !hasRealIPv4 {
			continue
		}

		sc := 10
		if strings.HasPrefix(lower, "en") {
			sc += 50
			if lower == "en0" || lower == "en1" {
				sc += 20
			}
		} else if strings.HasPrefix(lower, "eth") || strings.HasPrefix(lower, "wlan") {
			sc += 40
		}
		if ifi.Flags&net.FlagBroadcast != 0 {
			sc += 10
		}
		cands = append(cands, candidate{name: name, score: sc})
	}

	if len(cands) == 0 {
		return "", detectedTun
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].name < cands[j].name
	})
	return cands[0].name, detectedTun
}
