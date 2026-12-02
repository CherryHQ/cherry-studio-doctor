package agent

func functionTool(name, description string, properties map[string]any, required []string) map[string]any {
	schema := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        name,
			"description": description,
			"parameters":  schema,
		},
	}
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		functionTool("list_files", "List files inside the Cherry Studio user data directory.", map[string]any{
			"path": map[string]any{"type": "string", "description": "Relative directory, empty for the root."},
		}, nil),
		functionTool("read_file", "Read a small text file from user data or the sandbox.", map[string]any{
			"path": map[string]any{"type": "string", "description": "Relative file path."},
		}, []string{"path"}),
		functionTool("search_logs", "Search the most recent Cherry Studio log files with a regular expression.", map[string]any{
			"pattern": map[string]any{"type": "string", "description": "Case-insensitive regular expression."},
			"limit":   map[string]any{"type": "integer", "description": "Maximum matches (default 30)."},
		}, nil),
		functionTool("sqlite_read", "Run a read-only SELECT, WITH, PRAGMA, or EXPLAIN against the live database snapshot. Returns up to 200 rows.", map[string]any{
			"sql": map[string]any{"type": "string", "description": "One read-only SQL statement."},
		}, []string{"sql"}),
		functionTool("sqlite_exec", "Run a write statement against the private sandbox database copy. Changes are invisible until commit_fix.", map[string]any{
			"sql": map[string]any{"type": "string", "description": "INSERT, UPDATE, DELETE, CREATE, ALTER, or PRAGMA statement."},
		}, []string{"sql"}),
		functionTool("write_sandbox_file", "Write a text file inside the sandbox for evidence or reference. Files are not applied to user data.", map[string]any{
			"path":    map[string]any{"type": "string", "description": "Relative path inside the sandbox."},
			"content": map[string]any{"type": "string", "description": "Full file content."},
		}, []string{"path", "content"}),
		functionTool("commit_fix", "Validate the sandbox database with quick_check and apply it to the live database. Call this only when the repair is complete.", map[string]any{
			"summary": map[string]any{"type": "string", "description": "One paragraph describing the root cause and the change."},
		}, []string{"summary"}),
		functionTool("finish", "End the repair. Use fixed=false when no safe automatic fix exists.", map[string]any{
			"summary": map[string]any{"type": "string", "description": "What happened, in the user's language."},
			"fixed":   map[string]any{"type": "boolean", "description": "True only if commit_fix succeeded."},
		}, []string{"summary", "fixed"}),
	}
}
