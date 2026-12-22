//go:build windows

package wifi

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

func Connect(ssid, password string) error {
	auth := "WPA2PSK"
	enc := "AES"
	keyBlock := fmt.Sprintf(`<sharedKey><keyType>passPhrase</keyType><protected>false</protected><keyMaterial>%s</keyMaterial></sharedKey>`, xmlEscape(password))
	if password == "" {
		auth = "open"
		enc = "none"
		keyBlock = ""
	}
	profile := fmt.Sprintf(`<?xml version="1.0"?>
<WLANProfile xmlns="http://www.microsoft.com/networking/WLAN/profile/v1">
  <name>%s</name>
  <SSIDConfig><SSID><name>%s</name></SSID></SSIDConfig>
  <connectionType>ESS</connectionType>
  <connectionMode>auto</connectionMode>
  <MSM><security><authEncryption><authentication>%s</authentication><encryption>%s</encryption><useOneX>false</useOneX></authEncryption>%s</security></MSM>
</WLANProfile>`, xmlEscape(ssid), xmlEscape(ssid), auth, enc, keyBlock)

	tmp, err := os.CreateTemp("", "clipsync-wifi-*.xml")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.WriteString(profile); err != nil {
		_ = tmp.Close()
		return err
	}
	_ = tmp.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "netsh", "wlan", "add", "profile", "filename="+tmpPath).CombinedOutput(); err != nil {
		return fmt.Errorf("netsh add profile failed: %s", strings.TrimSpace(string(out)))
	}
	if out, err := exec.CommandContext(ctx, "netsh", "wlan", "connect", "name="+ssid).CombinedOutput(); err != nil {
		return fmt.Errorf("netsh connect failed: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func CurrentNetwork() (Credentials, error) {
	out, err := exec.Command("netsh", "wlan", "show", "interfaces").Output()
	if err != nil {
		return Credentials{}, fmt.Errorf("netsh wlan failed: %w", err)
	}
	var ssid string
	for _, line := range strings.Split(string(out), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "SSID") && !strings.HasPrefix(trim, "BSSID") {
			if parts := strings.SplitN(trim, ":", 2); len(parts) == 2 {
				ssid = strings.TrimSpace(parts[1])
				break
			}
		}
	}
	if ssid == "" {
		return Credentials{}, fmt.Errorf("no active Wi-Fi connection found")
	}
	profOut, _ := exec.Command("netsh", "wlan", "show", "profile", "name="+ssid, "key=clear").Output()
	var pass string
	for _, line := range strings.Split(string(profOut), "\n") {
		trim := strings.TrimSpace(line)
		if strings.Contains(trim, "Key Content") || strings.Contains(trim, "Conteúdo da Chave") {
			if parts := strings.SplitN(trim, ":", 2); len(parts) == 2 {
				pass = strings.TrimSpace(parts[1])
				break
			}
		}
	}
	return Credentials{SSID: ssid, Password: pass, Security: "WPA"}, nil
}

func StartHotspot() (HotspotInfo, error) {
	return HotspotInfo{}, fmt.Errorf("automatic Wi-Fi hotspot creation is not supported via CLI on Windows — enable iPhone Personal Hotspot (USB or Wi-Fi) for offline sync")
}

func StopHotspot() error {
	return nil
}

func ScanNetworks() ([]Network, error) {
	seen := map[string]Network{}
	if out, err := exec.Command("netsh", "wlan", "show", "profiles").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, ":") && (strings.Contains(line, "Profile") || strings.Contains(line, "Perfil")) {
				parts := strings.SplitN(line, ":", 2)
				if len(parts) == 2 {
					ssid := strings.TrimSpace(parts[1])
					if ssid != "" {
						seen[ssid] = Network{SSID: ssid, Saved: true}
					}
				}
			}
		}
	}
	if out, err := exec.Command("netsh", "wlan", "show", "networks").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			trim := strings.TrimSpace(line)
			if strings.HasPrefix(trim, "SSID") {
				parts := strings.SplitN(trim, ":", 2)
				if len(parts) == 2 {
					ssid := strings.TrimSpace(parts[1])
					if ssid != "" {
						n := seen[ssid]
						n.SSID = ssid
						if n.Signal == 0 {
							n.Signal = 50
						}
						seen[ssid] = n
					}
				}
			}
		}
	}
	list := make([]Network, 0, len(seen))
	for _, n := range seen {
		list = append(list, n)
	}
	SetCachedNetworks(list)
	return list, nil
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
