package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func writeBootConfig(t *testing.T, home string, content string) {
	t.Helper()
	path := BootConfigPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLocateUsesDefaultWhenNothingElseExists(t *testing.T) {
	home := t.TempDir()
	resolved := Locate(Darwin, home, map[string]string{}, "", "")
	if resolved.Selected == nil {
		t.Fatal("expected a default candidate")
	}
	if resolved.Selected.Source != SourceDefault {
		t.Fatalf("source = %s", resolved.Selected.Source)
	}
	if resolved.Selected.Path != filepath.Join(home, "Library", "Application Support", "Cherry Studio") {
		t.Fatalf("path = %s", resolved.Selected.Path)
	}
}

func TestLocatePrefersTheFirstExistingCandidate(t *testing.T) {
	home := t.TempDir()
	portableData := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(portableData, 0o700); err != nil {
		t.Fatal(err)
	}
	resolved := Locate(Darwin, home, map[string]string{"PORTABLE_EXECUTABLE_DIR": filepath.Dir(portableData)}, "", "/missing/override")
	if resolved.Selected == nil || resolved.Selected.Source != SourcePortable {
		t.Fatalf("selected = %+v", resolved.Selected)
	}
	if len(resolved.Candidates) != 3 || resolved.Candidates[0].Source != SourceOverride {
		t.Fatalf("candidates = %+v", resolved.Candidates)
	}
}

func TestLocateHonorsBootConfigRelocation(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(t.TempDir(), "relocated")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	executable := "/Applications/Cherry Studio.app/Contents/MacOS/Cherry Studio"
	writeBootConfig(t, home, `{"app.user_data_path":{"`+executable+`":"`+target+`"}}`)
	resolved := Locate(Darwin, home, map[string]string{}, executable, "")
	if resolved.Selected == nil || resolved.Selected.Path != target {
		t.Fatalf("selected = %+v", resolved.Selected)
	}
	if resolved.Selected.Source != SourceBootConfig {
		t.Fatalf("source = %s", resolved.Selected.Source)
	}
}

func TestLocateIgnoresBootConfigForOtherExecutables(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(t.TempDir(), "relocated")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	writeBootConfig(t, home, `{"app.user_data_path":{"/other/executable":"`+target+`"}}`)
	resolved := Locate(Darwin, home, map[string]string{}, "/wanted/executable", "")
	if resolved.Selected == nil || resolved.Selected.Source != SourceDefault {
		t.Fatalf("selected = %+v", resolved.Selected)
	}
}

func TestPlatformDefaults(t *testing.T) {
	home := t.TempDir()
	windows := DefaultUserData(Windows, home, map[string]string{"APPDATA": `C:\Users\demo\AppData\Roaming`})
	if windows != filepath.Join(`C:\Users\demo\AppData\Roaming`, "Cherry Studio") {
		t.Fatalf("windows default = %s", windows)
	}
	linux := DefaultUserData(Linux, home, map[string]string{"XDG_CONFIG_HOME": "/home/demo/.config-custom"})
	if linux != filepath.Join("/home/demo/.config-custom", "Cherry Studio") {
		t.Fatalf("linux default = %s", linux)
	}
	macLogs := Logs(Darwin, home, map[string]string{})
	if macLogs != filepath.Join(home, "Library", "Logs", "Cherry Studio") {
		t.Fatalf("darwin logs = %s", macLogs)
	}
	linuxLogs := Logs(Linux, home, map[string]string{"XDG_CONFIG_HOME": "/home/demo/.config"})
	if linuxLogs != filepath.Join("/home/demo/.config", "Cherry Studio", "logs") {
		t.Fatalf("linux logs = %s", linuxLogs)
	}
}

func TestDatabaseCandidatesPreferDataDirectory(t *testing.T) {
	root := t.TempDir()
	dataDB := filepath.Join(root, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(dataDB), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dataDB, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	candidates := DatabaseCandidates(root)
	if len(candidates) != 1 || candidates[0] != dataDB {
		t.Fatalf("candidates = %+v", candidates)
	}
}
