//go:build linux

package notify

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func Send(title, body string) {
	if _, err := exec.LookPath("notify-send"); err != nil {
		return
	}
	cmd := exec.Command("notify-send", "-a", "ClipSync", title, body)
	cmd.Env = notifyEnv()
	_ = cmd.Start()
}

func notifyEnv() []string {
	env := os.Environ()
	hasRuntime := false
	hasDBus := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "XDG_RUNTIME_DIR=") {
			hasRuntime = true
		} else if strings.HasPrefix(kv, "DBUS_SESSION_BUS_ADDRESS=") {
			hasDBus = true
		}
	}
	runtimeDir := fmt.Sprintf("/run/user/%d", os.Getuid())
	if !hasRuntime {
		env = append(env, "XDG_RUNTIME_DIR="+runtimeDir)
	}
	if !hasDBus {
		busPath := runtimeDir + "/bus"
		if _, err := os.Stat(busPath); err == nil {
			env = append(env, "DBUS_SESSION_BUS_ADDRESS=unix:path="+busPath)
		}
	}
	return env
}
