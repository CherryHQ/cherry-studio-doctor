//go:build linux

package occupancy

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func holders(paths []string) ([]Process, error) {
	targets := map[string]bool{}
	for _, path := range paths {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			continue
		}
		targets[resolved] = true
	}
	if len(targets) == 0 {
		return nil, nil
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var result []Process
	for _, entry := range entries {
		pid, parseErr := strconv.Atoi(entry.Name())
		if parseErr != nil || pid <= 1 {
			continue
		}
		write, found := holdsFiles(pid, targets)
		if !found {
			continue
		}
		info, ok := describe(pid)
		if !ok {
			continue
		}
		info.Write = write
		result = append(result, info)
	}
	return result, nil
}

func holdsFiles(pid int, targets map[string]bool) (bool, bool) {
	directory := "/proc/" + strconv.Itoa(pid) + "/fd"
	fds, err := os.ReadDir(directory)
	if err != nil {
		return false, false
	}
	write := false
	matched := false
	for _, fd := range fds {
		link, err := os.Readlink(filepath.Join(directory, fd.Name()))
		if err != nil || !targets[link] {
			continue
		}
		matched = true
		if flags, err := readFlags("/proc/" + strconv.Itoa(pid) + "/fdinfo/" + fd.Name()); err == nil {
			if flags&0o3 != 0 {
				write = true
			}
		}
	}
	return write, matched
}

func readFlags(path string) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "flags:") {
			value := strings.TrimSpace(strings.TrimPrefix(line, "flags:"))
			parsed, err := strconv.ParseInt(value, 8, 64)
			if err != nil {
				return 0, err
			}
			return int(parsed), nil
		}
	}
	return 0, scanner.Err()
}

func processes() ([]Process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var result []Process
	for _, entry := range entries {
		pid, parseErr := strconv.Atoi(entry.Name())
		if parseErr != nil || pid <= 1 {
			continue
		}
		if info, ok := describe(pid); ok {
			result = append(result, info)
		}
	}
	return result, nil
}

func describe(pid int) (Process, bool) {
	path, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	if err != nil {
		return Process{}, false
	}
	return Process{PID: pid, Path: path, Name: baseName(path), Owner: owner(pid)}, true
}

func owner(pid int) string {
	file, err := os.Open("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return ""
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "Uid:") {
			fields := strings.Fields(line)
			if len(fields) > 1 {
				return fields[1]
			}
		}
	}
	return ""
}

func baseName(path string) string {
	if index := strings.LastIndex(path, "/"); index >= 0 {
		path = path[index+1:]
	}
	return strings.TrimSuffix(path, ".exe")
}
