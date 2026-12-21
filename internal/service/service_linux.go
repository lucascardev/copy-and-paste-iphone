//go:build linux

package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const unitName = "clip-server.service"

func Install(binPath string, port int) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	unitDir := filepath.Join(home, ".config", "systemd", "user")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		return err
	}

	unitPath := filepath.Join(unitDir, unitName)
	content := fmt.Sprintf(`[Unit]
Description=ClipSync — Shared Clipboard & File Transfer Server (Tailscale)
After=graphical-session.target network-online.target

[Service]
Type=simple
Environment=CLIP_PORT=%d
ExecStart=%s serve
Restart=always
RestartSec=3

[Install]
WantedBy=default.target
`, port, binPath)

	if err := os.WriteFile(unitPath, []byte(content), 0o644); err != nil {
		return err
	}

	if _, err := exec.LookPath("systemctl"); err == nil {
		if err := exec.Command("systemctl", "--user", "daemon-reload").Run(); err != nil {
			return fmt.Errorf("systemctl daemon-reload: %w", err)
		}
		if err := exec.Command("systemctl", "--user", "enable", "--now", unitName).Run(); err != nil {
			return fmt.Errorf("systemctl enable --now: %w", err)
		}
		_ = exec.Command("systemctl", "--user", "restart", unitName).Run()
	}
	return nil
}

func Uninstall() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if _, err := exec.LookPath("systemctl"); err == nil {
		_ = exec.Command("systemctl", "--user", "disable", "--now", unitName).Run()
	}
	unitPath := filepath.Join(home, ".config", "systemd", "user", unitName)
	_ = os.Remove(unitPath)
	if _, err := exec.LookPath("systemctl"); err == nil {
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
	}
	return nil
}

func ServiceLocation() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "systemd", "user", unitName)
}
