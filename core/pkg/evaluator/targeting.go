package evaluator

import (
	"encoding/json"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/diegoholiveira/jsonlogic/v3"
	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/model"
	"golang.org/x/exp/maps"
)

// maxContextDepth bounds the check for JSON-native context, so a cyclic
// context falls back to encoding, which reports the cycle.
const maxContextDepth = 1000

// applyTargeting applies the flag's targeting to data. It uses the targeting
// the store decoded when the flag was loaded, and decodes it only for a flag
// that did not pass through the store.
func applyTargeting(flag model.Flag, data map[string]any) (any, error) {
	rule, ok := flag.ParsedTargeting()
	if !ok {
		if err := json.Unmarshal(flag.Targeting, &rule); err != nil {
			return nil, err
		}
	}
	return jsonlogic.ApplyInterface(rule, data)
}

// targetingData is the data targeting is applied to: the evaluation context
// with the $flagd properties. A context that holds only JSON values is used as
// it is; any other is encoded and decoded, as JsonLogic takes only JSON values.
func targetingData(log *logger.Logger, context map[string]any, properties flagdProperties) (map[string]any, error) {
	if _, ok := context[flagdPropertiesKey]; ok {
		log.Debug("overwriting $flagd properties in the context")
	}

	if isJSONNativeObject(context, 0) {
		data := make(map[string]any, len(context)+1)
		for key, value := range context {
			data[key] = value
		}
		data[flagdPropertiesKey] = map[string]any{
			"flagKey":   properties.FlagKey,
			"timestamp": float64(properties.Timestamp),
		}
		return data, nil
	}

	data := maps.Clone(context) //nolint:govet // linter can't inline generics
	if data == nil {
		data = map[string]any{}
	}
	data[flagdPropertiesKey] = properties
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return nil, err
	}
	return decoded, nil
}

// isJSONNative reports whether value is made only of the types encoding/json
// decodes to, with values that encode and decode back unchanged: valid UTF-8
// strings and finite numbers. A nil slice or map is not: it encodes as null.
func isJSONNative(value any, depth int) bool {
	if depth > maxContextDepth {
		return false
	}
	switch v := value.(type) {
	case nil, bool:
		return true
	case float64:
		return !math.IsNaN(v) && !math.IsInf(v, 0)
	case string:
		return utf8.ValidString(v)
	case []any:
		if v == nil {
			return false
		}
		for _, item := range v {
			if !isJSONNative(item, depth+1) {
				return false
			}
		}
		return true
	case map[string]any:
		return v != nil && isJSONNativeObject(v, depth)
	default:
		return false
	}
}

// isJSONNativeObject reports whether every key and value of object is JSON
// native. A nil object has none, as a nil context does.
func isJSONNativeObject(object map[string]any, depth int) bool {
	for key, item := range object {
		if !utf8.ValidString(key) || !isJSONNative(item, depth+1) {
			return false
		}
	}
	return true
}

// targetingVariant is the variant a targeting result names, or isNull for a
// null result. A string json.Marshal leaves unchanged is the variant; any other
// result is named by its JSON encoding without quotes.
func targetingVariant(output any) (variant string, isNull bool, err error) {
	if output == nil {
		return "", true, nil
	}
	if s, ok := output.(string); ok && isPlainJSONString(s) {
		return s, false, nil
	}

	result, err := json.Marshal(output)
	if err != nil {
		return "", false, err
	}
	// check if string is "null" before we strip quotes, so we can differentiate between JSON null and "null"
	trimmed := strings.TrimSpace(string(result))
	if trimmed == "null" {
		return "", true, nil
	}
	// strip whitespace and quotes from the variant
	return strings.ReplaceAll(trimmed, "\"", ""), false, nil
}

// isPlainJSONString reports whether json.Marshal(s) is s in quotes, with
// nothing escaped or replaced. JSON requires escaping quotes, backslashes and
// control characters (RFC 8259, section 7); the json.Marshal docs add the
// HTML escapes and the replacement of invalid UTF-8.
func isPlainJSONString(s string) bool {
	if !utf8.ValidString(s) {
		return false // json.Marshal replaces invalid UTF-8 with U+FFFD
	}
	for _, r := range s {
		switch r {
		case '"', '\\': // RFC 8259
			return false
		case '<', '>', '&', '\u2028', '\u2029': // json.Marshal, for HTML
			return false
		}
		if r < 0x20 { // control characters, RFC 8259
			return false
		}
	}
	return true
}

func getFlagdProperties(context map[string]any) (flagdProperties, bool) {
	properties, ok := context[flagdPropertiesKey]
	if !ok {
		return flagdProperties{}, false
	}

	// targetingData sets this shape; read it without encoding
	if p, ok := properties.(map[string]any); ok {
		flagKey, keyOK := p["flagKey"].(string)
		timestamp, timestampOK := p["timestamp"].(float64)
		if keyOK && timestampOK && isInteger(timestamp) && isSafeRange(timestamp) {
			return flagdProperties{FlagKey: flagKey, Timestamp: int64(timestamp)}, true
		}
	}

	b, err := json.Marshal(properties)
	if err != nil {
		return flagdProperties{}, false
	}

	var p flagdProperties
	if err := json.Unmarshal(b, &p); err != nil {
		return flagdProperties{}, false
	}

	return p, true
}
