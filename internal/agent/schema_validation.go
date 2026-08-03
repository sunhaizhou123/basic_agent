package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cloudwego/eino/schema"
)

var ErrInvalidToolArguments = errors.New("tool arguments do not match input schema")

func validateToolArguments(info *schema.ToolInfo, raw string) (string, error) {
	if info == nil {
		return "", fmt.Errorf("%w: tool definition is missing", ErrInvalidToolArguments)
	}

	var value any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", fmt.Errorf("%w: invalid JSON: %v", ErrInvalidToolArguments, err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidToolArguments, err)
	}

	object, isObject := value.(map[string]any)
	if !isObject {
		return "", fmt.Errorf("%w: arguments must be a JSON object", ErrInvalidToolArguments)
	}

	if info.ParamsOneOf == nil {
		if len(object) != 0 {
			return "", fmt.Errorf("%w: tool accepts no arguments", ErrInvalidToolArguments)
		}
	} else {
		inputSchema, err := info.ParamsOneOf.ToJSONSchema()
		if err != nil {
			return "", fmt.Errorf("%w: resolve schema: %v", ErrInvalidToolArguments, err)
		}
		encodedSchema, err := json.Marshal(inputSchema)
		if err != nil {
			return "", fmt.Errorf("%w: encode schema: %v", ErrInvalidToolArguments, err)
		}
		var genericSchema any
		schemaDecoder := json.NewDecoder(bytes.NewReader(encodedSchema))
		schemaDecoder.UseNumber()
		if err := schemaDecoder.Decode(&genericSchema); err != nil {
			return "", fmt.Errorf("%w: decode schema: %v", ErrInvalidToolArguments, err)
		}
		if err := validateJSONSchemaValue(value, genericSchema, genericSchema, "$"); err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalidToolArguments, err)
		}
	}

	canonical, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("%w: canonicalize JSON: %v", ErrInvalidToolArguments, err)
	}
	return string(canonical), nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	switch {
	case errors.Is(err, io.EOF):
		return nil
	case err == nil:
		return errors.New("multiple JSON values are not allowed")
	default:
		return fmt.Errorf("invalid trailing data: %v", err)
	}
}

func validateJSONSchemaValue(value, schemaValue, root any, path string) error {
	if allowed, ok := schemaValue.(bool); ok {
		if allowed {
			return nil
		}
		return fmt.Errorf("%s is rejected by schema", path)
	}
	definition, ok := schemaValue.(map[string]any)
	if !ok {
		return fmt.Errorf("%s has an invalid schema definition", path)
	}

	if ref, _ := definition["$ref"].(string); ref != "" {
		resolved, err := resolveLocalSchemaRef(root, ref)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		return validateJSONSchemaValue(value, resolved, root, path)
	}

	if schemas, ok := definition["allOf"].([]any); ok {
		for _, candidate := range schemas {
			if err := validateJSONSchemaValue(value, candidate, root, path); err != nil {
				return err
			}
		}
	}
	if schemas, ok := definition["anyOf"].([]any); ok {
		matched := false
		for _, candidate := range schemas {
			if validateJSONSchemaValue(value, candidate, root, path) == nil {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s does not match any allowed schema", path)
		}
	}
	if schemas, ok := definition["oneOf"].([]any); ok {
		matches := 0
		for _, candidate := range schemas {
			if validateJSONSchemaValue(value, candidate, root, path) == nil {
				matches++
			}
		}
		if matches != 1 {
			return fmt.Errorf("%s must match exactly one schema", path)
		}
	}

	if enum, ok := definition["enum"].([]any); ok {
		matched := false
		for _, candidate := range enum {
			if reflect.DeepEqual(candidate, value) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s is not an allowed value", path)
		}
	}
	if constant, exists := definition["const"]; exists && !reflect.DeepEqual(constant, value) {
		return fmt.Errorf("%s does not equal the required constant", path)
	}

	// Handle the "not" keyword: value must NOT match the sub-schema.
	if notSchema, ok := definition["not"].(map[string]any); ok {
		if err := validateJSONSchemaValue(value, notSchema, root, path); err == nil {
			return fmt.Errorf("%s must not match the \"not\" sub-schema", path)
		}
	}

	// Handle the "format" keyword with basic validation for common formats.
	if format, ok := definition["format"].(string); ok {
		if str, isStr := value.(string); isStr {
			switch format {
			case "email":
				if !strings.Contains(str, "@") || !strings.Contains(str, ".") {
					return fmt.Errorf("%s is not a valid email", path)
				}
			case "uri", "url":
				if !strings.HasPrefix(str, "http://") && !strings.HasPrefix(str, "https://") {
					return fmt.Errorf("%s is not a valid URI", path)
				}
			}
		}
	}

	if expected, exists := definition["type"]; exists && !matchesJSONType(value, expected) {
		return fmt.Errorf("%s has type %s, expected %v", path, jsonTypeName(value), expected)
	}

	switch typed := value.(type) {
	case map[string]any:
		if err := validateJSONObject(typed, definition, root, path); err != nil {
			return err
		}
	case []any:
		if err := validateJSONArray(typed, definition, root, path); err != nil {
			return err
		}
	case string:
		if err := validateJSONString(typed, definition, path); err != nil {
			return err
		}
	case json.Number:
		if err := validateJSONNumber(typed, definition, path); err != nil {
			return err
		}
	}
	return nil
}

func validateJSONObject(value map[string]any, definition map[string]any, root any, path string) error {
	if required, ok := definition["required"].([]any); ok {
		for _, item := range required {
			name, ok := item.(string)
			if !ok {
				return fmt.Errorf("%s has an invalid required declaration", path)
			}
			if _, exists := value[name]; !exists {
				return fmt.Errorf("%s.%s is required", path, name)
			}
		}
	}

	properties, _ := definition["properties"].(map[string]any)
	for name, child := range value {
		propertySchema, known := properties[name]
		if known {
			if err := validateJSONSchemaValue(child, propertySchema, root, path+"."+name); err != nil {
				return err
			}
			continue
		}
		additional, specified := definition["additionalProperties"]
		if !specified {
			continue
		}
		if allowed, ok := additional.(bool); ok {
			if !allowed {
				return fmt.Errorf("%s.%s is not an allowed property", path, name)
			}
			continue
		}
		if err := validateJSONSchemaValue(child, additional, root, path+"."+name); err != nil {
			return err
		}
	}
	return nil
}

func validateJSONArray(value []any, definition map[string]any, root any, path string) error {
	if min, ok := jsonIntegerKeyword(definition, "minItems"); ok && len(value) < min {
		return fmt.Errorf("%s has fewer than %d items", path, min)
	}
	if max, ok := jsonIntegerKeyword(definition, "maxItems"); ok && len(value) > max {
		return fmt.Errorf("%s has more than %d items", path, max)
	}
	if itemSchema, exists := definition["items"]; exists {
		for i, item := range value {
			if err := validateJSONSchemaValue(item, itemSchema, root, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateJSONString(value string, definition map[string]any, path string) error {
	length := utf8.RuneCountInString(value)
	if min, ok := jsonIntegerKeyword(definition, "minLength"); ok && length < min {
		return fmt.Errorf("%s is shorter than %d characters", path, min)
	}
	if max, ok := jsonIntegerKeyword(definition, "maxLength"); ok && length > max {
		return fmt.Errorf("%s is longer than %d characters", path, max)
	}
	if pattern, _ := definition["pattern"].(string); pattern != "" {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return fmt.Errorf("%s uses an invalid schema pattern: %v", path, err)
		}
		if !re.MatchString(value) {
			return fmt.Errorf("%s does not match the required pattern", path)
		}
	}
	return nil
}

func validateJSONNumber(value json.Number, definition map[string]any, path string) error {
	number, err := strconv.ParseFloat(value.String(), 64)
	if err != nil {
		return fmt.Errorf("%s is not a valid number", path)
	}
	for keyword, compare := range map[string]func(float64, float64) bool{
		"minimum":          func(v, limit float64) bool { return v >= limit },
		"maximum":          func(v, limit float64) bool { return v <= limit },
		"exclusiveMinimum": func(v, limit float64) bool { return v > limit },
		"exclusiveMaximum": func(v, limit float64) bool { return v < limit },
	} {
		if rawLimit, exists := definition[keyword]; exists {
			limit, ok := asFloat64(rawLimit)
			if !ok || !compare(number, limit) {
				return fmt.Errorf("%s violates %s", path, keyword)
			}
		}
	}
	return nil
}

func matchesJSONType(value, expected any) bool {
	if name, ok := expected.(string); ok {
		return matchesSingleJSONType(value, name)
	}
	if names, ok := expected.([]any); ok {
		for _, candidate := range names {
			if name, ok := candidate.(string); ok && matchesSingleJSONType(value, name) {
				return true
			}
		}
	}
	return false
}

func matchesSingleJSONType(value any, expected string) bool {
	switch expected {
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "null":
		return value == nil
	case "number":
		_, ok := value.(json.Number)
		return ok
	case "integer":
		number, ok := value.(json.Number)
		if !ok {
			return false
		}
		_, err := strconv.ParseInt(number.String(), 10, 64)
		return err == nil
	default:
		return false
	}
}

func jsonTypeName(value any) string {
	switch value.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case bool:
		return "boolean"
	case nil:
		return "null"
	case json.Number:
		return "number"
	default:
		return fmt.Sprintf("%T", value)
	}
}

func resolveLocalSchemaRef(root any, ref string) (any, error) {
	if ref == "#" {
		return root, nil
	}
	if !strings.HasPrefix(ref, "#/") {
		return nil, fmt.Errorf("external schema reference %q is not allowed", ref)
	}
	current := root
	for _, encodedPart := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		part := strings.ReplaceAll(strings.ReplaceAll(encodedPart, "~1", "/"), "~0", "~")
		object, ok := current.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("schema reference %q cannot be resolved", ref)
		}
		current, ok = object[part]
		if !ok {
			return nil, fmt.Errorf("schema reference %q cannot be resolved", ref)
		}
	}
	return current, nil
}

func jsonIntegerKeyword(definition map[string]any, name string) (int, bool) {
	raw, exists := definition[name]
	if !exists {
		return 0, false
	}
	switch value := raw.(type) {
	case json.Number:
		parsed, err := strconv.Atoi(value.String())
		return parsed, err == nil
	case float64:
		return int(value), value == float64(int(value))
	default:
		return 0, false
	}
}

func asFloat64(value any) (float64, bool) {
	switch typed := value.(type) {
	case json.Number:
		parsed, err := strconv.ParseFloat(typed.String(), 64)
		return parsed, err == nil
	case float64:
		return typed, true
	default:
		return 0, false
	}
}
