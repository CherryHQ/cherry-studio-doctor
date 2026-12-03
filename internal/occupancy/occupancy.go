package occupancy

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/proc"
)

// Process is one OS process that either holds the database open or looks like a
// leftover Cherry Studio instance.
type Process struct {
	PID    int    `json:"pid"`
	Name   string `json:"name,omitempty"`
	Path   string `json:"path,omitempty"`
	Owner  string `json:"owner,omitempty"`
	Write  bool   `json:"write,omitempty"`
	Cherry bool   `json:"cherry"`
}

// View separates processes that hold the database from other Cherry Studio
// processes that should be cleaned up before the app is relaunched.
type View struct {
	Holders  []Process `json:"holders"`
	Residual []Process `json:"residual,omitempty"`
	// Partial reports that this platform cannot attribute open files to
	// processes, so holders may be incomplete.
	Partial bool `json:"partial,omitempty"`
	// Blocked reports that a holder outside Cherry Studio cannot be ended by
	// Doctor, so cleanup cannot release the database.
	Blocked bool `json:"blocked,omitempty"`
}

type Options struct {
	DBPath     string
	Executable string
	Exclude    []int
}

func Inspect(options Options) View {
	view := View{}
	excluded := map[int]bool{os.Getpid(): true}
	for _, pid := range options.Exclude {
		excluded[pid] = true
	}
	paths := []string{options.DBPath}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(options.DBPath + suffix); err == nil {
			paths = append(paths, options.DBPath+suffix)
		}
	}

	seen := map[int]bool{}
	if raw, err := holders(paths); err != nil {
		// Only a failed holder scan makes attribution unreliable; a failed
		// process scan merely hides residual entries.
		view.Partial = true
	} else {
		for _, entry := range raw {
			if entry.PID <= 1 || excluded[entry.PID] || seen[entry.PID] {
				continue
			}
			entry.Cherry = IsCherry(options.Executable, entry.Path, entry.Name)
			seen[entry.PID] = true
			view.Holders = append(view.Holders, entry)
		}
	}

	if all, err := processes(); err == nil {
		for _, entry := range all {
			if entry.PID <= 1 || excluded[entry.PID] || seen[entry.PID] {
				continue
			}
			if !IsCherry(options.Executable, entry.Path, entry.Name) {
				continue
			}
			// Residual entries are Cherry processes by construction; the flag
			// lets TerminateTargets accept them like holders.
			entry.Cherry = true
			seen[entry.PID] = true
			view.Residual = append(view.Residual, entry)
		}
	}

	sort.Slice(view.Holders, func(left, right int) bool { return view.Holders[left].PID < view.Holders[right].PID })
	sort.Slice(view.Residual, func(left, right int) bool { return view.Residual[left].PID < view.Residual[right].PID })
	view.Blocked = len(ForeignHolders(view)) > 0
	return view
}

// IsCherry recognizes the main app and its helper processes by executable path
// or binary name, and refuses anything that belongs to Doctor itself.
func IsCherry(executable, path, name string) bool {
	if path != "" && executable != "" && samePath(path, executable) {
		return true
	}
	for _, value := range []string{path, name} {
		lower := strings.ToLower(strings.TrimSpace(value))
		if lower == "" {
			continue
		}
		if strings.Contains(lower, "cherry-studio-doctor") || strings.Contains(lower, "cherry studio doctor") {
			return false
		}
		base := strings.TrimSuffix(filepath.Base(lower), ".exe")
		switch base {
		case "cherry studio", "cherry-studio", "cherrystudio":
			return true
		}
	}
	lower := strings.ToLower(path)
	return strings.Contains(lower, "cherry studio.app/contents/") ||
		strings.Contains(lower, "/cherry studio/cherry studio")
}

func samePath(left, right string) bool {
	if left == right {
		return true
	}
	leftPath, leftErr := filepath.EvalSymlinks(left)
	rightPath, rightErr := filepath.EvalSymlinks(right)
	return leftErr == nil && rightErr == nil && leftPath == rightPath
}

// Owned reports whether Doctor may signal this process. System processes other
// than the current user are listed but never touched.
func Owned(entry Process) bool {
	if entry.Owner == "" {
		return true
	}
	if entry.Owner == strconv.Itoa(os.Getuid()) {
		return true
	}
	current, err := user.Current()
	if err != nil {
		return false
	}
	return strings.EqualFold(current.Username, entry.Owner) ||
		strings.EqualFold(filepath.Base(current.Username), entry.Owner)
}

// TerminateTargets returns the processes Doctor would end, excluding foreign
// holders that the user must close manually.
func TerminateTargets(view View, residual bool) []Process {
	seen := map[int]bool{}
	var targets []Process
	add := func(entry Process) {
		if seen[entry.PID] || !entry.Cherry || !Owned(entry) {
			return
		}
		seen[entry.PID] = true
		targets = append(targets, entry)
	}
	for _, entry := range view.Holders {
		add(entry)
	}
	if residual {
		for _, entry := range view.Residual {
			add(entry)
		}
	}
	return targets
}

// ForeignHolders returns holders that cannot be ended by Doctor.
func ForeignHolders(view View) []Process {
	var foreign []Process
	for _, entry := range view.Holders {
		if !entry.Cherry || !Owned(entry) {
			foreign = append(foreign, entry)
		}
	}
	return foreign
}

func Label(entries []Process) string {
	var parts []string
	for _, entry := range entries {
		name := entry.Name
		if name == "" {
			name = "process"
		}
		parts = append(parts, fmt.Sprintf("%s (PID %d)", name, entry.PID))
	}
	return strings.Join(parts, ", ")
}

// Stop asks the process to exit, then forces it after the grace period. The
// process identity is checked again before each signal so a recycled PID is
// never touched.
func Stop(entry Process, grace time.Duration) (bool, error) {
	if entry.PID <= 1 {
		return false, errors.New("refusing to signal an invalid PID")
	}
	if !proc.Alive(entry.PID) {
		return false, nil
	}
	if !sameTarget(entry) {
		if !proc.Alive(entry.PID) {
			return false, nil
		}
		return false, fmt.Errorf("process %d is no longer the same Cherry Studio process", entry.PID)
	}
	if err := signal(entry.PID, false); err != nil {
		return false, err
	}
	if waitGone(entry.PID, grace) {
		return false, nil
	}
	if !sameTarget(entry) {
		if !proc.Alive(entry.PID) {
			return false, nil
		}
		return false, fmt.Errorf("process %d is no longer the same Cherry Studio process", entry.PID)
	}
	if err := signal(entry.PID, true); err != nil {
		return false, err
	}
	if waitGone(entry.PID, 3*time.Second) {
		return true, nil
	}
	return false, fmt.Errorf("process %d did not exit", entry.PID)
}

func waitGone(pid int, window time.Duration) bool {
	deadline := time.Now().Add(window)
	for time.Now().Before(deadline) {
		if !proc.Alive(pid) {
			return true
		}
		time.Sleep(200 * time.Millisecond)
	}
	return !proc.Alive(pid)
}

func sameTarget(entry Process) bool {
	current, ok := describe(entry.PID)
	if !ok {
		return false
	}
	if entry.Path != "" && current.Path != "" {
		return samePath(entry.Path, current.Path)
	}
	if entry.Name != "" && current.Name != "" {
		return strings.EqualFold(entry.Name, current.Name)
	}
	return false
}
