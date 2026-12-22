package wifi

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Credentials struct {
	SSID     string `json:"ssid"`
	Password string `json:"password"`
	Security string `json:"security,omitempty"`
}

type Network struct {
	SSID     string `json:"ssid"`
	Signal   int    `json:"signal"`
	Security string `json:"security,omitempty"`
	Saved    bool   `json:"saved,omitempty"`
}

type HotspotInfo struct {
	SSID     string
	Password string
	IP       string
	Iface    string
}

var (
	cacheMu        sync.RWMutex
	cachedNetworks []Network
)

func cacheFilePath() string {
	return filepath.Join(os.TempDir(), fmt.Sprintf("clipsync-wifi-cache-%d.json", os.Getuid()))
}

func SetCachedNetworks(nets []Network) {
	cacheMu.Lock()
	cachedNetworks = append([]Network(nil), nets...)
	cacheMu.Unlock()
	if b, err := json.Marshal(nets); err == nil {
		_ = os.WriteFile(cacheFilePath(), b, 0o600)
	}
}

func CachedNetworks() []Network {
	cacheMu.RLock()
	if len(cachedNetworks) > 0 {
		out := make([]Network, len(cachedNetworks))
		copy(out, cachedNetworks)
		cacheMu.RUnlock()
		return out
	}
	cacheMu.RUnlock()

	if b, err := os.ReadFile(cacheFilePath()); err == nil {
		var nets []Network
		if json.Unmarshal(b, &nets) == nil && len(nets) > 0 {
			cacheMu.Lock()
			cachedNetworks = nets
			cacheMu.Unlock()
			return nets
		}
	}
	return nil
}

// FormatQR builds a standard Wi-Fi QR payload (readable by iPhone Camera).
func FormatQR(ssid, password, security string) string {
	if security == "" {
		if password == "" {
			security = "nopass"
		} else {
			security = "WPA"
		}
	}
	esc := func(s string) string {
		r := strings.NewReplacer(`\`, `\\`, `;`, `\;`, `,`, `\,`, `:`, `\:`, `"`, `\"`)
		return r.Replace(s)
	}
	return fmt.Sprintf("WIFI:T:%s;S:%s;P:%s;;", security, esc(ssid), esc(password))
}

// ParseQR parses a standard WIFI:T:WPA;S:<ssid>;P:<pass>;; string.
func ParseQR(raw string) (Credentials, bool) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToUpper(raw), "WIFI:") {
		return Credentials{}, false
	}
	body := raw[5:]
	var creds Credentials
	var key strings.Builder
	var val strings.Builder
	inVal := false
	escaped := false

	flush := func() {
		k := strings.ToUpper(strings.TrimSpace(key.String()))
		v := val.String()
		switch k {
		case "S":
			creds.SSID = v
		case "P":
			creds.Password = v
		case "T":
			creds.Security = v
		}
		key.Reset()
		val.Reset()
		inVal = false
	}

	for i := 0; i < len(body); i++ {
		ch := body[i]
		if escaped {
			if inVal {
				val.WriteByte(ch)
			} else {
				key.WriteByte(ch)
			}
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == ':' && !inVal {
			inVal = true
			continue
		}
		if ch == ';' {
			flush()
			continue
		}
		if inVal {
			val.WriteByte(ch)
		} else {
			key.WriteByte(ch)
		}
	}
	flush()
	return creds, creds.SSID != ""
}

// IsOnline checks if the machine has general network connectivity (non-blocking, short timeout).
func IsOnline() bool {
	targets := []string{"1.1.1.1:53", "8.8.8.8:53"}
	for _, t := range targets {
		conn, err := net.DialTimeout("udp", t, 1500*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			// UDP dial only checks routing table; verify a TCP handshake too
			tcpConn, err2 := net.DialTimeout("tcp", "1.1.1.1:443", 2*time.Second)
			if err2 == nil {
				_ = tcpConn.Close()
				return true
			}
		}
	}
	return false
}

// DetectIPhoneHotspotIP returns this computer's local IP on an iPhone Personal Hotspot / USB tethering link (172.20.10.0/28).
func DetectIPhoneHotspotIP() string {
	_, iphoneNet, _ := net.ParseCIDR("172.20.10.0/28")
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
			if ip4 := ipNet.IP.To4(); ip4 != nil && iphoneNet.Contains(ip4) {
				return ip4.String()
			}
		}
	}
	return ""
}

func randomPassword(length int) string {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghjkmnpqrstuvwxyz23456789"
	var b strings.Builder
	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		if err != nil {
			b.WriteByte(chars[i%len(chars)])
			continue
		}
		b.WriteByte(chars[n.Int64()])
	}
	return b.String()
}
