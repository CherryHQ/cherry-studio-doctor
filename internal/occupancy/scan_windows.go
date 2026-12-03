//go:build windows

package occupancy

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/windows"
)

// File-to-process attribution needs the Restart Manager. Until that is wired
// up, Windows reports detection as partial and the session falls back to the
// Cherry Studio process list plus a write probe after cleanup.
func holders([]string) ([]Process, error) {
	return nil, errors.New("file holders are not attributable to processes on Windows")
}

func processes() ([]Process, error) {
	output, err := exec.Command("tasklist", "/FO", "CSV", "/NH").Output()
	if err != nil {
		return nil, err
	}
	var result []Process
	for _, line := range strings.Split(string(output), "\n") {
		fields := splitCSV(line)
		if len(fields) < 2 {
			continue
		}
		pid, parseErr := strconv.Atoi(strings.TrimSpace(fields[1]))
		if parseErr != nil || pid <= 1 {
			continue
		}
		name := strings.TrimSpace(fields[0])
		entry := Process{PID: pid, Name: strings.TrimSuffix(name, ".exe")}
		if path, ok := imagePath(pid); ok {
			entry.Path = path
			entry.Name = strings.TrimSuffix(filepath.Base(path), ".exe")
		}
		result = append(result, entry)
	}
	return result, nil
}

func describe(pid int) (Process, bool) {
	path, ok := imagePath(pid)
	if !ok {
		return Process{}, false
	}
	return Process{PID: pid, Path: path, Name: strings.TrimSuffix(filepath.Base(path), ".exe")}, true
}

func imagePath(pid int) (string, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(handle)
	buffer := make([]uint16, windows.MAX_PATH)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(handle, 0, &buffer[0], &size); err != nil {
		return "", false
	}
	return windows.UTF16ToString(buffer[:size]), true
}

func splitCSV(line string) []string {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}
	var fields []string
	var value strings.Builder
	quoted := false
	for _, char := range line {
		switch {
		case char == '"':
			quoted = !quoted
		case char == ',' && !quoted:
			fields = append(fields, value.String())
			value.Reset()
		default:
			value.WriteRune(char)
		}
	}
	fields = append(fields, value.String())
	return fields
}
