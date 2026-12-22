//go:build darwin

package wifi

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

func wifiDevice() string {
	out, err := exec.Command("networksetup", "-listallhardwareports").Output()
	if err != nil {
		return "en0"
	}
	lines := strings.Split(string(out), "\n")
	for i, line := range lines {
		if strings.Contains(line, "Wi-Fi") || strings.Contains(line, "AirPort") {
			if i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "Device:") {
				return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i+1]), "Device:"))
			}
		}
	}
	return "en0"
}

func Connect(ssid, password string) error {
	dev := wifiDevice()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	args := []string{"-setairportnetwork", dev, ssid}
	if password != "" {
		args = append(args, password)
	}
	out, err := exec.CommandContext(ctx, "networksetup", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("networksetup failed: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func CurrentNetwork() (Credentials, error) {
	dev := wifiDevice()
	out, err := exec.Command("networksetup", "-getairportnetwork", dev).Output()
	if err != nil {
		return Credentials{}, fmt.Errorf("could not read current Wi-Fi network")
	}
	line := strings.TrimSpace(string(out))
	const prefix = "Current Wi-Fi Network: "
	if !strings.HasPrefix(line, prefix) {
		return Credentials{}, fmt.Errorf("no active Wi-Fi network")
	}
	ssid := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	passOut, _ := exec.Command("security", "find-generic-password", "-wa", ssid).Output()
	return Credentials{
		SSID:     ssid,
		Password: strings.TrimSpace(string(passOut)),
		Security: "WPA",
	}, nil
}

func StartHotspot() (HotspotInfo, error) {
	return HotspotInfo{}, fmt.Errorf("automatic Wi-Fi hotspot creation is not supported via CLI on macOS — enable iPhone Personal Hotspot (USB or Wi-Fi) for offline sync")
}

func StopHotspot() error {
	return nil
}

func ScanNetworks() ([]Network, error) {
	dev := wifiDevice()
	out, err := exec.Command("networksetup", "-listpreferredwirelessnetworks", dev).Output()
	if err != nil {
		return CachedNetworks(), err
	}
	var list []Network
	for _, line := range strings.Split(string(out), "\n") {
		ssid := strings.TrimSpace(line)
		if ssid == "" || strings.HasPrefix(ssid, "Preferred networks on") {
			continue
		}
		list = append(list, Network{SSID: ssid, Saved: true})
	}
	SetCachedNetworks(list)
	return list, nil
}
