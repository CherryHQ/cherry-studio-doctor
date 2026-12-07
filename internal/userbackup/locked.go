package userbackup

// LockedError reports a live path that another process still holds open. On
// Windows the restore cannot move such a path, so Doctor probes every live
// swap target first and reports the blocking file instead of failing midway.
type LockedError struct {
	Path string
	Err  error
}

func (e *LockedError) Error() string { return "the data is locked by another process: " + e.Path }

func (e *LockedError) Unwrap() error { return e.Err }
