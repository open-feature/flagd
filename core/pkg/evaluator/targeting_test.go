package evaluator

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/model"
	"github.com/open-feature/flagd/core/pkg/store"
	flagdsync "github.com/open-feature/flagd/core/pkg/sync"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// encodedVariant names a targeting result by its JSON encoding, as evaluation
// did before it read string results directly.
func encodedVariant(t *testing.T, output any) (string, bool) {
	t.Helper()
	result, err := json.Marshal(output)
	require.NoError(t, err)
	trimmed := strings.TrimSpace(string(result))
	if trimmed == "null" {
		return "", true
	}
	return strings.ReplaceAll(trimmed, "\"", ""), false
}

func TestTargetingVariantMatchesEncodedResult(t *testing.T) {
	outputs := []any{
		nil, "on", "", "with space", "ünïcödé", "a<b", "a>b", "a&b", `a"b`, `a\b`, "tab\t", "line sep",
		"\xff", "�", true, false, 1.0, 1.5, -0.0, []any(nil), []any{"a"}, map[string]any{"a": "b"},
	}
	for _, output := range outputs {
		t.Run(fmt.Sprintf("%#v", output), func(t *testing.T) {
			variant, isNull, err := targetingVariant(output)
			require.NoError(t, err)
			wantVariant, wantNull := encodedVariant(t, output)
			assert.Equal(t, wantVariant, variant)
			assert.Equal(t, wantNull, isNull)
		})
	}
}

// encodedData is the context with the $flagd properties, encoded and decoded,
// as evaluation built it before it used JSON-native context as it is.
func encodedData(context map[string]any, properties flagdProperties) (map[string]any, error) {
	data := map[string]any{}
	for key, value := range context {
		data[key] = value
	}
	data[flagdPropertiesKey] = properties
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var decoded map[string]any
	err = json.Unmarshal(encoded, &decoded)
	return decoded, err
}

func TestTargetingDataMatchesEncodedContext(t *testing.T) {
	properties := flagdProperties{FlagKey: "flag", Timestamp: 1764622000}
	contexts := map[string]map[string]any{
		"nil":          nil,
		"empty":        {},
		"json values":  {"email": "a@faas.com", "age": 42.0, "beta": true, "tags": []any{"a", nil}, "org": map[string]any{"id": "o"}},
		"go values":    {"age": 42, "tags": []string{"a", "b"}, "ratio": float32(0.5), "nested": map[string]int{"a": 1}},
		"invalid utf8": {"name": "\xff", "\xfe": "key"},
		"html":         {"q": "<a href='x'>&</a>"},
		"$flagd":       {flagdPropertiesKey: map[string]any{"flagKey": "spoofed"}},
		"large number": {"n": 1e21},
	}
	for name, context := range contexts {
		t.Run(name, func(t *testing.T) {
			data, err := targetingData(logger.NewLogger(nil, false), context, properties)
			require.NoError(t, err)
			want, err := encodedData(context, properties)
			require.NoError(t, err)
			assert.Equal(t, want, data)
		})
	}

	t.Run("NaN", func(t *testing.T) {
		_, err := targetingData(logger.NewLogger(nil, false), map[string]any{"n": math.NaN()}, properties)
		assert.Error(t, err)
	})

	t.Run("cycle", func(t *testing.T) {
		cyclic := map[string]any{}
		cyclic["self"] = cyclic
		_, err := targetingData(logger.NewLogger(nil, false), cyclic, properties)
		assert.Error(t, err)
	})
}

func TestGetFlagdPropertiesReadsTargetingData(t *testing.T) {
	properties := flagdProperties{FlagKey: "flag", Timestamp: 1764622000}
	data, err := targetingData(logger.NewLogger(nil, false), map[string]any{}, properties)
	require.NoError(t, err)

	got, ok := getFlagdProperties(data)
	assert.True(t, ok)
	assert.Equal(t, properties, got)

	// a timestamp the fast path does not read decodes as before: not an int64
	_, ok = getFlagdProperties(map[string]any{flagdPropertiesKey: map[string]any{"flagKey": "flag", "timestamp": 1.5}})
	assert.False(t, ok)
}

func TestApplyTargetingDecodesFlagsTheStoreDidNotLoad(t *testing.T) {
	rule := `{"if": [{"in": ["@faas.com", {"var": "email"}]}, "on", "off"]}`
	unloaded := model.Flag{Key: "flag", Targeting: json.RawMessage(rule)}
	_, ok := unloaded.ParsedTargeting()
	require.False(t, ok)
	loaded, err := unloaded.WithParsedTargeting()
	require.NoError(t, err)

	data := map[string]any{"email": "a@faas.com"}
	fromRaw, err := applyTargeting(unloaded, data)
	require.NoError(t, err)
	fromParsed, err := applyTargeting(loaded, data)
	require.NoError(t, err)
	assert.Equal(t, "on", fromRaw)
	assert.Equal(t, fromRaw, fromParsed)

	_, err = applyTargeting(model.Flag{Key: "flag", Targeting: json.RawMessage(`{"if": [`)}, data)
	assert.Error(t, err)
}

// Every evaluation of a flag shares the targeting the store decoded; run with
// -race to check that evaluation only reads it.
func TestConcurrentEvaluationsShareParsedTargeting(t *testing.T) {
	const config = `{"flags": {"flag": {
		"state": "ENABLED", "defaultVariant": "off", "variants": {"on": true, "off": false},
		"targeting": {"if": [
			{"in": [{"var": "email"}, ["a@faas.com", "b@faas.com"]]}, "on",
			{"fractional": [{"cat": [{"var": "$flagd.flagKey"}, {"var": "email"}]}, ["on", 50], ["off", 50]]}
		]}
	}}}`
	evaluator := NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	require.NoError(t, evaluator.SetState(flagdsync.DataSync{FlagData: config, Source: "testSource"}))

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 100 {
				email := fmt.Sprintf("user%d-%d@faas.com", i, j)
				_, _, reason, _, err := evaluator.ResolveBooleanValue(context.Background(), "", "flag", map[string]any{"email": email})
				assert.NoError(t, err)
				assert.Equal(t, model.TargetingMatchReason, reason)
			}
		})
	}
	wg.Wait()
}
