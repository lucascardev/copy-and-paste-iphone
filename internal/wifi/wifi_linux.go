//go:build linux

package wifi

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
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
