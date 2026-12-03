//go:build darwin

package occupancy

import (
	"os/exec"
	"strconv"
	"strings"
)

func holders(paths []string) ([]Process, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	arguments := append([]string{"-n", "-P", "-F", "pcua"}, paths...)
	output, err := exec.Command("/usr/sbin/lsof", arguments...).Output()
	if err != nil && len(output) == 0 {
		if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() == 1 {
			return nil, nil
		}
		return nil, err
	}

	type observed struct {
		name  string
		owner string
		write bool
	}
	found := map[int]*observed{}
	current := 0
	for _, line := range strings.Split(string(output), "\n") {
		if len(line) < 2 {
			continue
		}
		tag, value := line[0], line[1:]
		switch tag {
		case 'p':
			pid, parseErr := strconv.Atoi(strings.TrimSpace(value))
			if parseErr != nil || pid <= 1 {
				current = 0
				continue
			}
			current = pid
			if found[pid] == nil {
				found[pid] = &observed{}
			}
		case 'c':
			if entry := found[current]; entry != nil {
				entry.name = value
			}
		case 'u':
			if entry := found[current]; entry != nil {
				entry.owner = value
			}
		case 'a':
			if entry := found[current]; entry != nil && len(value) > 0 {
				switch value[len(value)-1] {
				case 'w', 'u':
					entry.write = true
				}
			}
		}
	}

	var result []Process
	for pid, entry := range found {
		info, ok := describe(pid)
		if !ok {
			continue
		}
		if info.Name == "" {
			info.Name = entry.name
		}
		info.Owner = entry.owner
		info.Write = entry.write
		result = append(result, info)
	}
	return result, nil
}

func processes() ([]Process, error) {
	output, err := exec.Command("ps", "-axo", "pid=,comm=").Output()
	if err != nil {
		return nil, err
	}
	var result []Process
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, parseErr := strconv.Atoi(fields[0])
		if parseErr != nil || pid <= 1 {
			continue
		}
		path := strings.Join(fields[1:], " ")
		result = append(result, Process{PID: pid, Path: path, Name: baseName(path)})
	}
	return result, nil
}

func describe(pid int) (Process, bool) {
	output, err := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return Process{}, false
	}
	path := strings.TrimSpace(string(output))
	if path == "" {
		return Process{}, false
	}
	return Process{PID: pid, Path: path, Name: baseName(path)}, true
}

func baseName(path string) string {
	path = strings.TrimSuffix(path, ".app")
	if index := strings.LastIndex(path, "/"); index >= 0 {
		path = path[index+1:]
	}
	return strings.TrimSuffix(path, ".exe")
}
