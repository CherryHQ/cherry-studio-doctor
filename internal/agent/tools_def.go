package agent

import "github.com/sky-valley/pi/ai"

type toolDefinition struct {
	Name        string
	Description string
	Label       string
	Parameters  *ai.Schema
}

func toolDefinitions(general bool) []toolDefinition {
	if general {
		return generalToolDefinitions()
	}
	return []toolDefinition{
		{
			Name:        "list_files",
			Description: "List files inside the Cherry Studio user data directory.",
			Label:       "List files",
			Parameters: ai.Object(
				ai.Opt("path", ai.String("Relative directory, empty for the root.")),
			),
		},
		{
			Name:        "read_file",
			Description: "Read a small text file from user data or the sandbox.",
			Label:       "Read file",
			Parameters: ai.Object(
				ai.Prop("path", ai.String("Relative file path.")),
			),
		},
		{
			Name:        "search_logs",
			Description: "Search the most recent Cherry Studio log files with a regular expression.",
			Label:       "Search logs",
			Parameters: ai.Object(
				ai.Opt("pattern", ai.String("Case-insensitive regular expression.")),
				ai.Opt("limit", ai.Integer("Maximum matches (default 30).")),
			),
		},
		{
			Name:        "sqlite_read",
			Description: "Run a read-only SELECT, WITH, PRAGMA, or EXPLAIN against the live database snapshot. Returns up to 200 rows.",
			Label:       "SQLite read",
			Parameters: ai.Object(
				ai.Prop("sql", ai.String("One read-only SQL statement.")),
			),
		},
		{
			Name:        "sqlite_exec",
			Description: "Run a write statement against the private sandbox database copy. Changes are invisible until commit_fix.",
			Label:       "SQLite execute",
			Parameters: ai.Object(
				ai.Prop("sql", ai.String("INSERT, UPDATE, DELETE, CREATE, ALTER, or PRAGMA statement.")),
			),
		},
		{
			Name:        "write_sandbox_file",
			Description: "Write a text file inside the sandbox for evidence or reference. Files are not applied to user data.",
			Label:       "Write sandbox file",
			Parameters: ai.Object(
				ai.Prop("path", ai.String("Relative path inside the sandbox.")),
				ai.Prop("content", ai.String("Full file content.")),
			),
		},
		{
			Name:        "commit_fix",
			Description: "Validate the sandbox database with quick_check and apply it to the live database. Call this only when the repair is complete.",
			Label:       "Commit fix",
			Parameters: ai.Object(
				ai.Prop("summary", ai.String("One paragraph describing the root cause and the change.")),
			),
		},
		{
			Name:        "finish",
			Description: "End the repair. Use fixed=false when no safe automatic fix exists.",
			Label:       "Finish",
			Parameters: ai.Object(
				ai.Prop("summary", ai.String("What happened, in the user's language.")),
				ai.Opt("fixed", ai.Boolean("True only if commit_fix succeeded.")),
			),
		},
	}
}

func generalToolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "list_files",
			Description: "List files inside the isolated workspace copy of the Cherry Studio user data directory.",
			Label:       "List files",
			Parameters: ai.Object(
				ai.Opt("path", ai.String("Relative directory, empty for the workspace root.")),
			),
		},
		{
			Name:        "read_file",
			Description: "Read a small text file from the isolated workspace copy.",
			Label:       "Read file",
			Parameters: ai.Object(
				ai.Prop("path", ai.String("Relative file path inside the workspace.")),
			),
		},
		{
			Name:        "search_logs",
			Description: "Search the most recent Cherry Studio log files with a regular expression.",
			Label:       "Search logs",
			Parameters: ai.Object(
				ai.Opt("pattern", ai.String("Case-insensitive regular expression.")),
				ai.Opt("limit", ai.Integer("Maximum matches (default 30).")),
			),
		},
		{
			Name:        "sqlite_read",
			Description: "Run a read-only SELECT, WITH, PRAGMA, or EXPLAIN against the isolated workspace database copy. Returns up to 200 rows.",
			Label:       "SQLite read",
			Parameters: ai.Object(
				ai.Prop("sql", ai.String("One read-only SQL statement.")),
			),
		},
		{
			Name:        "sqlite_exec",
			Description: "Run a write statement against the isolated workspace database copy. Changes are invisible until commit_fix.",
			Label:       "SQLite execute",
			Parameters: ai.Object(
				ai.Prop("sql", ai.String("INSERT, UPDATE, DELETE, CREATE, ALTER, or PRAGMA statement.")),
			),
		},
		{
			Name: "run_shell",
			Description: "Run a non-interactive shell command (bash on macOS/Linux, PowerShell on Windows) inside the isolated workspace copy. " +
				"Working directory and HOME point at the workspace. Changes are not live until commit_fix; writes outside the workspace are not applied or rolled back. " +
				"Commands time out (default 30s, max 120s) and output is capped.",
			Label: "Run shell",
			Parameters: ai.Object(
				ai.Prop("command", ai.String("Shell command to run in the workspace.")),
				ai.Opt("timeout_seconds", ai.Integer("Timeout in seconds (default 30, max 120).")),
			),
		},
		{
			Name:        "write_workspace_file",
			Description: "Create or replace a small text file inside the isolated workspace. Changes are invisible until commit_fix.",
			Label:       "Write workspace file",
			Parameters: ai.Object(
				ai.Prop("path", ai.String("Relative path inside the workspace.")),
				ai.Prop("content", ai.String("Full file content.")),
			),
		},
		{
			Name:        "delete_workspace_file",
			Description: "Delete a file inside the isolated workspace. Changes are invisible until commit_fix.",
			Label:       "Delete workspace file",
			Parameters: ai.Object(
				ai.Prop("path", ai.String("Relative file path inside the workspace.")),
			),
		},
		{
			Name:        "commit_fix",
			Description: "Validate and apply all changes from the isolated workspace (files and database) to live user data. Call this only when the repair is complete.",
			Label:       "Commit fix",
			Parameters: ai.Object(
				ai.Prop("summary", ai.String("One paragraph describing the root cause and the change.")),
			),
		},
		{
			Name:        "finish",
			Description: "End the repair. Use fixed=false when no safe automatic fix exists.",
			Label:       "Finish",
			Parameters: ai.Object(
				ai.Prop("summary", ai.String("What happened, in the user's language.")),
				ai.Opt("fixed", ai.Boolean("True only if commit_fix succeeded.")),
			),
		},
	}
}
