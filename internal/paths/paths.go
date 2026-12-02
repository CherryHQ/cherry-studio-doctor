package paths

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Source string

const (
	SourceOverride   Source = "override"
	SourcePortable   Source = "portable"
	SourceBootConfig Source = "boot-config"
	SourceDefault    Source = "default"
)

type Candidate struct {
	Path   string `json:"path"`
	Source Source `json:"source"`
}

type Resolved struct {
	Candidates     []Candidate
	Selected       *Candidate
	BootConfigPath string
}

type Platform string

const (
	Darwin  Platform = "darwin"
	Linux   Platform = "linux"
	Windows Platform = "win32"
)

func HostPlatform() (Platform, error) {
	switch runtime.GOOS {
	case "darwin":
		return Darwin, nil
	case "linux":
		return Linux, nil
	case "windows":
		return Windows, nil
	default:
		return "", fmt.Errorf("unsupported platform: %s", runtime.GOOS)
	}
}

func BootConfigPath(home string) string {
	return filepath.Join(home, ".cherrystudio", "boot-config.json")
}

func DefaultUserData(platform Platform, home string, env map[string]string) string {
	getenv := func(key, fallback string) string {
		if value := env[key]; value != "" {
			return value
		}
		return fallback
	}
	switch platform {
	case Darwin:
		return filepath.Join(home, "Library", "Application Support", "Cherry Studio")
	case Windows:
		return filepath.Join(getenv("APPDATA", filepath.Join(home, "AppData", "Roaming")), "Cherry Studio")
	default:
		return filepath.Join(getenv("XDG_CONFIG_HOME", filepath.Join(home, ".config")), "Cherry Studio")
	}
}

func PortableUserData(env map[string]string) string {
	if dir := env["PORTABLE_EXECUTABLE_DIR"]; dir != "" {
		return filepath.Join(dir, "data")
	}
	return ""
}

func normalizeExecutable(path string, platform Platform) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		absolute = path
	}
	if platform == Windows {
		return strings.ToLower(absolute)
	}
	return absolute
}

func bootConfigPaths(file string, platform Platform, executable string) []string {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var parsed map[string]any
	if json.Unmarshal(data, &parsed) != nil {
		return nil
	}
	raw, ok := parsed["app.user_data_path"].(map[string]any)
	if !ok {
		return nil
	}
	if executable == "" {
		var out []string
		for _, value := range raw {
			if text, ok := value.(string); ok {
				out = append(out, text)
			}
		}
		return out
	}
	wanted := normalizeExecutable(executable, platform)
	for key, value := range raw {
		text, ok := value.(string)
		if ok && normalizeExecutable(key, platform) == wanted {
			return []string{text}
		}
	}
	return nil
}

func Locate(platform Platform, home string, env map[string]string, executable, override string) Resolved {
	var candidates []Candidate
	seen := map[string]bool{}
	add := func(path string, source Source) {
		if path == "" {
			return
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			absolute = path
		}
		if seen[absolute] {
			return
		}
		seen[absolute] = true
		candidates = append(candidates, Candidate{Path: absolute, Source: source})
	}

	add(override, SourceOverride)
	add(PortableUserData(env), SourcePortable)
	config := BootConfigPath(home)
	for _, path := range bootConfigPaths(config, platform, executable) {
		add(path, SourceBootConfig)
	}
	add(DefaultUserData(platform, home, env), SourceDefault)

	var selected *Candidate
	for index := range candidates {
		if _, err := os.Stat(candidates[index].Path); err == nil {
			selected = &candidates[index]
			break
		}
	}
	if selected == nil && len(candidates) > 0 {
		selected = &candidates[0]
	}
	return Resolved{Candidates: candidates, Selected: selected, BootConfigPath: config}
}

func Database(userData string) string {
	return filepath.Join(userData, "Data", "cherrystudio.sqlite")
}

func DatabaseCandidates(userData string) []string {
	var out []string
	for _, path := range []string{Database(userData), filepath.Join(userData, "cherrystudio.sqlite")} {
		if _, err := os.Stat(path); err == nil {
			out = append(out, path)
		}
	}
	return out
}

func Logs(platform Platform, home string, env map[string]string) string {
	if platform == Darwin {
		return filepath.Join(home, "Library", "Logs", "Cherry Studio")
	}
	base := env["XDG_CONFIG_HOME"]
	if platform == Windows || base == "" {
		base = env["APPDATA"]
	}
	if base == "" {
		if platform == Windows {
			base = filepath.Join(home, "AppData", "Roaming")
		} else {
			base = filepath.Join(home, ".config")
		}
	}
	return filepath.Join(base, "Cherry Studio", "logs")
}

func DescribeUserData(candidate Candidate) string {
	return fmt.Sprintf("%s (%s)", candidate.Path, candidate.Source)
}

func DatabaseSummary(path string) string {
	stat, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s %.1f MB, modified %s", filepath.Base(path), float64(stat.Size())/1024/1024, stat.ModTime().UTC().Format("2006-01-02T15:04:05Z07:00"))
}
