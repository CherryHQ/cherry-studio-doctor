# Repairing Cherry Studio when it will not start

Cherry Studio Doctor repairs an installation that cannot start. It needs an internet connection for the model you choose and a model provider configured in the app or entered manually on the repair page.

## Run it

When Cherry Studio fails during startup, the error dialog offers **Run Doctor**. Choose it. Doctor keeps running after Cherry Studio exits, opens a repair page in your browser, and waits for the app process to close before it touches the database.

If the dialog is not available, run the bundled binary with the same paths:

```sh
cherry-studio-doctor --user-data "<user data dir>" --executable "<Cherry Studio executable>" --locale en --open
```

## Preview and restore a backup

An existing Cherry Studio backup can be checked and restored even while the app cannot start. Choose **Restore from backup** from the ⋯ menu, or run:

```sh
cherry-studio-doctor inspect --list-backups
cherry-studio-doctor inspect --backup-file "/path/to/cherry-studio.backup.zip"
```

Doctor lists the ZIPs in your configured local backup directory and accepts any other ZIP path. It validates the archive layout, database integrity, and migration chain against the installed app, and shows the sessions, messages, and current data a restore would replace. If the migration ledger diverged but the database already contains every object the installed chain creates, the preview marks the backup repairable instead of blocking it. The preview is read-only: only the backup database is copied to a private temporary directory for inspection, and no file in the archive or your data directory is modified.

A backup that passes the preview can be restored from the same dialog, or with `restore` mode. Cherry Studio must be closed and you must type `RESTORE` (or `恢复` in Chinese) to confirm; **you carry the risk.** Doctor first stores a raw recovery archive, then replaces the database, cache, IndexedDB, Local Storage, and the backed-up `Data` entries while keeping files the backup does not contain. `quick_check` must pass. If the restored ledger diverged but the schema matches, Doctor rewrites only `__drizzle_migrations` before starting Cherry Studio to confirm. A successful restore also clears the previous diagnosis, so no repair plan is reused against the replaced database. If any step fails, every replaced path is put back and the result names the recovery archive.

```sh
cherry-studio-doctor restore --backup-file "/path/to/cherry-studio.backup.zip" --accept-risk RESTORE
```

## When an interrupted restore left the database stranded

A restore interrupted during its final swap can leave the previous database beside the live location and the live database missing, so Cherry Studio refuses to start. Doctor reverses the file moves that restore had already made, copies the previous database back, and sets the unfinished journal and its staging tree aside. `quick_check` must pass and Doctor starts Cherry Studio to confirm. On failure or cancellation the stranded state is restored, so the recovery can be retried. No model is used.

## What happens

1. Doctor finds your Cherry Studio data and checks the database, logs, and restore state without changing anything. If Cherry Studio already starts (it is running, or a short relaunch probe stays healthy), it stops here and leaves your data untouched.
2. It lists the providers and models stored in the app and recommends one. You can accept it or choose another. If no usable model is found or every candidate fails validation, you can enter a provider and model yourself, with an optional Base URL and API key; a registered provider fills its default Base URL, and local endpoints can leave the API key empty. Using a model may incur charges from that provider.
3. It tests the model, including whether it can call tools. If it fails, it tries the next candidate; a manually entered model is validated before it can be used. If none works, it stops without touching your data.
4. It creates a backup, verifies the archive, and shows what the repair may change. Choose the backup scope; a smaller scope restores less.
5. Click **Confirm and start repair** to acknowledge the risk. The repair agent then runs with your data directory in scope. **You carry the risk.**
6. The agent edits a sandbox copy. Nothing in your live data changes until it commits the tested result, and the database is replaced only after an integrity check passes.
7. Optionally, before starting, tick **Enable the general fallback if standard repair fails**. Standard repair runs first; only if it applies no fix does the general fallback agent start.
8. Doctor starts Cherry Studio and checks that it stays open. If it still fails, Doctor restores the backup (or the general fallback undo snapshot) and starts the app again. You can also roll back manually from the result page.

## Opt-in general fallback

For problems the standard agent cannot express, the confirmation card offers an unchecked opt-in checkbox (or pass `--general-fallback` in `run` mode). After standard repair finishes without applying a fix, the general agent gets `run_shell` plus workspace file, delete, and SQLite tools.

- The agent works on an isolated copy of the user data directory; `HOME` and temporary directories inside that shell point into the workspace.
- Shell commands are non-interactive, have a timeout and output cap, and use the current user's OS permissions. This is not an OS-level sandbox: the model can run arbitrary commands with your account's permissions, so commands that touch files outside the workspace are not applied or rolled back. Do not enable this option if you do not accept that risk.
- Workspace file tools refuse direct database/sidecar writes (use `sqlite_exec`) and refuse paths that cross symlinks or leave the workspace.
- `commit_fix` validates the workspace database with `quick_check`, snapshots every original file and database sidecar into an undo directory, and applies only the workspace diff. Startup verification failure or manual rollback restores that snapshot; if the agent never commits, live data stays untouched.

## When the database is in use

If a leftover Cherry Studio process still has the database open, Cherry Studio cannot start. Doctor lists the processes that hold or may hold the database; after you click **Confirm and start repair**, it asks them to exit and forces the ones that ignore the request. This cleanup needs no model and creates no backup, and it never changes the database file. Processes that are not Cherry Studio are never ended: close them yourself, then diagnose again, because the database must be released before any repair can continue.

## When the database files are read-only

If the database file itself is read-only, Cherry Studio cannot write to it. This happens after copying or restoring files that kept their read-only permissions, or when macOS has the file locked. Doctor lists the files it cannot write. After you click **Confirm and start repair**, it clears only the read-only state and records the original permissions so a failure or cancellation restores them. The file contents are not changed, and no model is needed. Files that belong to another user cannot be changed by Doctor: adjust their owner or permissions yourself, then diagnose again.

## When the database journal is unfinished

A crash or a forced exit can leave a rollback journal or a WAL file behind. SQLite can usually resolve it on the next open, but the half-written state makes the database look corrupt and Cherry Studio cannot start. Doctor lists the leftover files. After you click **Confirm and start repair**, it copies the database and the sidecar files byte-for-byte before opening it read-write, then lets SQLite roll back the journal or replay and checkpoint the WAL. `quick_check` must pass, and Doctor starts Cherry Studio to confirm. If any step fails, or you cancel, the original bytes are restored. No model is used. Replaying a WAL keeps its rows; discarding one that SQLite cannot replay may lose only the transactions that existed in that WAL, and the warning is shown before you confirm.

## When the migration ledger does not match the app

Cherry Studio records applied migrations in the database. If the database was restored from another release, or came from a build whose migrations differ from the installed app, the recorded chain no longer matches the migrations bundled with the app. The app then skips or re-runs migrations and cannot start.

Doctor compares the recorded chain with the migrations shipped inside the installed app. If the database was migrated by a newer app, Doctor recommends updating Cherry Studio instead of changing the database. If the recorded chain diverged but the database already contains every table, column, index, view, trigger, and foreign key the bundled migrations create, Doctor creates a backup, rewrites only the `__drizzle_migrations` rows, and starts Cherry Studio to confirm. On failure or cancellation the original rows are put back, and nothing else in the database changes. If any expected object is missing, Doctor refuses and lists what is missing: restore the backup made before the database was altered, or update the app. No model is used.

## When jobs are stuck from a previous session

A crash can leave jobs recorded as running after the process that owned them is gone. Cherry Studio's startup recovery then keeps inspecting these rows, which can hold up the queue and keep the app busy.

Doctor only runs after Cherry Studio has exited and holds the database itself, so a row still marked running belongs to no live process. Doctor creates a backup, marks those rows as cancelled with a `JOB_CANCELLED` error, and starts Cherry Studio to confirm. On failure or cancellation the exact previous rows are restored. Pending and delayed jobs are counted but not changed. No model is used.

## Send diagnostics to the team

If Doctor could not repair the installation, the result page offers an optional upload. Nothing is sent until you tick the consent box and choose **Upload**, and the card appears only after a failed or rolled-back run.

The archive contains the repair report, the checks Doctor performed, the Doctor environment (version, system, language), the repair steps and their results, and the backup checksums. It does not contain database contents, chat records, original application logs, or account tokens. Secret values are removed and your home directory is replaced with `~`, but the report can still mention local paths or error messages, so review the downloaded report first if you are unsure.

Doctor signs the archive and sends it to Cherry Studio's diagnostics service, which returns a report ID you can quote to support. Without your consent, nothing leaves the machine.

## If something goes wrong

- The backup archive and the session directory are shown on the result page and in the report. Keep the report if you need support.
- If Doctor says it restored the backup to a quarantine directory, your live data changed after the check. Compare the two and choose the one you want.
- **Roll back to backup** restores the pre-repair database and quarantines the current files. **Clean up files** removes the sandbox and temporary files; choose whether to keep the backup.

## Limits

- Only OpenAI-compatible providers with tool calling are validated. The API key may be left empty for local endpoints that do not require one. OAuth, IAM, Anthropic-only, Gemini-only, and Cherry-managed providers are not supported in this version.
- The standard agent has no shell; if a repair needs commands its tool set cannot express, it stops and reports what is missing. The general fallback is opt-in and runs shell commands with your current user permissions, not in an OS-level sandbox; review its warning before enabling it.
- Repairs are limited by the model's judgment and by the backup scope. Files created outside the backed-up scope are not restored.
- A direct restore keeps live `Data` entries that are absent from the backup. When the backup's migration ledger diverged but its schema matches the installed app, Doctor rewrites only `__drizzle_migrations` before startup verification. A backup whose schema lacks expected objects, or that was migrated by a newer app, is blocked by the preview.
