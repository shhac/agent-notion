package v3

// Reverse transforms (write direction): normalized values → v3 rich text and
// schema-keyed property maps, plus the JS-style value coercion the encoding
// mirrors. The read direction (v3 records → normalized types) lives in
// transforms.go.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// BuildPropertyValue converts a property value to v3 rich text based on its
// schema type. Complex types that require v3 decoration formats return an
// error with an LLM-facing message rather than silently mis-encoding.
func BuildPropertyValue(value any, schemaType string) (RichText, error) {
	switch schemaType {
	case "title", "text", "url", "email", "phone_number", "select", "status":
		return NewRichText(jsStringOr(value, "")), nil
	case "number":
		return NewRichText(jsStringOr(value, "0")), nil
	case "multi_select":
		if arr, ok := toStringSlice(value); ok {
			return NewRichText(strings.Join(arr, ",")), nil
		}
		return NewRichText(jsStringOr(value, "")), nil
	case "checkbox":
		if isTruthy(value) {
			return NewRichText("Yes"), nil
		}
		return NewRichText("No"), nil
	case "date":
		return buildDateValue(value)
	case "relation":
		return nil, fmt.Errorf(`Property type "relation" requires v3 decoration format (‣ with "p" decoration). ` +
			`Use the official API backend for relation properties, or pass pre-formatted v3 rich text.`)
	case "person", "people":
		return nil, fmt.Errorf(`Property type %q requires v3 decoration format (‣ with "u" decoration). `+
			`Use the official API backend for people properties, or pass pre-formatted v3 rich text.`, schemaType)
	case "files":
		return nil, fmt.Errorf(`Property type "files" requires complex v3 format. ` +
			`Use the official API backend for file properties.`)
	default:
		return NewRichText(jsStringOr(value, "")), nil
	}
}

// buildDateValue encodes "YYYY-MM-DD" or {"start","end"} as a v3 date mention.
func buildDateValue(value any) (RichText, error) {
	var start, end string
	switch v := value.(type) {
	case string:
		start = v
	case map[string]any:
		start, _ = v["start"].(string)
		end, _ = v["end"].(string)
	}
	if !isISODate(start) || (end != "" && !isISODate(end)) {
		return nil, fmt.Errorf(`Property type "date" takes "YYYY-MM-DD" or {"start":"YYYY-MM-DD","end":"YYYY-MM-DD"}, got %v.`, value)
	}
	mention := map[string]any{"type": "date", "start_date": start}
	if end != "" {
		mention["type"] = "daterange"
		mention["end_date"] = end
	}
	return RichText{{Text: "‣", Decorations: []Decoration{{Type: "d", Args: []any{mention}}}}}, nil
}

func isISODate(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

// MapPropertiesToSchema maps human-readable property names to schema-ID-keyed
// v3 property values. The title property is skipped and names with no matching
// schema entry are dropped. Property keys and schema lookups are iterated in
// sorted order for deterministic output.
func MapPropertiesToSchema(properties map[string]any, schema map[string]PropertySchema) (map[string]RichText, error) {
	mapped := make(map[string]RichText)
	for _, name := range sortedAnyKeys(properties) {
		if name == "Name" || name == "title" {
			continue
		}
		schemaKey, entry, ok := findSchemaByName(schema, name)
		if !ok {
			continue
		}
		rt, err := BuildPropertyValue(properties[name], entry.Type)
		if err != nil {
			return nil, err
		}
		mapped[schemaKey] = rt
	}
	return mapped, nil
}

// findSchemaByName returns the schema key + entry whose Name matches, checking
// keys in sorted order for deterministic resolution.
func findSchemaByName(schema map[string]PropertySchema, name string) (string, PropertySchema, bool) {
	for _, key := range sortedSchemaKeys(schema) {
		if schema[key].Name == name {
			return key, schema[key], true
		}
	}
	return "", PropertySchema{}, false
}

// sortedAnyKeys returns a map's keys in sorted order for deterministic output.
func sortedAnyKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// --- JS-style value coercion (write direction) ---

// jsStringOr mimics TS `String(value ?? def)`: nil yields def, otherwise the
// value is stringified JS-style.
func jsStringOr(value any, def string) string {
	if value == nil {
		return def
	}
	return jsString(value)
}

func jsString(value any) string {
	switch x := value.(type) {
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	default:
		return fmt.Sprintf("%v", x)
	}
}

func toStringSlice(value any) ([]string, bool) {
	switch arr := value.(type) {
	case []string:
		return arr, true
	case []any:
		out := make([]string, len(arr))
		for i, v := range arr {
			out[i] = jsString(v)
		}
		return out, true
	default:
		return nil, false
	}
}

// isTruthy mirrors JS truthiness for checkbox coercion.
func isTruthy(value any) bool {
	switch x := value.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case int:
		return x != 0
	default:
		return true
	}
}
