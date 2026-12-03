//go:build windows

package occupancy

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

func signal(pid int, force bool) error {
	arguments := []string{"/PID", strconv.Itoa(pid)}
	if force {
		arguments = append(arguments, "/F")
	}
	output, err := exec.Command("taskkill", arguments...).CombinedOutput()
	if err != nil {
		text := strings.ToLower(string(output))
		if strings.Contains(text, "not found") || strings.Contains(text, "not running") {
			return nil
		}
		return fmt.Errorf("taskkill: %s", strings.TrimSpace(string(output)))
	}
	return nil
}
