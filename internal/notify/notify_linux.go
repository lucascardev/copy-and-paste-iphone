//go:build linux

package notify

import (
	"os/exec"
)

func Send(title, body string) {
	if _, err := exec.LookPath("notify-send"); err != nil {
		return
	}
	cmd := exec.Command("notify-send", "-a", "ClipSync", title, body)
	_ = cmd.Start()
}
