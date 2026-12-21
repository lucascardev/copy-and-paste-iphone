//go:build darwin

package notify

import (
	"fmt"
	"os/exec"
	"strings"
)

func Send(title, body string) {
	esc := func(s string) string {
		s = strings.ReplaceAll(s, `\`, `\\`)
		s = strings.ReplaceAll(s, `"`, `\"`)
		s = strings.ReplaceAll(s, "\n", " ")
		return s
	}
	script := fmt.Sprintf(`display notification "%s" with title "%s"`, esc(body), esc(title))
	cmd := exec.Command("osascript", "-e", script)
	_ = cmd.Start()
}
