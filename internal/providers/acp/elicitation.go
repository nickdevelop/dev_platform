package acp

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	acpsdk "github.com/coder/acp-go-sdk"

	"devplatform/internal/core/agents"
)

func derefString(ptr *string) string {
	if ptr == nil {
		return ""
	}
	return strings.TrimSpace(*ptr)
}

func convertEnumOptions(opts []acpsdk.EnumOption) []agents.FormOption {
	if len(opts) == 0 {
		return nil
	}
	out := make([]agents.FormOption, 0, len(opts))
	for _, opt := range opts {
		label := strings.TrimSpace(opt.Title)
		if label == "" {
			label = opt.Const
		}
		out = append(out, agents.FormOption{
			Value:       opt.Const,
			Label:       label,
			Description: derefString(opt.Description),
		})
	}
	return out
}

func convertPlainEnumOptions(values []string) []agents.FormOption {
	if len(values) == 0 {
		return nil
	}
	out := make([]agents.FormOption, 0, len(values))
	for _, val := range values {
		out = append(out, agents.FormOption{
			Value: val,
			Label: val,
		})
	}
	return out
}

func isPlainStringProperty(prop acpsdk.ElicitationPropertySchema) bool {
	return prop.String != nil && len(prop.String.Enum) == 0 && len(prop.String.OneOf) == 0
}

func isSelectableProperty(prop acpsdk.ElicitationPropertySchema) bool {
	if prop.String != nil {
		return len(prop.String.OneOf) > 0 || len(prop.String.Enum) > 0
	}
	if prop.Array != nil {
		return prop.Array.Items.Titled != nil || prop.Array.Items.String != nil
	}
	return false
}

func findMergedCustomPairs(schema acpsdk.ElicitationSchema) (baseToCustom map[string]string, customToBase map[string]string) {
	baseToCustom = make(map[string]string)
	customToBase = make(map[string]string)
	for baseKey, baseProp := range schema.Properties {
		if !isSelectableProperty(baseProp) {
			continue
		}
		ck := baseKey + "_custom"
		customProp, ok := schema.Properties[ck]
		if !ok || !isPlainStringProperty(customProp) {
			continue
		}
		baseToCustom[baseKey] = ck
		customToBase[ck] = baseKey
	}
	return baseToCustom, customToBase
}

func isStringOptionValue(s *acpsdk.ElicitationPropertySchemaString, val string) bool {
	for _, opt := range s.OneOf {
		if opt.Const == val {
			return true
		}
	}
	for _, v := range s.Enum {
		if v == val {
			return true
		}
	}
	return false
}

func isArrayOptionValue(a *acpsdk.ElicitationPropertySchemaArray, val string) bool {
	if a.Items.Titled != nil {
		for _, opt := range a.Items.Titled.AnyOf {
			if opt.Const == val {
				return true
			}
		}
	}
	if a.Items.String != nil {
		for _, v := range a.Items.String.Enum {
			if v == val {
				return true
			}
		}
	}
	return false
}

// convertElicitationSchemaToForm maps an ACP elicitation form request into the
// platform-neutral FormInfo model consumed by the web QuestionQueue.
func convertElicitationSchemaToForm(formID, sessionID string, req *acpsdk.CreateElicitationForm) (agents.FormInfo, error) {
	title := strings.TrimSpace(req.Message)
	if title == "" {
		title = derefString(req.RequestedSchema.Title)
	}
	if title == "" {
		title = "Agent 提问"
	}

	requiredSet := make(map[string]struct{}, len(req.RequestedSchema.Required))
	for _, key := range req.RequestedSchema.Required {
		requiredSet[key] = struct{}{}
	}

	baseToCustom, customToBase := findMergedCustomPairs(req.RequestedSchema)

	keys := make([]string, 0, len(req.RequestedSchema.Properties))
	for key := range req.RequestedSchema.Properties {
		if _, isMergedCustom := customToBase[key]; isMergedCustom {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)

	fields := make([]agents.FormField, 0, len(keys))
	for _, key := range keys {
		prop := req.RequestedSchema.Properties[key]
		_, isRequired := requiredSet[key]
		_, hasCustom := baseToCustom[key]
		field := agents.FormField{
			Key:      key,
			Required: isRequired,
			Custom:   hasCustom,
		}

		switch {
		case prop.String != nil:
			s := prop.String
			field.Type = "string"
			field.Title = derefString(s.Title)
			field.Description = derefString(s.Description)
			if len(s.OneOf) > 0 {
				field.Options = convertEnumOptions(s.OneOf)
			} else if len(s.Enum) > 0 {
				field.Options = convertPlainEnumOptions(s.Enum)
			}
			if s.Default != nil {
				field.Default = *s.Default
			}

		case prop.Array != nil:
			a := prop.Array
			field.Type = "multiselect"
			field.Title = derefString(a.Title)
			field.Description = derefString(a.Description)
			if a.Items.Titled != nil {
				field.Options = convertEnumOptions(a.Items.Titled.AnyOf)
			} else if a.Items.String != nil {
				field.Options = convertPlainEnumOptions(a.Items.String.Enum)
			}
			if a.Default != nil {
				field.Default = a.Default
			}

		case prop.Number != nil:
			n := prop.Number
			field.Type = "number"
			field.Title = derefString(n.Title)
			field.Description = derefString(n.Description)
			if n.Default != nil {
				field.Default = *n.Default
			}

		case prop.Integer != nil:
			i := prop.Integer
			field.Type = "integer"
			field.Title = derefString(i.Title)
			field.Description = derefString(i.Description)
			if i.Default != nil {
				field.Default = *i.Default
			}

		case prop.Boolean != nil:
			b := prop.Boolean
			field.Type = "boolean"
			field.Title = derefString(b.Title)
			field.Description = derefString(b.Description)
			if b.Default != nil {
				field.Default = *b.Default
			}

		default:
			// Fallback to plain string input for unknown/custom property schemas.
			field.Type = "string"
		}

		fields = append(fields, field)
	}

	rawFields, err := json.Marshal(fields)
	if err != nil {
		return agents.FormInfo{}, fmt.Errorf("marshal form fields: %w", err)
	}

	return agents.FormInfo{
		ID:        formID,
		SessionID: sessionID,
		Title:     title,
		Fields:    rawFields,
	}, nil
}

// convertFormAnswerToElicitationContent validates and converts user answers into
// typed ACP ElicitationContentValue entries matching the requested schema.
func convertFormAnswerToElicitationContent(schema acpsdk.ElicitationSchema, answer map[string]any) (map[string]acpsdk.ElicitationContentValue, error) {
	requiredSet := make(map[string]struct{}, len(schema.Required))
	for _, key := range schema.Required {
		requiredSet[key] = struct{}{}
	}

	baseToCustom, customToBase := findMergedCustomPairs(schema)

	content := make(map[string]acpsdk.ElicitationContentValue, len(schema.Properties))
	for key, prop := range schema.Properties {
		if _, isMergedCustom := customToBase[key]; isMergedCustom {
			continue
		}
		_, isRequired := requiredSet[key]
		raw, exists := answer[key]
		if !exists || raw == nil {
			if isRequired {
				return nil, fmt.Errorf("missing required field %q", key)
			}
			continue
		}

		switch {
		case prop.String != nil:
			val, err := coerceString(raw)
			if err != nil {
				return nil, fmt.Errorf("field %q: %w", key, err)
			}
			if isRequired && strings.TrimSpace(val) == "" {
				return nil, fmt.Errorf("missing required field %q", key)
			}
			if !isRequired && val == "" {
				continue
			}
			if ck, hasCustom := baseToCustom[key]; hasCustom && !isStringOptionValue(prop.String, val) {
				if strings.TrimSpace(val) != "" {
					content[ck] = acpsdk.NewElicitationContentValueString(val)
				}
			} else {
				content[key] = acpsdk.NewElicitationContentValueString(val)
			}

		case prop.Integer != nil:
			if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
				if isRequired {
					return nil, fmt.Errorf("missing required field %q", key)
				}
				continue
			}
			val, err := coerceInt64(raw)
			if err != nil {
				return nil, fmt.Errorf("field %q: %w", key, err)
			}
			content[key] = acpsdk.NewElicitationContentValueInteger(val)

		case prop.Number != nil:
			if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
				if isRequired {
					return nil, fmt.Errorf("missing required field %q", key)
				}
				continue
			}
			val, err := coerceFloat64(raw)
			if err != nil {
				return nil, fmt.Errorf("field %q: %w", key, err)
			}
			content[key] = acpsdk.NewElicitationContentValueNumber(val)

		case prop.Boolean != nil:
			val, err := coerceBool(raw)
			if err != nil {
				return nil, fmt.Errorf("field %q: %w", key, err)
			}
			content[key] = acpsdk.NewElicitationContentValueBoolean(val)

		case prop.Array != nil:
			val, err := coerceStringSlice(raw)
			if err != nil {
				return nil, fmt.Errorf("field %q: %w", key, err)
			}
			if isRequired && len(val) == 0 {
				return nil, fmt.Errorf("missing required field %q", key)
			}
			if ck, hasCustom := baseToCustom[key]; hasCustom {
				var selected, customs []string
				for _, item := range val {
					if isArrayOptionValue(prop.Array, item) {
						selected = append(selected, item)
					} else if strings.TrimSpace(item) != "" {
						customs = append(customs, item)
					}
				}
				if len(selected) > 0 {
					content[key] = acpsdk.NewElicitationContentValueStringArray(selected...)
				}
				if len(customs) > 0 {
					content[ck] = acpsdk.NewElicitationContentValueString(strings.Join(customs, ", "))
				}
			} else {
				content[key] = acpsdk.NewElicitationContentValueStringArray(val...)
			}

		default:
			val, err := coerceString(raw)
			if err != nil {
				return nil, fmt.Errorf("field %q: %w", key, err)
			}
			content[key] = acpsdk.NewElicitationContentValueString(val)
		}
	}

	return content, nil
}

func coerceString(raw any) (string, error) {
	switch v := raw.(type) {
	case string:
		return v, nil
	case fmt.Stringer:
		return v.String(), nil
	case int, int64, float64, bool:
		return fmt.Sprint(v), nil
	default:
		return "", fmt.Errorf("expected string, got %T", raw)
	}
}

func coerceInt64(raw any) (int64, error) {
	switch v := raw.(type) {
	case int:
		return int64(v), nil
	case int64:
		return v, nil
	case float64:
		if math.Trunc(v) != v {
			return 0, fmt.Errorf("expected integer, got %v", v)
		}
		return int64(v), nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid integer %q", v)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("expected integer, got %T", raw)
	}
}

func coerceFloat64(raw any) (float64, error) {
	switch v := raw.(type) {
	case float64:
		return v, nil
	case int:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 0, fmt.Errorf("invalid number %q", v)
		}
		return f, nil
	default:
		return 0, fmt.Errorf("expected number, got %T", raw)
	}
}

func coerceBool(raw any) (bool, error) {
	switch v := raw.(type) {
	case bool:
		return v, nil
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return false, fmt.Errorf("invalid boolean %q", v)
		}
		return b, nil
	default:
		return false, fmt.Errorf("expected boolean, got %T", raw)
	}
}

func coerceStringSlice(raw any) ([]string, error) {
	switch v := raw.(type) {
	case []string:
		return append([]string(nil), v...), nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, err := coerceString(item)
			if err != nil {
				return nil, err
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected string array, got %T", raw)
	}
}
