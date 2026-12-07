//go:build !windows

package userbackup

// probeLiveSwaps is a no-op outside Windows: POSIX allows renaming a file that
// another process has open, so only Windows needs the exclusive-open probe.
func probeLiveSwaps([]swap) error { return nil }
