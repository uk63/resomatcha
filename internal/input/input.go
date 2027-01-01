package input

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	minInt64Float   = -9223372036854775808.0 // -2^63, exact in float64
	maxInt64FloatEx = 9223372036854775808.0  // +2^63, exact in float64 (exclusive upper bound)
)

// ParseJSONInt extracts an optional integer field from a decoded JSON object map.
// Missing keys return def. Explicit null, non-numeric types, decimals (e.g. 48000.9),
// NaN/Inf, and integer overflows are rejected with an error.
func ParseJSONInt(m map[string]any, key string, def int) (int, error) {
	if m == nil {
		return def, nil
	}
	raw, exists := m[key]
	if !exists {
		return def, nil
	}
	switch v := raw.(type) {
	case nil:
		return 0, fmt.Errorf("%s must be an integer, got null", key)
	case json.Number:
		s := strings.TrimSpace(string(v))
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < math.MinInt || n > math.MaxInt {
			return 0, fmt.Errorf("%s must be a valid integer", key)
		}
		return int(n), nil
	case int:
		return v, nil
	case int64:
		if v < math.MinInt || v > math.MaxInt {
			return 0, fmt.Errorf("%s is out of integer range", key)
		}
		return int(v), nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Trunc(v) != v {
			return 0, fmt.Errorf("%s must be an integer", key)
		}
		if v < minInt64Float || v >= maxInt64FloatEx {
			return 0, fmt.Errorf("%s is out of integer range", key)
		}
		n := int64(v)
		if n < math.MinInt || n > math.MaxInt {
			return 0, fmt.Errorf("%s is out of integer range", key)
		}
		return int(n), nil
	default:
		return 0, fmt.Errorf("%s must be an integer", key)
	}
}

// ParseJSONIntPtr extracts an optional pointer-to-integer field from a JSON object map.
// Missing keys return (nil, nil); present keys must be valid integers (null is rejected).
func ParseJSONIntPtr(m map[string]any, key string) (*int, error) {
	if m == nil {
		return nil, nil
	}
	if _, exists := m[key]; !exists {
		return nil, nil
	}
	v, err := ParseJSONInt(m, key, 0)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// ParseJSONFloat extracts an optional finite floating-point field from a JSON object map.
// Missing keys return def. Explicit null, strings, booleans, NaN/Inf, and overflows are rejected.
func ParseJSONFloat(m map[string]any, key string, def float64) (float64, error) {
	if m == nil {
		return def, nil
	}
	raw, exists := m[key]
	if !exists {
		return def, nil
	}
	switch v := raw.(type) {
	case nil:
		return 0, fmt.Errorf("%s must be a finite number, got null", key)
	case json.Number:
		f, err := strconv.ParseFloat(strings.TrimSpace(string(v)), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, fmt.Errorf("%s must be a finite number", key)
		}
		return f, nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, fmt.Errorf("%s must be a finite number", key)
		}
		return v, nil
	case int:
		return float64(v), nil
	case int64:
		return float64(v), nil
	default:
		return 0, fmt.Errorf("%s must be a finite number", key)
	}
}

// ParseJSONBool extracts an optional boolean field from a JSON object map.
// Missing keys return def. Explicit null, strings, numbers, and other types are rejected.
func ParseJSONBool(m map[string]any, key string, def bool) (bool, error) {
	if m == nil {
		return def, nil
	}
	raw, exists := m[key]
	if !exists {
		return def, nil
	}
	switch v := raw.(type) {
	case nil:
		return false, fmt.Errorf("%s must be a boolean, got null", key)
	case bool:
		return v, nil
	default:
		return false, fmt.Errorf("%s must be a boolean", key)
	}
}

// ParseJSONString extracts an optional trimmed string field from a JSON object map.
// Missing keys return def. Explicit null and non-string types are rejected.
// When allowEmpty is false, an explicit empty or whitespace-only string is also rejected.
func ParseJSONString(m map[string]any, key string, def string, allowEmpty bool) (string, error) {
	if m == nil {
		return def, nil
	}
	raw, exists := m[key]
	if !exists {
		return def, nil
	}
	switch v := raw.(type) {
	case nil:
		return "", fmt.Errorf("%s must be a string, got null", key)
	case string:
		s := strings.TrimSpace(v)
		if !allowEmpty && s == "" {
			return "", fmt.Errorf("%s must not be empty", key)
		}
		return s, nil
	default:
		return "", fmt.Errorf("%s must be a string", key)
	}
}

// ParseJSONStringSlice extracts an optional array of strings from a JSON object map.
// Missing keys return (nil, nil). Explicit null, non-arrays, or non-string items are rejected.
func ParseJSONStringSlice(m map[string]any, key string) ([]string, error) {
	if m == nil {
		return nil, nil
	}
	raw, exists := m[key]
	if !exists {
		return nil, nil
	}
	switch v := raw.(type) {
	case nil:
		return nil, fmt.Errorf("%s must be an array of strings, got null", key)
	case []string:
		return append([]string(nil), v...), nil
	case []any:
		out := make([]string, 0, len(v))
		for i, item := range v {
			str, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("%s[%d] must be a string", key, i)
			}
			out = append(out, str)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%s must be an array of strings", key)
	}
}

// ParseFormInt parses an optional integer multipart form value.
// Empty or whitespace-only values return def; non-empty invalid integers return an error.
func ParseFormInt(raw, key string, def int) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < math.MinInt || n > math.MaxInt {
		return 0, fmt.Errorf("%s must be a valid integer", key)
	}
	return int(n), nil
}

// ParseFormFloat parses an optional finite float64 multipart form value.
// Empty or whitespace-only values return def; non-empty invalid or non-finite values return an error.
func ParseFormFloat(raw, key string, def float64) (float64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return def, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("%s must be a finite number", key)
	}
	return f, nil
}

// ParseFormBool parses an optional boolean multipart form value.
// Empty or whitespace-only values return def; recognized tokens are 1/true/yes/on and 0/false/no/off.
func ParseFormBool(raw, key string, def bool) (bool, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return def, nil
	}
	switch s {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be a boolean (0/1/true/false)", key)
	}
}
