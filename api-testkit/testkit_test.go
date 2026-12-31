package testkit

import (
	"context"
	"encoding/json"
	"io/fs"
	"reflect"
	"strings"
	"testing"

	flagdapi "github.com/open-feature/flagd/api"
)

func TestFeaturesAndFlags(t *testing.T) {
	features, err := fs.Glob(Features(), "*.feature")
	if err != nil {
		t.Fatal(err)
	}
	if len(features) == 0 {
		t.Fatal("no features")
	}
	for _, feature := range append(features, "") {
		var flags struct {
			Flags map[string]any `json:"flags"`
		}
		if err := json.Unmarshal([]byte(FlagsFor(feature)), &flags); err != nil {
			t.Fatalf("flags for %q are not valid JSON: %v", feature, err)
		}
		if len(flags.Flags) == 0 {
			t.Fatalf("flags for %q have no flags", feature)
		}
	}
	if FlagsFor("evaluation.feature") != Flags() {
		t.Error("evaluation.feature should use the default flags")
	}
	jsonlogic := FlagsFor("./jsonlogic-operators.feature")
	if jsonlogic == Flags() || !strings.Contains(jsonlogic, `"eq-flag"`) {
		t.Error("jsonlogic-operators.feature should use jsonlogic-operators-flags.json")
	}
}

func TestTagExpression(t *testing.T) {
	if got := tagExpression(nil); got != "" {
		t.Fatalf("expected no expression, got %q", got)
	}
	if got, want := tagExpression([]string{"a", "@b"}), "~@a && ~@b"; got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestConvert(t *testing.T) {
	tests := []struct {
		value, valueType string
		want             any
	}{
		{"true", "Boolean", true},
		{"hi", "String", "hi"},
		{"null", "String", "null"},
		{"null", "Integer", nil},
		{"", "Integer", int64(0)},
		{"9007199254740993", "Integer", int64(9007199254740993)},
		{"0.5", "Float", 0.5},
		{"", "Object", map[string]any{}},
		{`{\"a\": 1}`, "Object", map[string]any{"a": float64(1)}},
		{"x", "Null", nil},
	}
	for _, tt := range tests {
		got, err := convert(tt.value, tt.valueType)
		if err != nil {
			t.Fatalf("convert(%q, %q): %v", tt.value, tt.valueType, err)
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Fatalf("convert(%q, %q) = %#v, want %#v", tt.value, tt.valueType, got, tt.want)
		}
	}
	if _, err := convert("x", "Unknown"); err == nil {
		t.Fatal("expected an error for an unknown type")
	}
}

func TestEqualValues(t *testing.T) {
	tests := []struct {
		got, want any
		equal     bool
	}{
		{int64(2), float64(2), true},
		{float64(2), int64(2), true},
		{int64(9007199254740993), int64(9007199254740992), false},
		{map[string]any{"a": int64(1)}, map[string]any{"a": float64(1)}, true},
		{"a", "b", false},
		{nil, nil, true},
	}
	for _, tt := range tests {
		if got := equalValues(tt.got, tt.want); got != tt.equal {
			t.Fatalf("equalValues(%#v, %#v) = %v, want %v", tt.got, tt.want, got, tt.equal)
		}
	}
}

// stubEvaluator resolves every flag to the given variant and reason, with zero values.
type stubEvaluator struct {
	variant, reason string
}

func (stubEvaluator) SetFlags(string) error                              { return nil }
func (stubEvaluator) SetFlagsAndGetChangedKeys(string) ([]string, error) { return nil, nil }
func (stubEvaluator) FlagSetMetadata() map[string]any                    { return nil }

func (e stubEvaluator) ResolveBooleanValue(context.Context, string, map[string]any) (bool, string, string, map[string]any, error) {
	return false, e.variant, e.reason, nil, nil
}

func (e stubEvaluator) ResolveStringValue(context.Context, string, map[string]any) (string, string, string, map[string]any, error) {
	return "", e.variant, e.reason, nil, nil
}

func (e stubEvaluator) ResolveIntValue(context.Context, string, map[string]any) (int64, string, string, map[string]any, error) {
	return 0, e.variant, e.reason, nil, nil
}

func (e stubEvaluator) ResolveFloatValue(context.Context, string, map[string]any) (float64, string, string, map[string]any, error) {
	return 0, e.variant, e.reason, nil, nil
}

func (e stubEvaluator) ResolveObjectValue(context.Context, string, map[string]any) (map[string]any, string, string, map[string]any, error) {
	return nil, e.variant, e.reason, nil, nil
}

// A flag without a defaultVariant must report FALLBACK, although the testbed feature still says DEFAULT.
func TestNoDefaultVariantExpectsFallback(t *testing.T) {
	const flags = `{"flags": {
		"no-default": {"state": "ENABLED", "variants": {"on": true}},
		"null-default": {"state": "ENABLED", "variants": {"on": true}, "defaultVariant": null},
		"with-default": {"state": "ENABLED", "variants": {"on": true}, "defaultVariant": "on"}
	}}`
	check := func(key, reported string) error {
		s := &scenario{flags: flags, flagKey: key, evaluated: true, result: result{reason: reported}}
		return s.reasonShouldBe(flagdapi.ReasonDefault)
	}

	for _, key := range []string{"no-default", "null-default"} {
		if err := check(key, flagdapi.ReasonDefault); err == nil {
			t.Errorf("%s: plain DEFAULT should fail", key)
		}
		if err := check(key, flagdapi.ReasonFallback); err != nil {
			t.Errorf("%s: FALLBACK should pass: %v", key, err)
		}
	}
	// a resolve rule may return a variant with the reason DEFAULT
	s := &scenario{flags: flags, flagKey: "no-default", evaluated: true,
		result: result{variant: "on", reason: flagdapi.ReasonDefault}}
	if err := s.reasonShouldBe(flagdapi.ReasonDefault); err != nil {
		t.Errorf("no-default with a variant: DEFAULT should pass: %v", err)
	}
	if err := check("with-default", flagdapi.ReasonDefault); err != nil {
		t.Errorf("with-default: DEFAULT should pass: %v", err)
	}
	if err := check("with-default", flagdapi.ReasonFallback); err == nil {
		t.Error("with-default: FALLBACK should fail")
	}
}

// Whether there is a value follows from the variant, never from the reason, which is compared as it is.
func TestValueFollowsTheVariant(t *testing.T) {
	tests := []struct {
		name      string
		evaluator stubEvaluator
		value     string
	}{
		{"no variant", stubEvaluator{reason: flagdapi.ReasonDefault}, "true"},
		{"no variant, custom reason", stubEvaluator{reason: "HOLDOUT"}, "true"},
		{"no variant, disabled", stubEvaluator{reason: flagdapi.ReasonDisabled}, "true"},
		{"variant", stubEvaluator{variant: "off", reason: flagdapi.ReasonStatic}, "false"},
		{"variant, reason DISABLED", stubEvaluator{variant: "off", reason: flagdapi.ReasonDisabled}, "false"},
		{"variant, reason FALLBACK", stubEvaluator{variant: "off", reason: "FALLBACK"}, "false"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &scenario{context: map[string]any{}}
			s.newEvaluator = func(string) (Evaluator, error) { return tt.evaluator, nil }
			if err := s.anEvaluator(); err != nil {
				t.Fatal(err)
			}
			if err := s.aFlag("Boolean", "flag", "true"); err != nil {
				t.Fatal(err)
			}
			if err := s.evaluate(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := s.valueShouldBe(tt.value); err != nil {
				t.Error(err)
			}
			if err := s.reasonShouldBe(tt.evaluator.reason); err != nil {
				t.Error(err)
			}
			if err := s.reasonShouldBe("OTHER"); err == nil {
				t.Error("a different reason should fail")
			}
		})
	}
}
