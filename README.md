# Cherry Studio Doctor

Repair service for a Cherry Studio installation that cannot start. It runs outside Electron as one self-contained Go binary: it diagnoses the data directory, creates a verified backup, asks a model configured in the app or entered manually for the smallest safe fix, applies it in a sandbox, verifies the app restarts, and rolls back on failure. The repair runs behind a local web UI served from the same binary.

The user-facing guide is [docs/repair-guide.md](docs/repair-guide.md) (English) and [docs/repair-guide.zh.md](docs/repair-guide.zh.md).

The Cherry Studio app ships prebuilt binaries from this repository's [Releases](https://github.com/CherryHQ/cherry-studio-doctor/releases) and launches them from its `resources/doctor` directory.

## Layout

```
main.go               serve (default) | run | inspect
internal/
  preflight/          user data discovery, diagnosis, fingerprints
  userbackup/         Cherry Studio backup ZIP validation, preview, and restore
  occupancy/          database-holder detection and process cleanup
  fileperm/           database file permission detection and repair
  sqliterepair/       deterministic rollback-journal and WAL recovery
  migrationchain/     bundled migration chain vs. ledger reconciliation
  jobs/               stale running-job detection and cancellation
  backup/ archive/    snapshot, verify, restore
  ledger/             state machine, atomic persistence
  providers/          DB discovery, registry, ranking, validation
  agent/              in-process tool-calling repair loop (standard and general)
  workspace/          isolated user-data copy, diff, apply, and undo snapshot
  verify/             relaunch, liveness, log scan
  report/ redact/     markdown report and secret redaction
  server/             loopback HTTP, token, SSE, embedded UI
docs/                 bilingual repair guide
```

## What it does

1. Locates the user data directory (flag, portable install, `~/.cherrystudio/boot-config.json`, platform default) and the SQLite database.
2. Runs a read-only preflight: `quick_check`, migration table, restore journal, fatal log entries, writability, free space.
3. Checks whether Cherry Studio already starts. A running app is accepted as-is; a closed app is launched once and must stay alive through a short probe window without new fatal log entries. A working installation ends `healthy` before any model call, backup, or repair; the UI can still continue on request. If a leftover process still holds the database, Doctor offers a model-free cleanup that asks it to exit, verifies the lock is released, and never touches the database file. If the database files themselves are read-only (a restored copy, a chmod, or a locked flag), Doctor offers a model-free permission repair that clears only the read-only state, records the original permissions for rollback, and leaves the contents untouched. If an unfinished rollback journal or a leftover WAL blocks the database, Doctor offers a model-free recovery under the same confirmation: it snapshots the database files byte-for-byte, lets SQLite roll back the journal or replay and checkpoint the WAL, requires `quick_check` to pass, and restores the exact bytes if any step fails. If the migration ledger diverges from the chain bundled with the installed app, Doctor verifies that the live schema already contains every object that chain creates and, when it does, offers a model-free rewrite of only the ledger rows, restoring them on failure; an unverifiable divergence is reported instead. An interrupted restore that stranded the previous database is recovered by reversing the file moves it had already made, copying the previous database back, and quarantining the unfinished journal and staging tree. Jobs still marked running from a dead session are cancelled in the same model-free, backup-first way.
4. Reads enabled providers, API keys, models, and endpoint overrides from the database; resolves missing base URLs from the embedded provider registry and ranks candidates. When none are found or validated, the repair page accepts a manually entered provider and model with an optional Base URL and API key; local endpoints may leave the key empty.
5. Validates the selected model by forcing a `report_ready` tool call, trying a bounded candidate chain. Manually entered models run the same check before they can be selected. A model that cannot call tools is unusable for repair.
6. Creates a verified archive before anything changes (`full`, `db`, or `minimal`; the journal recovery archives the database files byte-for-byte), records its SHA-256 in a ledger, and waits for the confirmation click.
7. Runs the repair agent in-process. Repairs use three tiers: model-free fixed repairs, the standard repair agent whose tools read the user data and edit a sandbox copy of the database and files, and an opt-in general fallback agent. The standard agent's `commit_fix` applies its tested result to live data only after `quick_check` passes.
8. When standard repair applies no fix and the user opted in with the confirmation checkbox or `--general-fallback`, the general fallback agent runs with shell (bash on macOS/Linux, PowerShell on Windows) and workspace file/SQL tools on an isolated copy of the user data directory. The shell runs with the current user's OS permissions, not an OS-level sandbox, and only changes inside the workspace are candidates for commit. `commit_fix` validates the workspace database, records an undo snapshot of every touched file and database sidecar, and applies the diff to live data; startup verification and manual rollback restore that snapshot.
9. Relaunches Cherry Studio and requires it to stay alive without new fatal log entries. On failure, restores the backup (or the general workspace undo snapshot, or a quarantine copy when the live database changed since preflight) and marks the ledger `rolled_back`.

On macOS, when the installed app is missing or damaged, its version metadata is corrupt, the executable is not runnable, startup verification fails, or the database migration ledger is ahead of the installed app's bundled chain, Doctor can install the current release without a model. It reads `latest-mac.yml` from `https://releases.cherry-ai.com` (or `--release-feed`, with loopback HTTP allowed for tests), downloads the **Cherry Studio.app** archive for the host architecture, checks its size and SHA-512, verifies the bundle identifier, version, executable, and `codesign --verify --deep --strict`, then stages and swaps the app while keeping the previous bundle hidden until cleanup. A failed startup check or manual rollback restores both the previous app and the backed-up user data. The release feed is validated to HTTPS (except loopback test URLs), archive extraction rejects traversal, symlinks leaving the staging directory, and unexpected entries, and the download is removed after use.

The general fallback is explicitly opt-in and is never started by default. Its shell commands are bounded by timeout and output limits and run with `HOME`/`TMPDIR` inside the workspace, but they retain the current user's OS permissions; workspace file tools refuse database/sidecar writes and symlink escapes. Apart from the official Cherry Studio installer downloaded during automatic app installation, no other program is downloaded at repair time.

## Backup preview and restore

When Cherry Studio cannot start, its own backup ZIP can be checked and restored even without the app. `inspect` mode, or **Restore from backup** in the UI menu, validates the archive layout, database integrity, and migration chain against the installed app, and shows the sessions, messages, and current data a restore would replace. A diverged ledger that already satisfies the installed schema is marked repairable instead of blocked. The preview extracts only `Data/cherrystudio.sqlite` to a private temporary directory and removes it; it never writes to the archive, the live database, or the user data directory.

`restore` mode, or the confirmation field in the preview dialog, replaces the live data after the same validation. It requires Cherry Studio to be closed and a typed `RESTORE` (or `恢复`) acknowledgement. Doctor first creates a raw recovery archive, then swaps the database, `cache.json`, `IndexedDB`, `Local Storage`, and the backed-up `Data` entries into place, keeps entries the backup does not contain, requires `quick_check` to pass, and starts Cherry Studio to confirm. When the restored ledger diverged but the schema matches, Doctor rewrites only `__drizzle_migrations` before startup verification. A successful restore also clears the previous diagnosis, so no repair plan can be reused against the replaced database. Any failure puts every replaced path back and reports the recovery archive.

```sh
cherry-studio-doctor inspect --list-backups
cherry-studio-doctor inspect --backup-file "/path/to/cherry-studio.20261207120000.host.darwin.zip"
cherry-studio-doctor restore --backup-file "/path/to/cherry-studio.20261207120000.host.darwin.zip" --accept-risk RESTORE
```

Discovery reads `data.backup.local.dir` from the live preference table.

## Diagnostics upload

After a failed or rolled-back repair, the result page can send a redacted Doctor archive to Cherry Studio's diagnostics service. Nothing is sent unless the user ticks the consent box and presses **Upload**; the card is hidden when the build has no signing secret or the repair did not fail.

The archive carries the repair report, findings, Doctor environment, session steps, and backup checksums. Database contents, chat records, original logs, and account tokens are not included; secret values are stripped and the home directory is replaced with `~` before the ZIP is built. The client secret is injected at build time as `MAIN_VITE_CHERRYAI_CLIENT_SECRET` through Go ldflags — Doctor never reads it from disk at runtime — and the signed request follows the app's schemaVersion 2 diagnostics contract.

## Build

The `go` directive in `go.mod` pins the toolchain. Builds set `CGO_ENABLED=0`; SQLite comes from the pure-Go `modernc.org/sqlite` driver, so no C toolchain is needed.

```sh
CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w" -o dist/cherry-studio-doctor .
```

Cross-compile with `GOOS`/`GOARCH` (`darwin`, `linux`, `windows` × `arm64`, `amd64`).

## Test

```sh
gofmt -l .
go vet ./...
go test ./...
```

CI runs the same commands on every push and pull request, plus a build matrix for all release targets.

## Release

Push a version tag; the release workflow tests, cross-compiles, and publishes binaries with a SHA-256 checksum file.

```sh
git tag v0.1.4
git push origin v0.1.4
```

Assets are named `cherry-studio-doctor-<goos>-<goarch>[.exe]` plus `checksums.txt`. The app downloads the raw asset for its platform, verifies the checksum, and stages it as `cherry-studio-doctor[.exe]`.

HTTP downloads do not carry the executable mode, so standalone macOS and Linux binaries are also published as `.tar.gz` archives that restore `0755` on extraction:

```sh
tar xzf cherry-studio-doctor-darwin-arm64.tar.gz
./cherry-studio-doctor-darwin-arm64
```

The raw binary still works after `chmod +x`.

When the repository has Apple signing secrets, the macOS binaries are signed with Developer ID (hardened runtime, secure timestamp) and submitted for notarization before publishing: `MACOS_CERT_P12` (base64 PKCS#12), `MACOS_CERT_PASSWORD`, `MACOS_SIGN_IDENTITY`, `APPLE_ID`, `APPLE_APP_SPECIFIC_PASSWORD`, `APPLE_TEAM_ID`. Without them the workflow still publishes unsigned binaries. A bare Mach-O cannot have a notarization ticket stapled, so Gatekeeper validates a quarantined download online at first launch; Cherry Studio re-signs the binary inside the app bundle anyway, so this mainly covers standalone use.

## Security notes

- The server binds `127.0.0.1` on an ephemeral port. Every API request requires a 32-byte token delivered in the URL fragment and sent as `Authorization: Bearer`; the server checks `Host`/`Origin`, sends no CORS headers, never logs the token, and serves the embedded UI under a strict CSP.
- The standard repair agent has no shell. Its file and SQL tools are confined to the user data directory and a sandbox copy; the live database changes only through `commit_fix` after `quick_check`. Paths are canonicalized and SQL is single-statement. The opt-in general fallback adds a bounded shell and workspace file/delete tools on an isolated copy of user data; it runs with the current user's OS permissions rather than an OS-level sandbox, and only workspace diffs are applied, after recording an undo snapshot.
- API keys are read from the database or entered in the manual model form and are never written to the model prompt; they are redacted from the trace, report, logs, and UI. `agent-trace.jsonl` is written `0600`.
- Diagnostics upload is consent-gated: a failed or rolled-back run shows the disclosure, and the signed request is only sent after an explicit checkbox confirmation.
- The verified backup is the recovery boundary. Files created outside the backed-up scope cannot be restored.

## License

[AGPL-3.0](LICENSE)
