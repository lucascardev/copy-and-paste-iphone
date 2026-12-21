//go:build darwin

package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

const plistLabel = "com.lucascardev.clipsync"

func plistPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", plistLabel+".plist"), nil
}

func Install(binPath string, port int) error {
	p, err := plistPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	logDir := filepath.Join(filepath.Dir(filepath.Dir(p)), "Logs")
	_ = os.MkdirAll(logDir, 0o755)
	logPath := filepath.Join(logDir, "clipsync.log")

	content := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>serve</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>CLIP_PORT</key>
    <string>%d</string>
  </dict>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <true/>
  <key>StandardOutPath</key>
  <string>%s</string>
  <key>StandardErrorPath</key>
  <string>%s</string>
</dict>
</plist>
`, plistLabel, binPath, port, logPath, logPath)

	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		return err
	}

	domain := "gui/" + strconv.Itoa(os.Getuid())
	_ = exec.Command("launchctl", "bootout", domain, p).Run()
	if err := exec.Command("launchctl", "bootstrap", domain, p).Run(); err != nil {
		// Fallback for older macOS versions
		_ = exec.Command("launchctl", "unload", p).Run()
		if err2 := exec.Command("launchctl", "load", "-w", p).Run(); err2 != nil {
			return fmt.Errorf("launchctl load: %w", err2)
		}
	}
	return nil
}

func Uninstall() error {
	p, err := plistPath()
	if err != nil {
		return err
	}
	domain := "gui/" + strconv.Itoa(os.Getuid())
	_ = exec.Command("launchctl", "bootout", domain, p).Run()
	_ = exec.Command("launchctl", "unload", p).Run()
	_ = os.Remove(p)
	return nil
}

func ServiceLocation() string {
	p, _ := plistPath()
	return p
}
