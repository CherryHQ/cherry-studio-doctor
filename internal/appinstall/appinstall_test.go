package appinstall

import (
	"archive/zip"
	"bytes"
	"context"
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
)

func requireDarwin(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("app bundle tests require macOS tools")
	}
	for _, tool := range []string{"plutil", "codesign"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " is not available")
		}
	}
}

func makeBundle(t *testing.T, parent, version, identifier, script string) string {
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

func zipBundle(t *testing.T, app, destination string) []byte {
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
		name := filepath.ToSlash(relative)
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name = name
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
	if destination != "" {
		if err := os.WriteFile(destination, buffer.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return buffer.Bytes()
}

func writeFeed(t *testing.T, version, filename string, archive []byte) (string, File) {
	t.Helper()
	sum := sha512.Sum512(archive)
	encoded := base64.StdEncoding.EncodeToString(sum[:])
	manifest := fmt.Sprintf(`version: %s
files:
  - url: %s
    sha512: %s
    size: %d
path: %s
sha512: %s
releaseDate: '2026-12-15T00:00:00.000Z'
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
	return server.URL, File{URL: filename, SHA512: encoded, Size: int64(len(archive))}
}

func TestInstallSwapVerifyAndRollback(t *testing.T) {
	requireDarwin(t)
	root := t.TempDir()
	applications := filepath.Join(root, "Applications")
	if err := os.MkdirAll(applications, 0o755); err != nil {
		t.Fatal(err)
	}
	oldApp := makeBundle(t, applications, "2.2.7", bundleID, "echo old")
	oldExecutable := filepath.Join(oldApp, "Contents", "MacOS", "Cherry Studio")
	build := t.TempDir()
	newApp := makeBundle(t, build, "2.2.8", bundleID, "sleep 1")
	archive := zipBundle(t, newApp, "")
	feed, file := writeFeed(t, "2.2.8", "Cherry-Studio-2.2.8-mac-arm64.zip", archive)
	arch := "arm64"
	if runtime.GOARCH == "amd64" {
		arch = "amd64"
	}

	ctx := context.Background()
	plan := Resolve(ctx, ResolveOptions{Feed: feed, Executable: oldExecutable, Platform: "darwin", Arch: arch, RequireNewer: true})
	if plan.Error != "" {
		t.Fatalf("resolve: %s", plan.Error)
	}
	if plan.Version != "2.2.8" || plan.CurrentVersion != "2.2.7" || plan.Reason != "" {
		t.Fatalf("plan = %+v", plan)
	}
	downloaded, err := Download(ctx, feed, file, filepath.Join(root, "downloads"))
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	installed, err := Install(ctx, downloaded.Path, "2.2.8", oldApp, oldExecutable)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if local := Inspect(oldExecutable); local.Version != "2.2.8" || local.Problem != "" {
		t.Fatalf("installed local = %+v", local)
	}
	if !installed.HadPrevious || installed.BackupPath == "" {
		t.Fatalf("installed = %+v", installed)
	}
	if _, err := os.Stat(installed.BackupPath); err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	if err := installed.Undo(); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if local := Inspect(oldExecutable); local.Version != "2.2.7" || local.Problem != "" {
		t.Fatalf("restored local = %+v", local)
	}
	if _, err := os.Stat(installed.BackupPath); !os.IsNotExist(err) {
		t.Fatalf("backup should have moved back: %v", err)
	}

	installed, err = Install(ctx, downloaded.Path, "2.2.8", oldApp, oldExecutable)
	if err != nil {
		t.Fatalf("reinstall: %v", err)
	}
	backupPath := installed.BackupPath
	if err := installed.DiscardBackup(); err != nil {
		t.Fatalf("discard backup: %v", err)
	}
	if _, err := os.Stat(backupPath); !os.IsNotExist(err) {
		t.Fatalf("backup still exists: %v", err)
	}
	if local := Inspect(oldExecutable); local.Version != "2.2.8" {
		t.Fatalf("final local = %+v", local)
	}
}

func TestDownloadRejectsChecksumMismatch(t *testing.T) {
	requireDarwin(t)
	root := t.TempDir()
	archive := []byte("not-the-expected-archive")
	_, file := writeFeed(t, "2.2.8", "Cherry-Studio-2.2.8-mac-arm64.zip", archive)
	file.SHA512 = base64.StdEncoding.EncodeToString(make([]byte, sha512.Size))
	dir := filepath.Join(root, "downloads")
	if _, err := Download(context.Background(), mustFeed(t, archive), file, dir); err == nil || !strings.Contains(err.Error(), "SHA-512") {
		t.Fatalf("download error = %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, entry := range entries {
		t.Fatalf("partial download left behind: %s", entry.Name())
	}
}

func mustFeed(t *testing.T, archive []byte) string {
	t.Helper()
	feed, _ := writeFeed(t, "2.2.8", "Cherry-Studio-2.2.8-mac-arm64.zip", archive)
	return feed
}

func TestInstallRejectsWrongBundleIdentifierWithoutReplacing(t *testing.T) {
	requireDarwin(t)
	root := t.TempDir()
	applications := filepath.Join(root, "Applications")
	if err := os.MkdirAll(applications, 0o755); err != nil {
		t.Fatal(err)
	}
	oldApp := makeBundle(t, applications, "2.2.7", bundleID, "echo old")
	oldExecutable := filepath.Join(oldApp, "Contents", "MacOS", "Cherry Studio")
	build := t.TempDir()
	badApp := makeBundle(t, build, "2.2.8", "com.example.other", "echo new")
	archivePath := filepath.Join(root, "bad.zip")
	zipBundle(t, badApp, archivePath)
	if _, err := Install(context.Background(), archivePath, "2.2.8", oldApp, oldExecutable); err == nil {
		t.Fatal("expected bundle identifier validation to fail")
	}
	if local := Inspect(oldExecutable); local.Version != "2.2.7" || local.Problem != "" {
		t.Fatalf("old app changed: %+v", local)
	}
}

func TestExtractZipRejectsTraversalAndUnexpectedEntries(t *testing.T) {
	root := t.TempDir()
	archivePath := filepath.Join(root, "bad.zip")
	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	entry, err := writer.Create("../escape")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = entry.Write([]byte("x"))
	_ = writer.Close()
	_ = file.Close()
	if _, err := extractZip(archivePath, filepath.Join(root, "stage")); err == nil {
		t.Fatal("expected traversal rejection")
	}

	archivePath = filepath.Join(root, "unexpected.zip")
	file, err = os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	writer = zip.NewWriter(file)
	entry, err = writer.Create("Other.app/Contents/Info.plist")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = entry.Write([]byte("x"))
	_ = writer.Close()
	_ = file.Close()
	if _, err := extractZip(archivePath, filepath.Join(root, "stage2")); err == nil {
		t.Fatal("expected unexpected entry rejection")
	}
}

func TestParseManifestAndFeedRules(t *testing.T) {
	version, files, err := parseManifest([]byte(`version: 2.2.8
files:
  - url: Cherry-Studio-2.2.8-mac-arm64.zip
    sha512: abc
    size: 12
  - url: Cherry-Studio-2.2.8-mac-x64.zip
    sha512: def
    size: 13
releaseNotes: 'version: 9.9.9 is not top level'
`))
	if err != nil {
		t.Fatal(err)
	}
	if version != "2.2.8" || len(files) != 2 || files[0].URL != "Cherry-Studio-2.2.8-mac-arm64.zip" || files[0].Size != 12 || files[1].URL != "Cherry-Studio-2.2.8-mac-x64.zip" {
		t.Fatalf("parsed version=%q files=%+v", version, files)
	}
	if _, _, err := parseManifest([]byte("version: latest\nfiles: []\n")); err == nil {
		t.Fatal("expected invalid version rejection")
	}
	for _, feed := range []string{"http://example.com", "ftp://example.com", "https://user:pass@example.com"} {
		if _, err := validateURL(feed); err == nil {
			t.Fatalf("feed %q should be rejected", feed)
		}
	}
	for _, feed := range []string{"https://releases.cherry-ai.com", "http://127.0.0.1:8080", "http://localhost:9000"} {
		if _, err := validateURL(feed); err != nil {
			t.Fatalf("feed %q should be allowed: %v", feed, err)
		}
	}
}

func TestInspectReportsDamagedBundle(t *testing.T) {
	requireDarwin(t)
	root := t.TempDir()
	app := makeBundle(t, root, "2.2.7", bundleID, "echo old")
	plist := filepath.Join(app, "Contents", "Info.plist")
	if err := os.WriteFile(plist, []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.kangfenmao.CherryStudio</string>
<key>CFBundleShortVersionString</key><string>broken</string>
</dict></plist>`), 0o644); err != nil {
		t.Fatal(err)
	}
	local := Inspect(filepath.Join(app, "Contents", "MacOS", "Cherry Studio"))
	if local.Problem != "version-metadata-corrupt" {
		t.Fatalf("local = %+v", local)
	}
	validPlist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.kangfenmao.CherryStudio</string>
<key>CFBundleShortVersionString</key><string>2.2.7</string>
</dict></plist>`
	if err := os.WriteFile(plist, []byte(validPlist), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(app, "Contents", "MacOS", "Cherry Studio")); err != nil {
		t.Fatal(err)
	}
	local = Inspect(filepath.Join(app, "Contents", "MacOS", "Cherry Studio"))
	if local.Problem != "executable-missing" {
		t.Fatalf("local = %+v", local)
	}
}
