// Package appinstall resolves, downloads, verifies, and swaps a published
// Cherry Studio release when the installed app is missing, damaged, or older
// than the database it must open.
package appinstall

import (
	"archive/zip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultFeed = "https://releases.cherry-ai.com"
	// maxMetadataBytes and maxPackageBytes bound feed input so a bad feed cannot
	// exhaust memory or fill the disk.
	maxMetadataBytes = 2 << 20
	maxPackageBytes  = int64(4) << 30
	maxUnpackedBytes = int64(4) << 30
	maxZipEntries    = 200000

	bundleID       = "com.kangfenmao.CherryStudio"
	bundleExecName = "Cherry Studio"
)

type File struct {
	URL    string `json:"url"`
	SHA512 string `json:"sha512"`
	Size   int64  `json:"size"`
}

type Manifest struct {
	Version string
	File    File
}

type Local struct {
	Executable string `json:"executable"`
	AppPath    string `json:"appPath"`
	Version    string `json:"version,omitempty"`
	Problem    string `json:"problem,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

type Plan struct {
	Feed           string `json:"feed"`
	Target         string `json:"target"`
	Executable     string `json:"executable"`
	CurrentVersion string `json:"currentVersion,omitempty"`
	Version        string `json:"version,omitempty"`
	URL            string `json:"url,omitempty"`
	SHA512         string `json:"sha512,omitempty"`
	Size           int64  `json:"size,omitempty"`
	Reason         string `json:"reason,omitempty"`
	Error          string `json:"error,omitempty"`
}

type ResolveOptions struct {
	Feed         string
	Executable   string
	Platform     string
	Arch         string
	RequireNewer bool
}

type Downloaded struct {
	Path   string
	Size   int64
	SHA512 string
}

type Installed struct {
	AppPath         string `json:"appPath"`
	Executable      string `json:"executable"`
	Version         string `json:"version"`
	PreviousVersion string `json:"previousVersion,omitempty"`
	BackupPath      string `json:"backupPath,omitempty"`
	HadPrevious     bool   `json:"hadPrevious"`
}

// Inspect reads the installed bundle without changing it. The returned Problem
// is empty when the executable and its bundle metadata look usable.
func Inspect(executable string) Local {
	local := resolveLocal(executable, runtime.GOOS)
	if local.Problem != "" {
		return local
	}
	plist := filepath.Join(local.AppPath, "Contents", "Info.plist")
	version, err := plistString(plist, "CFBundleShortVersionString")
	if err != nil || !validVersion(version) {
		local.Problem = "version-metadata-corrupt"
		if err != nil {
			local.Detail = err.Error()
		} else {
			local.Detail = "CFBundleShortVersionString is missing or invalid"
		}
		return local
	}
	id, err := plistString(plist, "CFBundleIdentifier")
	if err != nil || id != bundleID {
		local.Problem = "version-metadata-corrupt"
		local.Detail = "CFBundleIdentifier is " + strconv.Quote(id)
		return local
	}
	info, err := os.Stat(local.Executable)
	if err != nil {
		local.Problem = "executable-missing"
		local.Detail = err.Error()
		return local
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		local.Problem = "executable-not-runnable"
		local.Detail = "the app executable is not a runnable file"
		return local
	}
	local.Version = version
	return local
}

func resolveLocal(executable, goos string) Local {
	if goos != "darwin" {
		return Local{
			Executable: executable,
			Problem:    "unsupported-platform",
			Detail:     "automatic installation is currently supported on macOS only",
		}
	}
	app := "/Applications/Cherry Studio.app"
	if executable != "" {
		slashed := filepath.ToSlash(executable)
		index := strings.Index(slashed, ".app/Contents/MacOS/")
		if index < 0 {
			return Local{Executable: executable, Problem: "unsupported-layout", Detail: "the executable is not inside a Cherry Studio.app bundle"}
		}
		app = filepath.FromSlash(slashed[:index+4])
	}
	absolute, err := filepath.Abs(app)
	if err != nil {
		return Local{Executable: executable, AppPath: app, Problem: "unsupported-layout", Detail: err.Error()}
	}
	exe := filepath.Join(absolute, "Contents", "MacOS", bundleExecName)
	if info, err := os.Stat(absolute); err != nil || !info.IsDir() {
		return Local{Executable: exe, AppPath: absolute, Problem: "bundle-missing"}
	}
	return Local{Executable: exe, AppPath: absolute}
}

// Resolve locates the local bundle, fetches the release manifest, and selects
// the matching platform archive. It never downloads the archive itself.
func Resolve(ctx context.Context, options ResolveOptions) Plan {
	local := Inspect(options.Executable)
	plan := Plan{
		Feed:           strings.TrimRight(options.Feed, "/"),
		Target:         local.AppPath,
		Executable:     local.Executable,
		CurrentVersion: local.Version,
		Reason:         local.Problem,
	}
	if local.Problem == "unsupported-platform" || local.Problem == "unsupported-layout" {
		plan.Error = local.Detail
		return plan
	}
	if plan.Feed == "" {
		plan.Feed = DefaultFeed
	}
	platform := options.Platform
	if platform == "" {
		platform = runtime.GOOS
	}
	if platform != "darwin" {
		plan.Error = "automatic installation is currently supported on macOS only"
		return plan
	}
	arch := options.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}
	manifest, err := fetchManifest(ctx, plan.Feed, platform, arch)
	if err != nil {
		plan.Error = err.Error()
		return plan
	}
	plan.Version = manifest.Version
	plan.URL = manifest.File.URL
	plan.SHA512 = manifest.File.SHA512
	plan.Size = manifest.File.Size
	if options.RequireNewer {
		if local.Version == "" {
			// A damaged bundle can no longer report its version; reinstalling the
			// latest published build is still the only deterministic recovery.
			return plan
		}
		if compareVersions(manifest.Version, local.Version) <= 0 {
			plan.Error = fmt.Sprintf(
				"the database needs a newer Cherry Studio, but the latest published version is %s and the installed version is %s",
				manifest.Version, local.Version)
			return plan
		}
	}
	return plan
}

func fetchManifest(ctx context.Context, feed, platform, arch string) (Manifest, error) {
	assetArch, ok := map[string]string{"arm64": "arm64", "amd64": "x64"}[arch]
	if !ok {
		return Manifest{}, fmt.Errorf("unsupported macOS architecture: %s", arch)
	}
	base, err := validateURL(feed)
	if err != nil {
		return Manifest{}, err
	}
	name := "latest.yml"
	if platform == "darwin" {
		name = "latest-mac.yml"
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String()+"/"+name, nil)
	if err != nil {
		return Manifest{}, err
	}
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: secureRedirect}
	response, err := client.Do(request)
	if err != nil {
		return Manifest{}, fmt.Errorf("could not read the release feed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Manifest{}, fmt.Errorf("release feed returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxMetadataBytes+1))
	if err != nil {
		return Manifest{}, err
	}
	if len(data) > maxMetadataBytes {
		return Manifest{}, errors.New("release metadata is too large")
	}
	version, files, err := parseManifest(data)
	if err != nil {
		return Manifest{}, err
	}
	expected := "-mac-" + assetArch + ".zip"
	manifest := Manifest{Version: version}
	for _, file := range files {
		if strings.HasSuffix(file.URL, expected) {
			manifest.File = file
			break
		}
	}
	if manifest.File.URL == "" {
		return Manifest{}, fmt.Errorf("the release feed has no %s archive", expected)
	}
	if !isSafeAssetName(manifest.File.URL) {
		return Manifest{}, errors.New("release archive name is unsafe")
	}
	if manifest.File.Size <= 0 || manifest.File.Size > maxPackageBytes {
		return Manifest{}, errors.New("release archive size is invalid")
	}
	digest, err := base64.StdEncoding.DecodeString(manifest.File.SHA512)
	if err != nil || len(digest) != sha512.Size {
		return Manifest{}, errors.New("release archive SHA-512 is invalid")
	}
	return manifest, nil
}

// parseManifest reads the subset of electron-builder's simple YAML metadata
// that is needed: the top-level version and files entries.
func parseManifest(data []byte) (string, []File, error) {
	version := ""
	var files []File
	inFiles := false
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "-")
		if !indented {
			inFiles = strings.HasPrefix(line, "files:")
			if key, value, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(key) == "version" {
				version = strings.Trim(strings.TrimSpace(value), `"'`)
			}
			continue
		}
		if !inFiles {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") {
			files = append(files, File{})
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
		}
		if len(files) == 0 {
			continue
		}
		key, value, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		current := &files[len(files)-1]
		switch strings.TrimSpace(key) {
		case "url":
			current.URL = value
		case "sha512":
			current.SHA512 = value
		case "size":
			if size, err := strconv.ParseInt(value, 10, 64); err == nil {
				current.Size = size
			}
		}
	}
	if version == "" {
		return "", nil, errors.New("release metadata has no version")
	}
	if !validVersion(version) {
		return "", nil, errors.New("release metadata has an invalid version")
	}
	return version, files, nil
}

func validateURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil {
		return nil, fmt.Errorf("invalid release feed: %w", err)
	}
	if parsed.User != nil {
		return nil, errors.New("release feed must not contain credentials")
	}
	host := parsed.Hostname()
	loopback := host == "127.0.0.1" || host == "localhost" || host == "::1"
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && loopback) {
		return nil, errors.New("release feed must use HTTPS (except loopback test feeds)")
	}
	if parsed.Host == "" {
		return nil, errors.New("release feed is missing a host")
	}
	return parsed, nil
}

func secureRedirect(request *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	_, err := validateURL(request.URL.String())
	return err
}

func isSafeAssetName(name string) bool {
	return name != "" && !strings.ContainsAny(name, `/\`) && !strings.Contains(name, "..") &&
		filepath.Base(name) == name
}

// Download fetches and verifies the archive. A failed download or checksum
// check leaves no partial file behind.
func Download(ctx context.Context, feed string, file File, directory string) (Downloaded, error) {
	if !isSafeAssetName(file.URL) {
		return Downloaded{}, errors.New("release archive name is unsafe")
	}
	base, err := validateURL(feed)
	if err != nil {
		return Downloaded{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String()+"/"+file.URL, nil)
	if err != nil {
		return Downloaded{}, err
	}
	client := &http.Client{CheckRedirect: secureRedirect}
	response, err := client.Do(request)
	if err != nil {
		return Downloaded{}, fmt.Errorf("download failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Downloaded{}, fmt.Errorf("download returned HTTP %d", response.StatusCode)
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return Downloaded{}, err
	}
	part, err := os.CreateTemp(directory, "cherry-studio-*.part")
	if err != nil {
		return Downloaded{}, err
	}
	partPath := part.Name()
	cleanup := true
	defer func() {
		part.Close()
		if cleanup {
			_ = os.Remove(partPath)
		}
	}()
	hash := sha512.New()
	written, copyErr := io.Copy(io.MultiWriter(part, hash), io.LimitReader(response.Body, maxPackageBytes+1))
	if copyErr != nil {
		return Downloaded{}, copyErr
	}
	if written > maxPackageBytes {
		return Downloaded{}, errors.New("release archive is too large")
	}
	if err := part.Sync(); err != nil {
		return Downloaded{}, err
	}
	if err := part.Close(); err != nil {
		return Downloaded{}, err
	}
	if file.Size > 0 && written != file.Size {
		return Downloaded{}, fmt.Errorf("release archive size mismatch: got %d, want %d", written, file.Size)
	}
	actual := base64.StdEncoding.EncodeToString(hash.Sum(nil))
	if actual != file.SHA512 {
		return Downloaded{}, errors.New("release archive SHA-512 does not match the release feed")
	}
	final := filepath.Join(directory, filepath.Base(file.URL))
	if err := os.Rename(partPath, final); err != nil {
		return Downloaded{}, err
	}
	cleanup = false
	return Downloaded{Path: final, Size: written, SHA512: actual}, nil
}

// Install extracts the archive into a staging folder next to the target bundle
// and swaps it into place. If any step fails, the previous bundle is left in
// place; Undo restores it after a failed startup verification.
func Install(ctx context.Context, archivePath, expectedVersion, targetApp, targetExecutable string) (*Installed, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("automatic installation is currently supported on macOS only")
	}
	if targetApp == "" || !strings.HasSuffix(targetApp, ".app") {
		return nil, errors.New("the target is not a Cherry Studio.app bundle")
	}
	parent := filepath.Dir(targetApp)
	if info, err := os.Stat(parent); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("the app installation folder is not available")
	}
	previousVersion := Inspect(targetExecutable).Version
	stage, err := os.MkdirTemp(parent, ".cherry-studio-doctor-stage-")
	if err != nil {
		return nil, fmt.Errorf("cannot write to the app installation folder: %w", err)
	}
	defer os.RemoveAll(stage)
	stagedApp, err := extractZip(archivePath, stage)
	if err != nil {
		return nil, err
	}
	if err := validateBundle(ctx, stagedApp, expectedVersion); err != nil {
		return nil, err
	}
	backup := ""
	hadPrevious := false
	if _, err := os.Lstat(targetApp); err == nil {
		backup = filepath.Join(parent, fmt.Sprintf(".%s.doctor-backup-%d", filepath.Base(targetApp), time.Now().UnixNano()))
		if err := os.Rename(targetApp, backup); err != nil {
			return nil, fmt.Errorf("could not back up the installed app: %w", err)
		}
		hadPrevious = true
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.Rename(stagedApp, targetApp); err != nil {
		if hadPrevious {
			_ = os.Rename(backup, targetApp)
		}
		return nil, fmt.Errorf("could not install the downloaded app: %w", err)
	}
	return &Installed{
		AppPath:         targetApp,
		Executable:      filepath.Join(targetApp, "Contents", "MacOS", bundleExecName),
		Version:         expectedVersion,
		PreviousVersion: previousVersion,
		BackupPath:      backup,
		HadPrevious:     hadPrevious,
	}, nil
}

// Undo removes the newly installed bundle and puts the previous bundle back.
// It is safe to call after a partially completed install.
func (installed *Installed) Undo() error {
	if installed == nil || installed.AppPath == "" {
		return errors.New("no app installation to undo")
	}
	parent := filepath.Dir(installed.AppPath)
	removed := ""
	if _, err := os.Lstat(installed.AppPath); err == nil {
		removed = filepath.Join(parent, fmt.Sprintf(".%s.doctor-removed-%d", filepath.Base(installed.AppPath), time.Now().UnixNano()))
		if err := os.Rename(installed.AppPath, removed); err != nil {
			return fmt.Errorf("could not remove the installed app: %w", err)
		}
	}
	if installed.HadPrevious {
		if err := os.Rename(installed.BackupPath, installed.AppPath); err != nil {
			if removed != "" {
				_ = os.Rename(removed, installed.AppPath)
			}
			return fmt.Errorf("could not restore the previous app: %w", err)
		}
		installed.BackupPath = ""
		installed.HadPrevious = false
	}
	if removed != "" {
		_ = os.RemoveAll(removed)
	}
	return nil
}

// DiscardBackup removes the moved-aside previous bundle after the repaired app
// has been verified and the session is finalized.
func (installed *Installed) DiscardBackup() error {
	if installed == nil || !installed.HadPrevious || installed.BackupPath == "" {
		return nil
	}
	if err := os.RemoveAll(installed.BackupPath); err != nil {
		return err
	}
	installed.BackupPath = ""
	installed.HadPrevious = false
	return nil
}

func validateBundle(ctx context.Context, appPath, expectedVersion string) error {
	plist := filepath.Join(appPath, "Contents", "Info.plist")
	version, err := plistString(plist, "CFBundleShortVersionString")
	if err != nil {
		return fmt.Errorf("downloaded app version metadata is unreadable: %w", err)
	}
	if expectedVersion != "" && version != expectedVersion {
		return fmt.Errorf("downloaded app version is %s, expected %s", version, expectedVersion)
	}
	id, err := plistString(plist, "CFBundleIdentifier")
	if err != nil || id != bundleID {
		return fmt.Errorf("downloaded app bundle identifier is %q", id)
	}
	executable := filepath.Join(appPath, "Contents", "MacOS", bundleExecName)
	info, err := os.Stat(executable)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return errors.New("downloaded app has no runnable executable")
	}
	command := exec.CommandContext(ctx, "codesign", "--verify", "--deep", "--strict", appPath)
	if output, err := command.CombinedOutput(); err != nil {
		detail := strings.TrimSpace(string(output))
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("downloaded app signature verification failed: %s", detail)
	}
	return nil
}

func extractZip(archivePath, stage string) (string, error) {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", fmt.Errorf("downloaded archive is not a valid ZIP: %w", err)
	}
	defer reader.Close()
	if len(reader.File) > maxZipEntries {
		return "", errors.New("downloaded archive contains too many entries")
	}
	rootName := bundleExecName + ".app"
	rootPath := filepath.Join(stage, rootName)
	var total int64
	for _, entry := range reader.File {
		name := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(entry.Name)), "./")
		if name == "." || name == "" {
			continue
		}
		if strings.HasPrefix(name, "__MACOSX/") || filepath.Base(name) == ".DS_Store" {
			continue
		}
		if name != rootName && !strings.HasPrefix(name, rootName+"/") {
			return "", fmt.Errorf("downloaded archive contains an unexpected entry: %s", entry.Name)
		}
		target, err := safeJoin(stage, name)
		if err != nil {
			return "", err
		}
		mode := entry.Mode()
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return "", err
			}
			continue
		}
		total += int64(entry.UncompressedSize64)
		if total > maxUnpackedBytes {
			return "", errors.New("downloaded archive expands beyond the safety limit")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return "", err
		}
		source, err := entry.Open()
		if err != nil {
			return "", err
		}
		if mode&os.ModeSymlink != 0 {
			link, readErr := io.ReadAll(io.LimitReader(source, 4096))
			source.Close()
			if readErr != nil {
				return "", readErr
			}
			linkText := string(link)
			if filepath.IsAbs(linkText) || !withinRoot(stage, filepath.Join(filepath.Dir(target), linkText)) {
				return "", fmt.Errorf("downloaded archive has an unsafe symlink: %s", entry.Name)
			}
			if err := os.Symlink(linkText, target); err != nil {
				return "", err
			}
			continue
		}
		permissions := mode.Perm()
		if permissions == 0 {
			permissions = 0o644
		}
		output, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, permissions)
		if err != nil {
			source.Close()
			return "", err
		}
		_, copyErr := io.Copy(output, source)
		closeErr := output.Close()
		source.Close()
		if copyErr != nil {
			return "", copyErr
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	if _, err := os.Stat(filepath.Join(rootPath, "Contents", "Info.plist")); err != nil {
		return "", errors.New("downloaded archive does not contain Cherry Studio.app")
	}
	return rootPath, nil
}

func safeJoin(root, name string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(name))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("archive entry escapes the install folder: %s", name)
	}
	target := filepath.Join(root, clean)
	if !withinRoot(root, target) {
		return "", fmt.Errorf("archive entry escapes the install folder: %s", name)
	}
	return target, nil
}

func withinRoot(root, target string) bool {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	return absTarget == absRoot || strings.HasPrefix(absTarget, absRoot+string(filepath.Separator))
}

func plistString(path, key string) (string, error) {
	command := exec.Command("plutil", "-extract", key, "raw", "-o", "-", path)
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("could not read %s from %s: %w", key, filepath.Base(path), err)
	}
	return strings.TrimSpace(string(output)), nil
}

func validVersion(version string) bool {
	base := strings.SplitN(version, "-", 2)[0]
	parts := strings.Split(base, ".")
	if len(parts) < 3 {
		return false
	}
	for _, part := range parts[:3] {
		if part == "" {
			return false
		}
		if _, err := strconv.Atoi(part); err != nil {
			return false
		}
	}
	return true
}

func compareVersions(left, right string) int {
	parse := func(version string) ([3]int, string) {
		var numbers [3]int
		parts := strings.SplitN(version, "-", 2)
		segments := strings.Split(parts[0], ".")
		for index := 0; index < 3 && index < len(segments); index++ {
			numbers[index], _ = strconv.Atoi(segments[index])
		}
		prerelease := ""
		if len(parts) == 2 {
			prerelease = parts[1]
		}
		return numbers, prerelease
	}
	a, aPre := parse(left)
	b, bPre := parse(right)
	for index := 0; index < 3; index++ {
		if a[index] != b[index] {
			if a[index] < b[index] {
				return -1
			}
			return 1
		}
	}
	switch {
	case aPre == bPre:
		return 0
	case aPre == "":
		return 1
	case bPre == "":
		return -1
	case aPre < bPre:
		return -1
	default:
		return 1
	}
}
