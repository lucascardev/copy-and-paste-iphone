//go:build windows

package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func startupScriptPath() (string, error) {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		appData = filepath.Join(home, "AppData", "Roaming")
	}
	return filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Startup", "ClipSync.vbs"), nil
}

func Install(binPath string, port int) error {
	vbsPath, err := startupScriptPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(vbsPath), 0o755); err != nil {
		return err
	}

	// VBScript launches clipsync.exe hidden (no console window) on login.
	content := fmt.Sprintf(
		"Set WshShell = CreateObject(\"WScript.Shell\")\r\nWshShell.Run \"\"\"%s\"\" serve --port %d\", 0, False\r\n",
		binPath,
		port,
	)
	if err := os.WriteFile(vbsPath, []byte(content), 0o644); err != nil {
		return err
	}

	// Stop any running instance and start fresh in background
	_ = exec.Command("taskkill", "/F", "/IM", "clipsync.exe").Run()
	cmd := exec.Command("wscript.exe", vbsPath)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start ClipSync background service: %w", err)
	}
	return nil
}

func Uninstall() error {
	_ = exec.Command("taskkill", "/F", "/IM", "clipsync.exe").Run()
	vbsPath, err := startupScriptPath()
	if err != nil {
		return err
	}
	_ = os.Remove(vbsPath)
	return nil
}

func ServiceLocation() string {
	p, _ := startupScriptPath()
	return p
}
