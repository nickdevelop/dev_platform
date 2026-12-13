package tools

import (
	"encoding/json"
)

// Tool Names constants (aligned with pi core tools + ask_user).
const (
	ToolRead    = "read"
	ToolWrite   = "write"
	ToolEdit    = "edit"
	ToolLS      = "ls"
	ToolFind    = "find"
	ToolGrep    = "grep"
	ToolBash    = "bash"
	ToolAskUser = "ask_user"
)

// registerAll registers the complete suite of builtin coding tools into the registry.
func (r *Registry) registerAll() {
	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolRead,
				Description: "Read the contents of a text file in the workspace or skills directory. Supports pagination via offset and limit lines (output capped at 2000 lines / 50KB).",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"path": {
							"type": "string",
							"description": "Path to the file (relative to workspace root, absolute, or ~/...)."
						},
						"offset": {
							"type": "integer",
							"description": "The 1-based line number to start reading from (optional, default 1)."
						},
						"limit": {
							"type": "integer",
							"description": "Maximum number of lines to read (optional, default 2000, max 5000)."
						}
					},
					"required": ["path"]
				}`),
			},
		},
		handleRead,
	)

	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolWrite,
				Description: "Create a new file or completely overwrite an existing file. Automatically creates parent directories. Existing files must be read first.",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"path": {
							"type": "string",
							"description": "Path to the file to create or overwrite."
						},
						"content": {
							"type": "string",
							"description": "Full text content to write into the file."
						}
					},
					"required": ["path", "content"]
				}`),
			},
		},
		handleWrite,
	)

	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolEdit,
				Description: "Edit an existing file by replacing exact text. Target file must be read first; old_string must match uniquely unless replace_all is true.",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"path": {
							"type": "string",
							"description": "Path to the file to edit."
						},
						"old_string": {
							"type": "string",
							"description": "Exact text to find and replace. Include surrounding lines for uniqueness when needed."
						},
						"new_string": {
							"type": "string",
							"description": "Replacement text (must differ from old_string)."
						},
						"replace_all": {
							"type": "boolean",
							"description": "Replace every occurrence of old_string (default false)."
						}
					},
					"required": ["path", "old_string", "new_string"]
				}`),
			},
		},
		handleEdit,
	)

	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolLS,
				Description: "List directory contents (directories first, then files with sizes). Output is capped by entry limit and 50KB.",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"path": {
							"type": "string",
							"description": "Directory path to list (optional, defaults to '.')."
						},
						"limit": {
							"type": "integer",
							"description": "Maximum number of entries to return (optional, default 500, max 2000)."
						}
					}
				}`),
			},
		},
		handleLS,
	)

	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolFind,
				Description: "Find files matching a glob pattern (e.g. '**/*.go', 'src/**/*.vue', '*.json') within the workspace. Respects .gitignore.",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"pattern": {
							"type": "string",
							"description": "Glob pattern to match file paths against."
						},
						"path": {
							"type": "string",
							"description": "Directory to search in (optional, defaults to '.')."
						},
						"limit": {
							"type": "integer",
							"description": "Maximum number of matching files to return (optional, default 1000)."
						}
					},
					"required": ["pattern"]
				}`),
			},
		},
		handleFind,
	)

	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolGrep,
				Description: "Search file contents for a pattern (regex or literal). Returns matching lines with file paths and line numbers. Respects .gitignore.",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"pattern": {
							"type": "string",
							"description": "Search pattern (regex by default, or literal string if literal=true)."
						},
						"path": {
							"type": "string",
							"description": "File or directory to search within (optional, defaults to '.')."
						},
						"glob": {
							"type": "string",
							"description": "Filter files by glob pattern, e.g. '*.go' or 'src/**/*.ts'."
						},
						"ignore_case": {
							"type": "boolean",
							"description": "Case-insensitive search (default false)."
						},
						"literal": {
							"type": "boolean",
							"description": "Treat pattern as literal string instead of regex (default false)."
						},
						"context": {
							"type": "integer",
							"description": "Number of context lines to show before and after each match (default 0)."
						},
						"limit": {
							"type": "integer",
							"description": "Maximum number of matches to return (optional, default 100)."
						}
					},
					"required": ["pattern"]
				}`),
			},
		},
		handleGrep,
	)

	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolBash,
				Description: "Execute a non-interactive shell command in the project workspace (also used for git status/diff, moving/deleting files, and running tests). Runs without stdin.",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"command": {
							"type": "string",
							"description": "Shell command line to execute."
						},
						"timeout_ms": {
							"type": "integer",
							"description": "Optional timeout in milliseconds."
						}
					},
					"required": ["command"]
				}`),
			},
		},
		handleBash,
	)

	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolAskUser,
				Description: "Ask the user one or more structured questions with optional choices when clarification or a decision is needed. Blocks until the user responds.",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"questions": {
							"type": "array",
							"description": "List of questions to present to the user.",
							"items": {
								"type": "object",
								"properties": {
									"id": {
										"type": "string",
										"description": "Optional unique identifier for the question."
									},
									"header": {
										"type": "string",
										"description": "Short section header or label for the question."
									},
									"question": {
										"type": "string",
										"description": "Full question prompt shown to the user."
									},
									"options": {
										"type": "array",
										"description": "Optional selectable choices. Omit for free-text input.",
										"items": {
											"type": "object",
											"properties": {
												"label": {
													"type": "string",
													"description": "Option label."
												},
												"description": {
													"type": "string",
													"description": "Optional explanation of this choice."
												}
											},
											"required": ["label"]
										}
									},
									"multiple": {
										"type": "boolean",
										"description": "Allow selecting multiple options (default false)."
									}
								},
								"required": ["question"]
							}
						}
					},
					"required": ["questions"]
				}`),
			},
		},
		handleAskUser,
	)
}
