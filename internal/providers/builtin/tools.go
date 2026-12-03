package builtin

import (
	"encoding/json"

	"devplatform/internal/providers/builtin/tools"
)

// requiresApproval reports whether a tool mutates the workspace, executes
// processes, or is an external MCP tool marked for confirmation.
func requiresApproval(toolName string, externalMeta *ExternalToolDef) bool {
	if externalMeta != nil {
		return externalMeta.RequireApproval
	}
	switch toolName {
	case tools.ToolWriteFile, tools.ToolEditFile, tools.ToolExecuteCommand:
		return true
	default:
		return false
	}
}

// buildSchemas renders the registry's tool definitions (and any dynamically
// mounted external/MCP tools) for the wire format.
func buildSchemas(registry *tools.Registry, external []ExternalToolDef) ([]toolSchema, map[string]ExternalToolDef) {
	definitions := registry.Definitions()
	schemas := make([]toolSchema, 0, len(definitions)+len(external))
	builtinNames := make(map[string]bool, len(definitions))
	for _, definition := range definitions {
		builtinNames[definition.Function.Name] = true
		schemas = append(schemas, toolSchema{
			Type: "function",
			Function: toolFunctionSpec{
				Name:        definition.Function.Name,
				Description: definition.Function.Description,
				// Parameters is already a raw JSON schema object.
				Parameters: mustRawObject(definition.Function.Parameters),
			},
		})
	}
	extMap := make(map[string]ExternalToolDef, len(external))
	for _, ext := range external {
		if ext.Name == "" || builtinNames[ext.Name] {
			continue
		}
		extMap[ext.Name] = ext
		schemas = append(schemas, toolSchema{
			Type: "function",
			Function: toolFunctionSpec{
				Name:        ext.Name,
				Description: ext.Description,
				Parameters:  mustRawObject(ext.Parameters),
			},
		})
	}
	return schemas, extMap
}

// mustRawObject converts a raw JSON schema into the parameters map shape the
// completer re-encodes; the conversion must never fail because the input came
// from the registry's own literals.
func mustRawObject(raw json.RawMessage) map[string]any {
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return out
}
