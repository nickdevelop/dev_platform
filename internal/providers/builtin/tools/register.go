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
				Description: "读取工作区或技能目录中的文本文件内容。读取文件内容优先使用 `read`，避免通过 `bash` 执行 `cat`/`head`/`tail`。支持通过 `offset` 和 `limit` 分页读取（单次输出上限 2000 行 / 50KB）。",
				Parameters: json.RawMessage("{\n" +
					"\t\"type\": \"object\",\n" +
					"\t\"properties\": {\n" +
					"\t\t\"path\": {\n" +
					"\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\"description\": \"文件路径（支持相对工作区路径、绝对路径或 `~/...`）\"\n" +
					"\t\t},\n" +
					"\t\t\"offset\": {\n" +
					"\t\t\t\"type\": \"integer\",\n" +
					"\t\t\t\"description\": \"起始行号（从 1 开始，可选，默认 1）\"\n" +
					"\t\t},\n" +
					"\t\t\"limit\": {\n" +
					"\t\t\t\"type\": \"integer\",\n" +
					"\t\t\t\"description\": \"最大读取行数（可选，默认 2000，上限 5000）\"\n" +
					"\t\t}\n" +
					"\t},\n" +
					"\t\"required\": [\"path\"]\n" +
					"}"),
			},
		},
		handleRead,
	)

	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolWrite,
				Description: "创建新文件或完整覆写已有文件，并自动创建缺失的父目录。仅用于新建文件或整文件重写；局部修改已有文件优先使用 `edit`。覆写已有文件前必须先调用 `read` 确认内容。",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"path": {
							"type": "string",
							"description": "目标文件路径"
						},
						"content": {
							"type": "string",
							"description": "要写入的完整文本内容"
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
				Description: "通过精确文本替换修改已有文件。局部修改代码优先使用 `edit`，避免用 `write` 整文件覆写或用 `bash` 执行 `sed`/`awk`。修改前必须先 `read` 目标文件；除非 `replace_all` 为 `true`，否则 `old_string` 必须唯一匹配。",
				Parameters: json.RawMessage("{\n" +
					"\t\"type\": \"object\",\n" +
					"\t\"properties\": {\n" +
					"\t\t\"path\": {\n" +
					"\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\"description\": \"目标文件路径\"\n" +
					"\t\t},\n" +
					"\t\t\"old_string\": {\n" +
					"\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\"description\": \"要替换的精确原文本（必要时多带上下文行以保证唯一）\"\n" +
					"\t\t},\n" +
					"\t\t\"new_string\": {\n" +
					"\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\"description\": \"替换后的新文本（必须与 `old_string` 不同）\"\n" +
					"\t\t},\n" +
					"\t\t\"replace_all\": {\n" +
					"\t\t\t\"type\": \"boolean\",\n" +
					"\t\t\t\"description\": \"是否替换全部匹配项（默认 `false`）\"\n" +
					"\t\t}\n" +
					"\t},\n" +
					"\t\"required\": [\"path\", \"old_string\", \"new_string\"]\n" +
					"}"),
			},
		},
		handleEdit,
	)

	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolLS,
				Description: "列出指定目录的内容（目录优先，随后显示文件及大小）。查看目录结构优先使用 `ls`，避免用 `bash` 执行 `ls`/`tree`。输出受条目数与 50KB 上限截断。",
				Parameters: json.RawMessage("{\n" +
					"\t\"type\": \"object\",\n" +
					"\t\"properties\": {\n" +
					"\t\t\"path\": {\n" +
					"\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\"description\": \"目录路径（可选，默认 `.`）\"\n" +
					"\t\t},\n" +
					"\t\t\"limit\": {\n" +
					"\t\t\t\"type\": \"integer\",\n" +
					"\t\t\t\"description\": \"返回最大条目数（可选，默认 500，上限 2000）\"\n" +
					"\t\t}\n" +
					"\t}\n" +
					"}"),
			},
		},
		handleLS,
	)

	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolFind,
				Description: "按 Glob 模式在工作区内查找文件（如 `'**/*.go'`、`'src/**/*.vue'`、`'*.json'`），自动遵循 `.gitignore`。按文件名或路径模式查找优先使用 `find`，避免用 `bash` 执行 `find`。",
				Parameters: json.RawMessage("{\n" +
					"\t\"type\": \"object\",\n" +
					"\t\"properties\": {\n" +
					"\t\t\"pattern\": {\n" +
					"\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\"description\": \"用于匹配文件路径的 Glob 模式\"\n" +
					"\t\t},\n" +
					"\t\t\"path\": {\n" +
					"\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\"description\": \"搜索根目录（可选，默认 `.`）\"\n" +
					"\t\t},\n" +
					"\t\t\"limit\": {\n" +
					"\t\t\t\"type\": \"integer\",\n" +
					"\t\t\t\"description\": \"返回最大文件数（可选，默认 1000）\"\n" +
					"\t\t}\n" +
					"\t},\n" +
					"\t\"required\": [\"pattern\"]\n" +
					"}"),
			},
		},
		handleFind,
	)

	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolGrep,
				Description: "在工作区文件内容中检索正则或字面量模式，返回匹配行、文件路径及行号，自动遵循 `.gitignore`。按内容检索代码优先使用 `grep`，避免用 `bash` 执行 `grep`/`rg`。",
				Parameters: json.RawMessage("{\n" +
					"\t\"type\": \"object\",\n" +
					"\t\"properties\": {\n" +
					"\t\t\"pattern\": {\n" +
					"\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\"description\": \"检索模式（默认正则，`literal=true` 时按字面量匹配）\"\n" +
					"\t\t},\n" +
					"\t\t\"path\": {\n" +
					"\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\"description\": \"检索的文件或目录（可选，默认 `.`）\"\n" +
					"\t\t},\n" +
					"\t\t\"glob\": {\n" +
					"\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\"description\": \"按 Glob 模式过滤文件（如 `*.go` 或 `src/**/*.ts`）\"\n" +
					"\t\t},\n" +
					"\t\t\"ignore_case\": {\n" +
					"\t\t\t\"type\": \"boolean\",\n" +
					"\t\t\t\"description\": \"是否忽略大小写（默认 `false`）\"\n" +
					"\t\t},\n" +
					"\t\t\"literal\": {\n" +
					"\t\t\t\"type\": \"boolean\",\n" +
					"\t\t\t\"description\": \"是否按字面量匹配（默认 `false`）\"\n" +
					"\t\t},\n" +
					"\t\t\"context\": {\n" +
					"\t\t\t\"type\": \"integer\",\n" +
					"\t\t\t\"description\": \"匹配行前后附带的上下文行数（默认 0）\"\n" +
					"\t\t},\n" +
					"\t\t\"limit\": {\n" +
					"\t\t\t\"type\": \"integer\",\n" +
					"\t\t\t\"description\": \"最大返回匹配数（可选，默认 100）\"\n" +
					"\t\t}\n" +
					"\t},\n" +
					"\t\"required\": [\"pattern\"]\n" +
					"}"),
			},
		},
		handleGrep,
	)

	r.Register(
		ToolDefinition{
			Type: "function",
			Function: FunctionSchema{
				Name:        ToolBash,
				Description: "在项目工作区执行非交互式 Shell 命令（无 `stdin`）。仅用于专用工具未覆盖的操作，如 Git 状态/差异查看与提交、文件移动/删除、运行测试/构建/脚本等；常规读写与检索请使用 `read`/`edit`/`write`/`ls`/`find`/`grep`。",
				Parameters: json.RawMessage(`{
					"type": "object",
					"properties": {
						"command": {
							"type": "string",
							"description": "要执行的 Shell 命令行"
						},
						"timeout_ms": {
							"type": "integer",
							"description": "可选超时时间（单位毫秒）"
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
				Description: "在需要澄清业务歧义、确认中大型改动方案或确认未授权的高风险操作时，向用户发起一个或多个结构化问题（可附带选项）。调用后将阻塞直至用户回复。",
				Parameters: json.RawMessage("{\n" +
					"\t\"type\": \"object\",\n" +
					"\t\"properties\": {\n" +
					"\t\t\"questions\": {\n" +
					"\t\t\t\"type\": \"array\",\n" +
					"\t\t\t\"description\": \"呈现给用户的问题列表\",\n" +
					"\t\t\t\"items\": {\n" +
					"\t\t\t\t\"type\": \"object\",\n" +
					"\t\t\t\t\"properties\": {\n" +
					"\t\t\t\t\t\"id\": {\n" +
					"\t\t\t\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\t\t\t\"description\": \"问题可选唯一标识\"\n" +
					"\t\t\t\t\t},\n" +
					"\t\t\t\t\t\"header\": {\n" +
					"\t\t\t\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\t\t\t\"description\": \"简短分组标题或标签\"\n" +
					"\t\t\t\t\t},\n" +
					"\t\t\t\t\t\"question\": {\n" +
					"\t\t\t\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\t\t\t\"description\": \"展示给用户的完整问题文案\"\n" +
					"\t\t\t\t\t},\n" +
					"\t\t\t\t\t\"options\": {\n" +
					"\t\t\t\t\t\t\"type\": \"array\",\n" +
					"\t\t\t\t\t\t\"description\": \"可选选项列表（省略则为自由输入）\",\n" +
					"\t\t\t\t\t\t\"items\": {\n" +
					"\t\t\t\t\t\t\t\"type\": \"object\",\n" +
					"\t\t\t\t\t\t\t\"properties\": {\n" +
					"\t\t\t\t\t\t\t\t\"label\": {\n" +
					"\t\t\t\t\t\t\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\t\t\t\t\t\t\"description\": \"选项标签\"\n" +
					"\t\t\t\t\t\t\t\t},\n" +
					"\t\t\t\t\t\t\t\t\"description\": {\n" +
					"\t\t\t\t\t\t\t\t\t\"type\": \"string\",\n" +
					"\t\t\t\t\t\t\t\t\t\"description\": \"该选项的可选说明\"\n" +
					"\t\t\t\t\t\t\t\t}\n" +
					"\t\t\t\t\t\t\t},\n" +
					"\t\t\t\t\t\t\t\"required\": [\"label\"]\n" +
					"\t\t\t\t\t\t}\n" +
					"\t\t\t\t\t},\n" +
					"\t\t\t\t\t\"multiple\": {\n" +
					"\t\t\t\t\t\t\"type\": \"boolean\",\n" +
					"\t\t\t\t\t\t\"description\": \"是否允许多选（默认 `false`）\"\n" +
					"\t\t\t\t\t}\n" +
					"\t\t\t\t},\n" +
					"\t\t\t\t\"required\": [\"question\"]\n" +
					"\t\t\t}\n" +
					"\t\t}\n" +
					"\t},\n" +
					"\t\"required\": [\"questions\"]\n" +
					"}"),
			},
		},
		handleAskUser,
	)
}
