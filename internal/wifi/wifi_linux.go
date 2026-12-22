//go:build linux

package wifi

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

const hotspotConName = "ClipSync-Offline"

func Connect(ssid, password string) error {
	if _, err := exec.LookPath("nmcli"); err != nil {
		return fmt.Errorf("nmcli not found (NetworkManager required)")
	}
	// Tear down our temporary offline hotspot first so the Wi-Fi radio can join the target network
	_ = StopHotspot()

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	// If no password provided, try activating an existing saved profile first
	if password == "" {
		if err := exec.CommandContext(ctx, "nmcli", "connection", "up", ssid).Run(); err == nil {
			return nil
		}
	}

	args := []string{"dev", "wifi", "connect", ssid}
	if password != "" {
		args = append(args, "password", password)
	}
	out, err := exec.CommandContext(ctx, "nmcli", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("nmcli connect failed: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func ScanNetworks() ([]Network, error) {
	if _, err := exec.LookPath("nmcli"); err != nil {
		return CachedNetworks(), fmt.Errorf("nmcli not found")
	}

	savedSet := map[string]bool{}
	ctxSaved, cancelSaved := context.WithTimeout(context.Background(), 5*time.Second)
	if out, err := exec.CommandContext(ctxSaved, "nmcli", "-t", "-f", "NAME,TYPE", "connection", "show").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			parts := strings.SplitN(strings.TrimSpace(line), ":", 2)
			if len(parts) == 2 && parts[1] == "802-11-wireless" && parts[0] != "" && parts[0] != hotspotConName {
				savedSet[parts[0]] = true
			}
		}
	}
	cancelSaved()

	bySSID := map[string]Network{}
	ctxScan, cancelScan := context.WithTimeout(context.Background(), 8*time.Second)
	if out, err := exec.CommandContext(ctxScan, "nmcli", "-t", "-f", "SSID,SIGNAL,SECURITY", "dev", "wifi", "list").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			// nmcli escapes ':' inside SSIDs as '\:'
			parts := splitNMCLILine(line)
			if len(parts) < 2 {
				continue
			}
			ssid := strings.TrimSpace(parts[0])
			if ssid == "" || ssid == "--" || strings.HasPrefix(ssid, "ClipSync-") {
				continue
			}
			sig, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
			sec := ""
			if len(parts) >= 3 {
				sec = strings.TrimSpace(parts[2])
			}
			if prev, ok := bySSID[ssid]; !ok || sig > prev.Signal {
				bySSID[ssid] = Network{
					SSID:     ssid,
					Signal:   sig,
					Security: sec,
					Saved:    savedSet[ssid],
				}
			}
		}
	}
	cancelScan()

	// If live scan returned nothing (e.g. Wi-Fi card is currently busy hosting hotspot), merge pre-hotspot cache
	if len(bySSID) == 0 {
		for _, n := range CachedNetworks() {
			n.Saved = n.Saved || savedSet[n.SSID]
			bySSID[n.SSID] = n
		}
	}

	// Include saved networks not currently seen in scan
	for ssid := range savedSet {
		if _, ok := bySSID[ssid]; !ok {
			bySSID[ssid] = Network{
				SSID:  ssid,
				Saved: true,
			}
		}
	}

	list := make([]Network, 0, len(bySSID))
	for _, n := range bySSID {
		list = append(list, n)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Signal != list[j].Signal {
			return list[i].Signal > list[j].Signal
		}
		if list[i].Saved != list[j].Saved {
			return list[i].Saved
		}
		return strings.ToLower(list[i].SSID) < strings.ToLower(list[j].SSID)
	})
	if len(list) > 0 {
		SetCachedNetworks(list)
	}
	return list, nil
}

func splitNMCLILine(line string) []string {
	var parts []string
	var cur strings.Builder
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == ':' {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	parts = append(parts, cur.String())
	return parts
}

func CurrentNetwork() (Credentials, error) {
	if _, err := exec.LookPath("nmcli"); err != nil {
		return Credentials{}, fmt.Errorf("nmcli not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nmcli", "-t", "-s", "dev", "wifi", "show-password").Output()
	if err != nil {
		return Credentials{}, fmt.Errorf("could not read current Wi-Fi password via nmcli")
	}
	var creds Credentials
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "SSID:"):
			creds.SSID = strings.TrimSpace(strings.TrimPrefix(line, "SSID:"))
		case strings.HasPrefix(line, "Password:"):
			creds.Password = strings.TrimSpace(strings.TrimPrefix(line, "Password:"))
		case strings.HasPrefix(line, "Security:"):
			creds.Security = strings.TrimSpace(strings.TrimPrefix(line, "Security:"))
		}
	}
	if creds.SSID == "" {
		return Credentials{}, fmt.Errorf("no active Wi-Fi connection found")
	}
	return creds, nil
}

func StartHotspot() (HotspotInfo, error) {
	if _, err := exec.LookPath("nmcli"); err != nil {
		return HotspotInfo{}, fmt.Errorf("nmcli not found (NetworkManager required for offline hotspot)")
	}
	host, _ := os.Hostname()
	host = strings.Split(host, ".")[0]
	if len(host) > 12 {
		host = host[:12]
	}
	if host == "" {
		host = "PC"
	}
	ssid := "ClipSync-" + host
	pass := randomPassword(10)

	_ = StopHotspot()

	// Cache nearby & saved networks BEFORE starting hotspot (single-radio cards cannot scan while in AP mode)
	if nets, err := ScanNetworks(); err == nil && len(nets) > 0 {
		SetCachedNetworks(nets)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nmcli", "dev", "wifi", "hotspot", "con-name", hotspotConName, "ssid", ssid, "password", pass).CombinedOutput()
	if err != nil {
		return HotspotInfo{}, fmt.Errorf("failed to start hotspot: %s", strings.TrimSpace(string(out)))
	}

	// Give NetworkManager a moment to assign the hotspot gateway IP (usually 10.42.0.1)
	time.Sleep(1500 * time.Millisecond)
	ip := detectHotspotIP()
	if ip == "" {
		ip = "10.42.0.1"
	}
	return HotspotInfo{
		SSID:     ssid,
		Password: pass,
		IP:       ip,
	}, nil
}

func StopHotspot() error {
	if _, err := exec.LookPath("nmcli"); err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, "nmcli", "connection", "down", hotspotConName).Run()
	_ = exec.CommandContext(ctx, "nmcli", "connection", "delete", hotspotConName).Run()
	return nil
}

func detectHotspotIP() string {
	_, nmHotspotNet, _ := net.ParseCIDR("10.42.0.0/24")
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
			if ip4 := ipNet.IP.To4(); ip4 != nil && nmHotspotNet.Contains(ip4) {
				return ip4.String()
			}
		}
	}
	return ""
}
