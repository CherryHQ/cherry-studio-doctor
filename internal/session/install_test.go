package session

import (
	"archive/zip"
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/migrationchain"
	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
)

func requireInstallDarwin(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("automatic app installation tests require macOS")
	}
	for _, tool := range []string{"plutil", "codesign", "pgrep"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not available")
		}
	}
}

// isolateProcessProbe prevents verify.IsAlive("", 0) from finding a real
// running Cherry Studio through pgrep during tests.
func isolateProcessProbe(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	pgrep := filepath.Join(bin, "pgrep")
	if err := os.WriteFile(pgrep, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func makeSessionBundle(t *testing.T, parent, version, identifier, script string) string {
	t.Helper()
	app := filepath.Join(parent, "Cherry Studio.app")
	if err := os.RemoveAll(app); err != nil {
		t.Fatal(err)
	}
	macOS := filepath.Join(app, "Contents", "MacOS")
	if err := os.MkdirAll(macOS, 0o755); err != nil {
		t.Fatal(err)
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>%s</string>
<key>CFBundleShortVersionString</key><string>%s</string>
<key>CFBundleExecutable</key><string>Cherry Studio</string>
<key>CFBundlePackageType</key><string>APPL</string>
</dict></plist>`, identifier, version)
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(macOS, "Cherry Studio"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	command := exec.Command("codesign", "--force", "--deep", "--sign", "-", app)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("codesign fake bundle: %v: %s", err, output)
	}
	return app
}

func zipSessionBundle(t *testing.T, app string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	err := filepath.Walk(app, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(filepath.Dir(app), path)
		if err != nil {
			return err
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(relative)
		if info.IsDir() {
			header.Name += "/"
		} else {
			header.Method = zip.Deflate
			header.SetMode(info.Mode())
		}
		entry, err := writer.CreateHeader(header)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, err = entry.Write(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func serveInstallRelease(t *testing.T, version, script string, corruptChecksum bool) string {
	t.Helper()
	build := t.TempDir()
	app := makeSessionBundle(t, build, version, "com.kangfenmao.CherryStudio", script)
	archive := zipSessionBundle(t, app)
	sum := sha512.Sum512(archive)
	encoded := base64.StdEncoding.EncodeToString(sum[:])
	if corruptChecksum {
		wrong := make([]byte, sha512.Size)
		encoded = base64.StdEncoding.EncodeToString(wrong)
	}
	filename := "Cherry-Studio-" + version + "-mac-arm64.zip"
	if runtime.GOARCH == "amd64" {
		filename = "Cherry-Studio-" + version + "-mac-x64.zip"
	}
	manifest := fmt.Sprintf(`version: %s
files:
  - url: %s
    sha512: %s
    size: %d
path: %s
sha512: %s
`, version, filename, encoded, len(archive), filename, encoded)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/latest-mac.yml":
			_, _ = writer.Write([]byte(manifest))
		case "/" + filename:
			_, _ = writer.Write(archive)
		default:
			http.NotFound(writer, request)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func installTestUserData(t *testing.T) string {
	t.Helper()
	userData := t.TempDir()
	dbPath := filepath.Join(userData, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	handle := openSessionTestDB(t, dbPath)
	if _, err := handle.SQL.Exec("CREATE TABLE probe (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	handle.Close()
	return userData
}

func newInstallSession(t *testing.T, userData, executable, migrations, feed string) *Session {
	t.Helper()
	s, err := New(Config{
		Platform:      paths.Darwin,
		Home:          t.TempDir(),
		Env:           map[string]string{},
		UserData:      userData,
		Executable:    executable,
		Migrations:    migrations,
		ReleaseFeed:   feed,
		SessionDir:    filepath.Join(t.TempDir(), "doctor-session"),
		VerifySeconds: 1,
		SkipBootCheck: true,
		Headless:      true,
		Locale:        "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestInstallRepairsCorruptVersionMetadata(t *testing.T) {
	requireInstallDarwin(t)
	isolateProcessProbe(t)
	root := t.TempDir()
	applications := filepath.Join(root, "Applications")
	if err := os.MkdirAll(applications, 0o755); err != nil {
		t.Fatal(err)
	}
	oldApp := makeSessionBundle(t, applications, "2.2.7", "com.kangfenmao.CherryStudio", "echo old")
	oldExecutable := filepath.Join(oldApp, "Contents", "MacOS", "Cherry Studio")
	plist := filepath.Join(oldApp, "Contents", "Info.plist")
	damaged := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.kangfenmao.CherryStudio</string>
<key>CFBundleShortVersionString</key><string>broken</string>
<key>CFBundleExecutable</key><string>Cherry Studio</string>
</dict></plist>`
	if err := os.WriteFile(plist, []byte(damaged), 0o644); err != nil {
		t.Fatal(err)
	}
	feed := serveInstallRelease(t, "2.2.8", "sleep 2", false)
	userData := installTestUserData(t)
	s := newInstallSession(t, userData, oldExecutable, "", feed)
	if err := s.Prepare(t.Context(), false); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	snapshot := s.Snapshot()
	if snapshot.Phase != PhaseReady || !snapshot.ModelFree || snapshot.Install == nil {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.Install.Error != "" || snapshot.Install.Version != "2.2.8" || snapshot.Install.Reason != "version-metadata-corrupt" {
		t.Fatalf("install = %+v", snapshot.Install)
	}
	if err := s.Start(t.Context(), StartRequest{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	snapshot = s.Snapshot()
	if snapshot.Phase != PhaseSucceeded || snapshot.Outcome != "succeeded" || !snapshot.CanRollback {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.Install == nil || !snapshot.Install.Installed || snapshot.Install.Version != "2.2.8" {
		t.Fatalf("install = %+v", snapshot.Install)
	}
	if err := s.Cleanup(false); err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	entries, err := os.ReadDir(applications)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "doctor-backup") {
			t.Fatalf("previous app backup was not cleaned: %s", entry.Name())
		}
	}
	output, err := exec.Command("plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", filepath.Join(oldApp, "Contents", "Info.plist")).Output()
	if err != nil || strings.TrimSpace(string(output)) != "2.2.8" {
		t.Fatalf("installed version = %q, err = %v", output, err)
	}
}

func TestInstallForMigrationAheadRecordsNewerApp(t *testing.T) {
	requireInstallDarwin(t)
	isolateProcessProbe(t)
	root := t.TempDir()
	applications := filepath.Join(root, "Applications")
	if err := os.MkdirAll(applications, 0o755); err != nil {
		t.Fatal(err)
	}
	oldApp := makeSessionBundle(t, applications, "2.2.7", "com.kangfenmao.CherryStudio", "echo old")
	oldExecutable := filepath.Join(oldApp, "Contents", "MacOS", "Cherry Studio")
	folder := filepath.Join(root, "migrations")
	writeBundledChain(t, folder, []sessionTestMigration{
		{tag: "0000_probe", when: 1700000000000, sql: "CREATE TABLE probe (id INTEGER PRIMARY KEY);"},
	})
	entries, err := migrationchain.Load(folder)
	if err != nil {
		t.Fatal(err)
	}
	userData := installTestUserData(t)
	dbPath := filepath.Join(userData, "Data", "cherrystudio.sqlite")
	handle := openSessionTestDB(t, dbPath)
	createSessionLedger(t, handle, entries[0].Hash, "future-migration-hash")
	handle.Close()

	feed := serveInstallRelease(t, "2.2.8", "sleep 2", false)
	s := newInstallSession(t, userData, oldExecutable, folder, feed)
	if err := s.Prepare(t.Context(), false); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	snapshot := s.Snapshot()
	if snapshot.Install == nil || snapshot.Install.Error != "" || snapshot.Install.Reason != "migration-ahead" {
		t.Fatalf("install = %+v", snapshot.Install)
	}
	if snapshot.Install.CurrentVersion != "2.2.7" || snapshot.Install.Version != "2.2.8" {
		t.Fatalf("install versions = %+v", snapshot.Install)
	}
	if err := s.Start(t.Context(), StartRequest{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	snapshot = s.Snapshot()
	if snapshot.Phase != PhaseSucceeded || snapshot.Outcome != "succeeded" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	read := openSessionTestDB(t, dbPath)
	defer read.Close()
	var count int
	if err := read.SQL.QueryRow("SELECT COUNT(*) FROM __drizzle_migrations").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("ledger rows = %d, want untouched 2", count)
	}
}

func TestInstallRollsBackWhenNewAppExits(t *testing.T) {
	requireInstallDarwin(t)
	isolateProcessProbe(t)
	root := t.TempDir()
	applications := filepath.Join(root, "Applications")
	if err := os.MkdirAll(applications, 0o755); err != nil {
		t.Fatal(err)
	}
	oldApp := makeSessionBundle(t, applications, "2.2.7", "com.kangfenmao.CherryStudio", "echo old")
	oldExecutable := filepath.Join(oldApp, "Contents", "MacOS", "Cherry Studio")
	if err := os.Chmod(oldExecutable, 0o644); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(oldApp, "Contents", "old-marker")
	if err := os.WriteFile(marker, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	feed := serveInstallRelease(t, "2.2.8", "exit 1", false)
	userData := installTestUserData(t)
	s := newInstallSession(t, userData, oldExecutable, "", feed)
	if err := s.Prepare(t.Context(), false); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if err := s.Start(t.Context(), StartRequest{}); err == nil {
		t.Fatal("expected startup verification failure")
	}
	snapshot := s.Snapshot()
	if snapshot.Phase != PhaseFailed || snapshot.FailureKind != "not-applied" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if !strings.Contains(snapshot.FailureDetail, "previous app was restored") {
		t.Fatalf("failureDetail = %q", snapshot.FailureDetail)
	}
	if snapshot.CanRollback {
		t.Fatalf("rollback should not be offered after automatic restore: %+v", snapshot)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("old app marker missing after rollback: %v", err)
	}
	output, err := exec.Command("plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", filepath.Join(oldApp, "Contents", "Info.plist")).Output()
	if err != nil || strings.TrimSpace(string(output)) != "2.2.7" {
		t.Fatalf("restored version = %q, err = %v", output, err)
	}
	entries, err := os.ReadDir(applications)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "Cherry Studio.app" {
			t.Fatalf("leftover entry after rollback: %s", entry.Name())
		}
	}
}

func TestInstallRejectsChecksumMismatch(t *testing.T) {
	requireInstallDarwin(t)
	isolateProcessProbe(t)
	root := t.TempDir()
	applications := filepath.Join(root, "Applications")
	if err := os.MkdirAll(applications, 0o755); err != nil {
		t.Fatal(err)
	}
	oldApp := makeSessionBundle(t, applications, "2.2.7", "com.kangfenmao.CherryStudio", "echo old")
	oldExecutable := filepath.Join(oldApp, "Contents", "MacOS", "Cherry Studio")
	if err := os.Chmod(oldExecutable, 0o644); err != nil {
		t.Fatal(err)
	}
	feed := serveInstallRelease(t, "2.2.8", "sleep 2", true)
	userData := installTestUserData(t)
	s := newInstallSession(t, userData, oldExecutable, "", feed)
	if err := s.Prepare(t.Context(), false); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if snapshot := s.Snapshot(); snapshot.Install == nil || snapshot.Install.Error != "" {
		t.Fatalf("install plan = %+v", snapshot.Install)
	}
	if err := s.Start(t.Context(), StartRequest{}); err == nil {
		t.Fatal("expected checksum failure")
	}
	snapshot := s.Snapshot()
	if snapshot.Phase != PhaseFailed || snapshot.FailureKind != "not-applied" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if !strings.Contains(snapshot.FailureDetail, "SHA-512") {
		t.Fatalf("failureDetail = %q", snapshot.FailureDetail)
	}
	output, err := exec.Command("plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", filepath.Join(oldApp, "Contents", "Info.plist")).Output()
	if err != nil || strings.TrimSpace(string(output)) != "2.2.7" {
		t.Fatalf("app changed after checksum failure: %q err=%v", output, err)
	}
	entries, err := os.ReadDir(applications)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "Cherry Studio.app" {
			t.Fatalf("leftover entry after checksum failure: %s", entry.Name())
		}
	}
}

func TestInstallManualRollbackRestoresPreviousApp(t *testing.T) {
	requireInstallDarwin(t)
	isolateProcessProbe(t)
	root := t.TempDir()
	applications := filepath.Join(root, "Applications")
	if err := os.MkdirAll(applications, 0o755); err != nil {
		t.Fatal(err)
	}
	oldApp := makeSessionBundle(t, applications, "2.2.7", "com.kangfenmao.CherryStudio", "echo old")
	oldExecutable := filepath.Join(oldApp, "Contents", "MacOS", "Cherry Studio")
	if err := os.Chmod(oldExecutable, 0o644); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(oldApp, "Contents", "old-marker")
	if err := os.WriteFile(marker, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	feed := serveInstallRelease(t, "2.2.8", "sleep 2", false)
	userData := installTestUserData(t)
	s := newInstallSession(t, userData, oldExecutable, "", feed)
	if err := s.Prepare(t.Context(), false); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if err := s.Start(t.Context(), StartRequest{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if snapshot := s.Snapshot(); snapshot.Phase != PhaseSucceeded {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if err := s.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if snapshot := s.Snapshot(); snapshot.Phase != PhaseRolledBack {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("old app marker missing after rollback: %v", err)
	}
	output, err := exec.Command("plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", filepath.Join(oldApp, "Contents", "Info.plist")).Output()
	if err != nil || strings.TrimSpace(string(output)) != "2.2.7" {
		t.Fatalf("restored version = %q, err = %v", output, err)
	}
	entries, err := os.ReadDir(applications)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "Cherry Studio.app" {
		t.Fatalf("leftover entries after rollback: %+v", entries)
	}
}

func TestInstallFeedFailureDoesNotModifyApp(t *testing.T) {
	requireInstallDarwin(t)
	isolateProcessProbe(t)
	root := t.TempDir()
	applications := filepath.Join(root, "Applications")
	if err := os.MkdirAll(applications, 0o755); err != nil {
		t.Fatal(err)
	}
	oldApp := makeSessionBundle(t, applications, "2.2.7", "com.kangfenmao.CherryStudio", "echo old")
	oldExecutable := filepath.Join(oldApp, "Contents", "MacOS", "Cherry Studio")
	if err := os.WriteFile(filepath.Join(oldApp, "Contents", "Info.plist"), []byte(`bad`), 0o644); err != nil {
		t.Fatal(err)
	}
	userData := installTestUserData(t)
	s := newInstallSession(t, userData, oldExecutable, "", "http://127.0.0.1:1")
	if err := s.Prepare(t.Context(), false); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	snapshot := s.Snapshot()
	if snapshot.Install == nil || snapshot.Install.Error == "" {
		t.Fatalf("expected install plan error, got %+v", snapshot.Install)
	}
	if err := s.Start(t.Context(), StartRequest{}); err == nil {
		t.Fatal("expected start failure for an unavailable feed")
	}
	snapshot = s.Snapshot()
	if snapshot.Phase != PhaseFailed || snapshot.FailureKind != "not-applied" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	entries, err := os.ReadDir(applications)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "Cherry Studio.app" {
		t.Fatalf("app directory changed: %+v", entries)
	}
}
