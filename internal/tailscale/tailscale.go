package tailscale

import (
	"context"
	"encoding/json"
	"net"
	"os/exec"
	"strings"
	"time"
)

type Info struct {
	Installed bool
	IPv4      string
	DNSName   string
}

func Detect() Info {
	var info Info
	bin, err := findTailscaleBin()
	if err != nil {
		// Fallback: inspect local interfaces for 100.64.0.0/10
		info.IPv4 = detectTailscaleInterfaceIP()
		return info
	}
	info.Installed = true

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, bin, "ip", "-4").Output(); err == nil {
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) > 0 && strings.TrimSpace(lines[0]) != "" {
			info.IPv4 = strings.TrimSpace(lines[0])
		}
	}

	ctx2, cancel2 := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel2()
	if out, err := exec.CommandContext(ctx2, bin, "status", "--json").Output(); err == nil {
		var st struct {
			Self struct {
				DNSName string `json:"DNSName"`
			} `json:"Self"`
		}
		if json.Unmarshal(out, &st) == nil && st.Self.DNSName != "" {
			info.DNSName = strings.TrimSuffix(st.Self.DNSName, ".")
		}
	}

	if info.IPv4 == "" {
		info.IPv4 = detectTailscaleInterfaceIP()
	}
	return info
}

func findTailscaleBin() (string, error) {
	candidates := []string{
		"tailscale",
		"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
		`C:\Program Files\Tailscale\tailscale.exe`,
	}
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			return p, nil
		}
	}
	return "", exec.ErrNotFound
}

func detectTailscaleInterfaceIP() string {
	_, tsNet, _ := net.ParseCIDR("100.64.0.0/10")
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 != nil && tsNet.Contains(ip4) {
				return ip4.String()
			}
		}
	}
	return ""
}
