package acp

import (
	"os"
	"strings"

	acpsdk "github.com/coder/acp-go-sdk"

	"devplatform/internal/core/agents"
)

func splitModelVariant(raw string) (modelID, variant string) {
	trimmed := strings.TrimSpace(raw)
	if idx := strings.IndexByte(trimmed, '#'); idx >= 0 {
		return strings.TrimSpace(trimmed[:idx]), strings.TrimSpace(trimmed[idx+1:])
	}
	return trimmed, ""
}

func findModelConfigID(options []acpsdk.SessionConfigOption) acpsdk.SessionConfigId {
	for _, opt := range options {
		if opt.Select == nil {
			continue
		}
		if opt.Select.Category != nil && *opt.Select.Category == acpsdk.SessionConfigOptionCategoryModel {
			return opt.Select.Id
		}
		if opt.Select.Id == "model" {
			return opt.Select.Id
		}
	}
	return ""
}

func findThoughtLevelConfigID(options []acpsdk.SessionConfigOption) acpsdk.SessionConfigId {
	for _, opt := range options {
		if opt.Select == nil {
			continue
		}
		if opt.Select.Category != nil && *opt.Select.Category == acpsdk.SessionConfigOptionCategoryThoughtLevel {
			return opt.Select.Id
		}
		if opt.Select.Id == "thought_level" {
			return opt.Select.Id
		}
	}
	return ""
}

func flattenSelectOptions(opts acpsdk.SessionConfigSelectOptions) []acpsdk.SessionConfigSelectOption {
	if opts.Ungrouped != nil {
		return []acpsdk.SessionConfigSelectOption(*opts.Ungrouped)
	}
	if opts.Grouped != nil {
		var out []acpsdk.SessionConfigSelectOption
		for _, g := range *opts.Grouped {
			out = append(out, g.Options...)
		}
		return out
	}
	return nil
}

// ExtractThoughtLevels returns the thought-level variant IDs advertised in ACP ConfigOptions.
func ExtractThoughtLevels(options []acpsdk.SessionConfigOption) []string {
	id := findThoughtLevelConfigID(options)
	if id == "" {
		return nil
	}
	for _, opt := range options {
		if opt.Select == nil || opt.Select.Id != id {
			continue
		}
		flat := flattenSelectOptions(opt.Select.Options)
		if len(flat) == 0 {
			return nil
		}
		variants := make([]string, 0, len(flat))
		for _, item := range flat {
			v := strings.TrimSpace(string(item.Value))
			if v != "" {
				variants = append(variants, v)
			}
		}
		return variants
	}
	return nil
}

// ExtractModelsFromConfigOptions converts ACP session ConfigOptions (model + thought_level)
// into platform ModelInfo entries supporting model#variant selection.
func ExtractModelsFromConfigOptions(
	backend agents.BackendID,
	initCaps acpsdk.AgentCapabilities,
	options []acpsdk.SessionConfigOption,
	inferProvider ...func(backend agents.BackendID, modelID string) string,
) []agents.ModelInfo {
	modelConfigID := findModelConfigID(options)
	if modelConfigID == "" {
		return nil
	}
	variants := ExtractThoughtLevels(options)

	var customInfer func(agents.BackendID, string) string
	if len(inferProvider) > 0 {
		customInfer = inferProvider[0]
	}

	var models []agents.ModelInfo
	for _, opt := range options {
		if opt.Select == nil || opt.Select.Id != modelConfigID {
			continue
		}
		for _, item := range flattenSelectOptions(opt.Select.Options) {
			modelID := strings.TrimSpace(string(item.Value))
			if modelID == "" {
				continue
			}
			name := strings.TrimSpace(item.Name)
			if name == "" {
				name = modelID
			}
			var modelVariants []string
			if len(variants) > 0 {
				modelVariants = append([]string(nil), variants...)
			}
			provider := ""
			if customInfer != nil {
				provider = strings.TrimSpace(customInfer(backend, modelID))
			}
			if provider == "" {
				provider = inferModelProvider(backend, modelID)
			}
			models = append(models, agents.ModelInfo{
				ID:             modelID,
				Name:           name,
				Provider:       provider,
				Variants:       modelVariants,
				SupportsImages: initCaps.PromptCapabilities.Image,
				Enabled:        true,
			})
		}
		break
	}
	return models
}

// ExtractDefaultModelFromConfigOptions returns the active "model" or "model#thought_level"
// identifier reported by ACP ConfigOptions, or empty when unset.
func ExtractDefaultModelFromConfigOptions(options []acpsdk.SessionConfigOption) string {
	modelConfigID := findModelConfigID(options)
	if modelConfigID == "" {
		return ""
	}
	var modelID, thoughtLevel string
	tlConfigID := findThoughtLevelConfigID(options)
	for _, opt := range options {
		if opt.Select == nil {
			continue
		}
		if opt.Select.Id == modelConfigID {
			modelID = strings.TrimSpace(string(opt.Select.CurrentValue))
		} else if tlConfigID != "" && opt.Select.Id == tlConfigID {
			thoughtLevel = strings.TrimSpace(string(opt.Select.CurrentValue))
		}
	}
	if modelID == "" {
		return ""
	}
	if thoughtLevel != "" {
		return modelID + "#" + thoughtLevel
	}
	return modelID
}

// ConvertAvailableCommands normalizes ACP AvailableCommandsUpdate items into
// platform slash command entries.
func ConvertAvailableCommands(cmds []acpsdk.AvailableCommand) []agents.PlatformCommand {
	if len(cmds) == 0 {
		return []agents.PlatformCommand{}
	}
	out := make([]agents.PlatformCommand, 0, len(cmds))
	for _, cmd := range cmds {
		name := strings.TrimSpace(cmd.Name)
		if name == "" {
			continue
		}
		hint := ""
		if cmd.Input != nil && cmd.Input.Unstructured != nil {
			hint = strings.TrimSpace(cmd.Input.Unstructured.Hint)
		}
		out = append(out, agents.PlatformCommand{
			Name:         name,
			Description:  strings.TrimSpace(cmd.Description),
			Category:     agents.CommandCategoryPrompt,
			ArgumentHint: hint,
		})
	}
	return out
}

func inferModelProvider(backend agents.BackendID, modelID string) string {
	lower := strings.ToLower(modelID)
	if slash := strings.IndexByte(lower, '/'); slash > 0 {
		return strings.TrimSpace(lower[:slash])
	}
	switch {
	case strings.Contains(lower, "gemini"):
		return "google"
	case strings.Contains(lower, "claude"):
		return "anthropic"
	case strings.Contains(lower, "gpt"):
		return "openai"
	default:
		return string(backend)
	}
}

func resolveSelfExecutable(custom string) string {
	if strings.TrimSpace(custom) != "" {
		return custom
	}
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		return exe
	}
	return "platform"
}

// BuildAdaptiveMCPServers constructs the ACP McpServers payload for the platform
// unified MCP gateway: direct Streamable HTTP when advertised by AgentCapabilities,
// otherwise stdio via the platform's HTTP-to-stdio bridge subcommand.
func BuildAdaptiveMCPServers(caps acpsdk.McpCapabilities, cfg agents.MCPGatewayConfig, selfExecutable string) []acpsdk.McpServer {
	url := strings.TrimSpace(cfg.URL)
	if url == "" {
		return []acpsdk.McpServer{}
	}
	name := strings.TrimSpace(cfg.ServerName)
	if name == "" {
		name = "dev_platform"
	}
	token := strings.TrimSpace(cfg.BearerToken)

	if caps.Http {
		var headers []acpsdk.HttpHeader
		if token != "" {
			headers = append(headers, acpsdk.HttpHeader{
				Name:  "Authorization",
				Value: "Bearer " + token,
			})
		}
		return []acpsdk.McpServer{{
			Http: &acpsdk.McpServerHttpInline{
				Name:    name,
				Type:    "http",
				Url:     url,
				Headers: headers,
			},
		}}
	}

	var env []acpsdk.EnvVariable
	if token != "" {
		env = append(env, acpsdk.EnvVariable{
			Name:  "PLATFORM_MCP_TOKEN",
			Value: token,
		})
	}
	return []acpsdk.McpServer{{
		Stdio: &acpsdk.McpServerStdio{
			Name:    name,
			Command: resolveSelfExecutable(selfExecutable),
			Args:    []string{"mcp-stdio", "-url", url},
			Env:     env,
		},
	}}
}
