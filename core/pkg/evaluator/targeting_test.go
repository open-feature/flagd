package evaluator

import (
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

// encodedVariant names a non-string targeting result by its JSON encoding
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

func TestTargetingVariant(t *testing.T) {
	// a string result is the variant, unchanged
	strs := []string{
		"on", "", "with space", "ünïcödé", "a<b", "a>b", "a&b", `a"b`, `a\b`, "tab\t", "line sep",
		"\xff", "�",
	}
	for _, output := range strs {
		t.Run(fmt.Sprintf("%#v", output), func(t *testing.T) {
			variant, isNull, err := targetingVariant(output)
			require.NoError(t, err)
			assert.Equal(t, output, variant)
			assert.False(t, isNull)
		})
	}

	// any other result is named by its encoding
	others := []any{nil, true, false, 1.0, 1.5, -0.0, []any(nil), []any{"a"}, map[string]any{"a": "b"}}
	for _, output := range others {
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
		"nil slice":    {"tags": []any(nil)},
		"nil map":      {"user": map[string]any(nil)},
		"nested nils":  {"user": map[string]any{"tags": []any(nil), "profile": map[string]any(nil)}},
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

	// targeting that is JSON null is decoded once too
	null, err := model.Flag{Key: "flag", Targeting: json.RawMessage(`null`)}.WithParsedTargeting()
	require.NoError(t, err)
	parsed, ok := null.ParsedTargeting()
	assert.True(t, ok)
	assert.Nil(t, parsed)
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
				_, _, reason, _, err := evaluator.ResolveBooleanValue(t.Context(), "", "flag", map[string]any{"email": email})
				assert.NoError(t, err)
				assert.Equal(t, model.TargetingMatchReason, reason)
			}
		})
	}
	wg.Wait()
}

// operatorCase is a rule using one JsonLogic operator flagd registers, reading
// nested context, and the rule's result for operatorContext as JSON.
type operatorCase struct {
	name string
	rule string
	want string
}

// operatorCases cover every operator, so a rule that changes its own
// arguments or the context shows up as a changed rule or context.
var operatorCases = []operatorCase{
	{"and", `{"and": [{"var": "user.email"}, {"or": [false, {"var": "user.profile.age"}]}]}`, `30`},
	{"or", `{"or": [false, {"var": "user.tags"}]}`, `["a","b"]`},
	{"filter", `{"filter": [{"var": "user.scores"}, {">": [{"var": ""}, 1]}]}`, `[2,3]`},
	{"map", `{"map": [{"var": "items"}, {"var": "n"}]}`, `[1,2]`},
	{"reduce", `{"reduce": [{"var": "user.scores"}, {"+": [{"var": "current"}, {"var": "accumulator"}]}, 0]}`, `6`},
	{"all", `{"all": [{"var": "user.scores"}, {">": [{"var": ""}, 0]}]}`, `true`},
	{"none", `{"none": [{"var": "user.scores"}, {">": [{"var": ""}, 10]}]}`, `true`},
	{"some", `{"some": [{"var": "items"}, {"==": [{"var": "n"}, 2]}]}`, `true`},
	{"in array", `{"in": ["a", {"var": "user.tags"}]}`, `true`},
	{"in string", `{"in": ["faas", {"var": "user.email"}]}`, `true`},
	{"missing", `{"missing": ["user.email", "nope"]}`, `["nope"]`},
	{"missing_some", `{"missing_some": [1, ["user.email", "nope"]]}`, `[]`},
	{"var default", `{"var": ["nope", "dflt"]}`, `"dflt"`},
	{"set", `{"set": [{"var": "user.profile"}, "age", 99]}`, `{"age":99}`},
	{"cat", `{"cat": [{"var": "user.email"}, "-", {"var": "user.profile.age"}]}`, `"a@faas.com-30"`},
	{"substr", `{"substr": [{"var": "user.email"}, 0, 1]}`, `"a"`},
	{"merge", `{"merge": [{"var": "user.tags"}, {"var": "user.scores"}, "x"]}`, `["a","b",1,2,3,"x"]`},
	{"if", `{"if": [{"var": "user.profile"}, {"var": "user.tags"}, null]}`, `["a","b"]`},
	{"?:", `{"?:": [{"var": "user.email"}, {"var": "items"}, null]}`, `[{"n":1},{"n":2}]`},
	{"max", `{"max": [{"var": "user.profile.age"}, 1, 2]}`, `30`},
	{"min", `{"min": [{"var": "user.profile.age"}, 1, 2]}`, `1`},
	{"+", `{"+": [{"var": "user.profile.age"}, 1]}`, `31`},
	{"-", `{"-": [{"var": "user.profile.age"}, 1]}`, `29`},
	{"*", `{"*": [{"var": "user.profile.age"}, 2]}`, `60`},
	{"/", `{"/": [{"var": "user.profile.age"}, 2]}`, `15`},
	{"%", `{"%": [{"var": "user.profile.age"}, 7]}`, `2`},
	{"abs", `{"abs": [{"-": [0, {"var": "user.profile.age"}]}]}`, `30`},
	{"!", `{"!": [{"var": "nope"}]}`, `true`},
	{"!!", `{"!!": [{"var": "user.tags"}]}`, `true`},
	{"===", `{"===": [{"var": "user.profile.age"}, 30]}`, `true`},
	{"!==", `{"!==": [{"var": "user.profile.age"}, 31]}`, `true`},
	{"<", `{"<": [1, {"var": "user.profile.age"}, 100]}`, `true`},
	{"<=", `{"<=": [1, {"var": "user.profile.age"}]}`, `true`},
	{">", `{">": [{"var": "user.profile.age"}, 1]}`, `true`},
	{">=", `{">=": [{"var": "user.profile.age"}, 30]}`, `true`},
	{"==", `{"==": [{"var": "user.profile.age"}, "30"]}`, `true`},
	{"!=", `{"!=": [{"var": "user.email"}, "b@faas.com"]}`, `true`},
	{"contains_all", `{"contains_all": [{"var": "user.tags"}, ["a"]]}`, `true`},
	{"contains_any", `{"contains_any": [{"var": "user.tags"}, ["z", "b"]]}`, `true`},
	{"contains_none", `{"contains_none": [{"var": "user.tags"}, ["z"]]}`, `true`},
	{"fractional", `{"fractional": [{"cat": [{"var": "$flagd.flagKey"}, {"var": "user.email"}]}, ["on", 50], ["off", 50]]}`, `"on"`},
	{"sem_ver", `{"sem_ver": [{"var": "version"}, ">=", "1.0.0"]}`, `true`},
	{"starts_with", `{"starts_with": [{"var": "user.email"}, "a@"]}`, `true`},
	{"ends_with", `{"ends_with": [{"var": "user.email"}, "@faas.com"]}`, `true`},
	// resolve's result is the variant, reason and metadata; checked on the flag
	{"resolve", `{"resolve": [{"if": [{"var": "user.tags"}, "on", "off"]}, "RULE", [["source", {"var": "user.email"}]]]}`, ``},
}

func operatorContext() map[string]any {
	return map[string]any{
		"targetingKey": "user-1",
		"version":      "1.2.3",
		"user": map[string]any{
			"email":   "a@faas.com",
			"tags":    []any{"a", "b"},
			"scores":  []any{1.0, 2.0, 3.0},
			"profile": map[string]any{"age": 30.0},
		},
		"items": []any{map[string]any{"n": 1.0}, map[string]any{"n": 2.0}},
	}
}

func copyJSON(t *testing.T, value any) any {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	var copied any
	require.NoError(t, json.Unmarshal(encoded, &copied))
	return copied
}

// Every evaluation of a flag shares the targeting the store decoded, and
// applies it to the caller's context without copying it, so no operator may
// change its arguments or the context.
func TestEvaluationChangesNeitherTargetingNorContext(t *testing.T) {
	flags := map[string]any{}
	for _, c := range operatorCases {
		// a flag serves a variant, so wrap the operators whose result is not one
		targeting := `{"if": [` + c.rule + `, "on", "off"]}`
		if c.name == "resolve" || c.name == "fractional" {
			targeting = c.rule
		}
		flags[c.name] = json.RawMessage(`{"state": "ENABLED", "defaultVariant": "off", "variants": {"on": true, "off": false}, "targeting": ` + targeting + `}`)
	}
	config, err := json.Marshal(map[string]any{"flags": flags})
	require.NoError(t, err)

	flagStore := store.NewFlags()
	evaluator := NewJSON(logger.NewLogger(nil, false), flagStore)
	require.NoError(t, evaluator.SetState(flagdsync.DataSync{FlagData: string(config), Source: "testSource"}))

	for _, c := range operatorCases {
		t.Run(c.name, func(t *testing.T) {
			// each operator gets its own context, so a change shows up only on it
			evalContext := operatorContext()
			contextBefore := copyJSON(t, evalContext)

			stored, _, err := flagStore.Get(t.Context(), c.name, nil)
			require.NoError(t, err)
			parsed, ok := stored.ParsedTargeting()
			require.True(t, ok)
			targetingBefore := copyJSON(t, parsed)

			var results []AnyValue
			for range 3 {
				result := evaluator.ResolveAsAnyValue(t.Context(), "", c.name, evalContext)
				require.NoError(t, result.Error)
				results = append(results, result)
			}
			assert.Equal(t, results[0], results[1], "evaluations disagree")
			assert.Equal(t, results[0], results[2], "evaluations disagree")
			assert.Equal(t, targetingBefore, parsed, "evaluation changed the decoded targeting")
			assert.Equal(t, contextBefore, any(evalContext), "evaluation changed the context")

			if c.name == "resolve" {
				assert.Equal(t, "on", results[0].Variant)
				assert.Equal(t, "RULE", results[0].Reason)
				assert.Equal(t, "a@faas.com", results[0].Metadata["source"])
				return
			}
			// the operator's own result, so a rule that ran into a missing
			// value, and did nothing, fails here
			flag, err := model.Flag{Key: c.name, Targeting: json.RawMessage(c.rule)}.WithParsedTargeting()
			require.NoError(t, err)
			data, err := targetingData(logger.NewLogger(nil, false), operatorContext(), flagdProperties{FlagKey: c.name})
			require.NoError(t, err)
			output, err := applyTargeting(flag, data)
			require.NoError(t, err)
			got, err := json.Marshal(output)
			require.NoError(t, err)
			assert.JSONEq(t, c.want, string(got))
		})
	}
}
