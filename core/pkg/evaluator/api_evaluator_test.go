package evaluator_test

import (
	"context"
	"fmt"
	"slices"
	gosync "sync"
	"testing"

	flagdapi "github.com/open-feature/flagd/api"
	"github.com/open-feature/flagd/core/pkg/evaluator"
	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/sync"
)

const apiEvaluatorFlags = `{
	"metadata": {"version": "1"},
	"flags": {
		"bool-flag": {
			"state": "ENABLED",
			"variants": {"on": true, "off": false},
			"defaultVariant": "on",
			"metadata": {"owner": "core"}
		},
		"string-flag": {
			"state": "ENABLED",
			"variants": {"greeting": "hi", "parting": "bye"},
			"defaultVariant": "greeting"
		},
		"disabled-flag": {
			"state": "DISABLED",
			"variants": {"on": true, "off": false},
			"defaultVariant": "on"
		},
		"targeted-flag": {
			"state": "ENABLED",
			"variants": {"internal": "internal", "external": "external"},
			"defaultVariant": "external",
			"targeting": {"if": [{"ends_with": [{"var": "email"}, "@example.com"]}, "internal", null]}
		},
		"no-default-flag": {
			"state": "ENABLED",
			"variants": {"on": true, "off": false}
		}
	}
}`

func newAPIEvaluator(t *testing.T) flagdapi.Evaluator {
	t.Helper()
	e, err := evaluator.NewAPIEvaluator(logger.NewLogger(nil, false), "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.SetFlags(apiEvaluatorFlags); err != nil {
		t.Fatalf("SetFlags: %v", err)
	}
	return e
}

func TestAPIEvaluatorResolves(t *testing.T) {
	e := newAPIEvaluator(t)
	ctx := context.Background()

	t.Run("boolean", func(t *testing.T) {
		value, variant, reason, metadata, err := e.ResolveBooleanValue(ctx, "bool-flag", nil)
		if err != nil || !value || variant != "on" || reason != flagdapi.ReasonStatic {
			t.Fatalf("got %v, %q, %q, %v", value, variant, reason, err)
		}
		if metadata["owner"] != "core" || metadata["version"] != "1" {
			t.Fatalf("metadata = %v, want the flag's and the inherited flag set metadata", metadata)
		}
	})

	t.Run("string", func(t *testing.T) {
		value, variant, reason, _, err := e.ResolveStringValue(ctx, "string-flag", nil)
		if err != nil || value != "hi" || variant != "greeting" || reason != flagdapi.ReasonStatic {
			t.Fatalf("got %q, %q, %q, %v", value, variant, reason, err)
		}
	})

	t.Run("targeting match", func(t *testing.T) {
		value, variant, reason, _, err := e.ResolveStringValue(ctx, "targeted-flag",
			map[string]any{"email": "someone@example.com"})
		if err != nil || value != "internal" || variant != "internal" || reason != flagdapi.ReasonTargetingMatch {
			t.Fatalf("got %q, %q, %q, %v", value, variant, reason, err)
		}
	})

	t.Run("targeting returns null", func(t *testing.T) {
		value, variant, reason, _, err := e.ResolveStringValue(ctx, "targeted-flag",
			map[string]any{"email": "someone@example.org"})
		if err != nil || value != "external" || variant != "external" || reason != flagdapi.ReasonDefault {
			t.Fatalf("got %q, %q, %q, %v", value, variant, reason, err)
		}
	})

	t.Run("flag not found", func(t *testing.T) {
		_, _, _, _, err := e.ResolveBooleanValue(ctx, "missing-flag", nil)
		if got := flagdapi.ErrorCode(err); got != flagdapi.ErrorCodeFlagNotFound {
			t.Fatalf("error code = %q (%v), want %q", got, err, flagdapi.ErrorCodeFlagNotFound)
		}
	})

	t.Run("type mismatch", func(t *testing.T) {
		_, _, _, _, err := e.ResolveIntValue(ctx, "string-flag", nil)
		if got := flagdapi.ErrorCode(err); got != flagdapi.ErrorCodeTypeMismatch {
			t.Fatalf("error code = %q (%v), want %q", got, err, flagdapi.ErrorCodeTypeMismatch)
		}
	})

	t.Run("disabled", func(t *testing.T) {
		_, variant, reason, _, err := e.ResolveBooleanValue(ctx, "disabled-flag", nil)
		if err != nil || variant != "" || reason != flagdapi.ReasonDisabled {
			t.Fatalf("got %q, %q, %v, want no variant and reason %q", variant, reason, err, flagdapi.ReasonDisabled)
		}
	})

	t.Run("no default variant", func(t *testing.T) {
		_, variant, reason, _, err := e.ResolveBooleanValue(ctx, "no-default-flag", nil)
		if err != nil || variant != "" || reason != flagdapi.ReasonFallback {
			t.Fatalf("got %q, %q, %v, want no variant and reason %q", variant, reason, err, flagdapi.ReasonFallback)
		}
	})
}

// The reason of a resolve rule never decides whether there is a value, the variant does. Without a variant, a rule's
// own reason is kept; none, or DEFAULT, is reported as FALLBACK.
func TestAPIEvaluatorResolveReasons(t *testing.T) {
	tests := []struct {
		name, rule             string
		value, variant, reason string
	}{
		{"variant with DISABLED", `["on", "DISABLED"]`, "yes", "on", "DISABLED"},
		{"variant with FALLBACK", `["on", "FALLBACK"]`, "yes", "on", "FALLBACK"},
		{"no variant with a custom reason", `[null, "HOLDOUT"]`, "", "", "HOLDOUT"},
		{"no variant without a reason", `[null]`, "", "", "FALLBACK"},
		{"no variant with DEFAULT", `[null, "DEFAULT"]`, "", "", "FALLBACK"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			e := newAPIEvaluator(t)
			flags := `{"flags": {"f": {"state": "ENABLED", "variants": {"on": "yes"}, "targeting": {"resolve": ` +
				test.rule + `}}}}`
			if err := e.SetFlags(flags); err != nil {
				t.Fatalf("SetFlags: %v", err)
			}
			value, variant, reason, _, err := e.ResolveStringValue(context.Background(), "f", nil)
			if err != nil || value != test.value || variant != test.variant || reason != test.reason {
				t.Fatalf("got %q, %q, %q, %v, want %q, %q, %q",
					value, variant, reason, err, test.value, test.variant, test.reason)
			}
		})
	}
}

func TestAPIEvaluatorChangedKeysAndFlagSetMetadata(t *testing.T) {
	e, err := evaluator.NewAPIEvaluator(logger.NewLogger(nil, false), "test")
	if err != nil {
		t.Fatal(err)
	}

	changed, err := e.SetFlagsAndGetChangedKeys(`{
		"metadata": {"version": "1"},
		"flags": {
			"a": {"state": "ENABLED", "variants": {"on": true, "off": false}, "defaultVariant": "on"},
			"b": {"state": "ENABLED", "variants": {"on": true, "off": false}, "defaultVariant": "on"}
		}
	}`)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(changed)
	if want := []string{"a", "b"}; !slices.Equal(changed, want) {
		t.Fatalf("changed keys = %v, want %v", changed, want)
	}
	if got := e.FlagSetMetadata()["version"]; got != "1" {
		t.Fatalf("flag set metadata version = %v, want 1", got)
	}

	changed, err = e.SetFlagsAndGetChangedKeys(`{
		"metadata": {"version": "1"},
		"flags": {
			"a": {"state": "ENABLED", "variants": {"on": true, "off": false}, "defaultVariant": "off"},
			"b": {"state": "ENABLED", "variants": {"on": true, "off": false}, "defaultVariant": "on"},
			"c": {"state": "ENABLED", "variants": {"on": true, "off": false}, "defaultVariant": "on"}
		}
	}`)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(changed)
	if want := []string{"a", "c"}; !slices.Equal(changed, want) {
		t.Fatalf("changed keys = %v, want %v", changed, want)
	}
	// The flags inherit the flag set metadata, so dropping it changes them all.
	if err := e.SetFlags(`{"flags": {"a": {"state": "ENABLED", "variants": {"on": true}, "defaultVariant": "on"}}}`); err != nil {
		t.Fatal(err)
	}
	if metadata := e.FlagSetMetadata(); len(metadata) != 0 {
		t.Fatalf("flag set metadata = %v, want none", metadata)
	}

	if err := e.SetFlags(`not json`); err == nil {
		t.Fatal("expected an error for an invalid configuration")
	}
}

func TestAPIEvaluatorChangedKeysAcrossFlagSets(t *testing.T) {
	e, err := evaluator.NewAPIEvaluator(logger.NewLogger(nil, false), "test")
	if err != nil {
		t.Fatal(err)
	}
	update := func(flagSetID, flags string) []string {
		t.Helper()
		changed, err := e.SetDataSyncAndGetChangedKeys(sync.DataSync{
			FlagData:           fmt.Sprintf(`{"metadata": {"flagSetId": %q}, "flags": {%s}}`, flagSetID, flags),
			Source:             "test",
			IncrementalUpdates: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(changed)
		return changed
	}
	const x = `"x": {"state": "ENABLED", "variants": {"on": true, "off": false}, "defaultVariant": "on"}`

	if changed := update("A", x); !slices.Equal(changed, []string{"x"}) {
		t.Fatalf("adding A/x: changed keys = %v, want [x]", changed)
	}
	if changed := update("B", x); !slices.Equal(changed, []string{"x"}) {
		t.Fatalf("adding B/x: changed keys = %v, want [x]", changed)
	}
	if changed := update("B", x); len(changed) != 0 {
		t.Fatalf("repeating B/x: changed keys = %v, want none", changed)
	}
	if changed := update("A", ""); !slices.Equal(changed, []string{"x"}) {
		t.Fatalf("clearing A: changed keys = %v, want [x]", changed)
	}
}

func TestAPIEvaluatorConcurrentSetFlags(t *testing.T) {
	e, err := evaluator.NewAPIEvaluator(logger.NewLogger(nil, false), "test")
	if err != nil {
		t.Fatal(err)
	}
	config := func(version int) string {
		return fmt.Sprintf(`{
			"metadata": {"version": "%d"},
			"flags": {"v": {"state": "ENABLED", "variants": {"v": "%d"}, "defaultVariant": "v"}}
		}`, version, version)
	}

	for round := range 50 {
		var wg gosync.WaitGroup
		for i := range 8 {
			wg.Add(2)
			go func() {
				defer wg.Done()
				if err := e.SetFlags(config(round*8 + i)); err != nil {
					t.Error(err)
				}
			}()
			go func() {
				defer wg.Done()
				_, _, _, _, _ = e.ResolveStringValue(context.Background(), "v", nil)
				_ = e.FlagSetMetadata()
			}()
		}
		wg.Wait()

		value, _, _, _, err := e.ResolveStringValue(context.Background(), "v", nil)
		if err != nil {
			t.Fatal(err)
		}
		if metadata := e.FlagSetMetadata()["version"]; metadata != value {
			t.Fatalf("round %d: flag set metadata version %v does not belong to the resolved configuration %q",
				round, metadata, value)
		}
	}
}

func TestAPIEvaluatorSources(t *testing.T) {
	if _, err := evaluator.NewAPIEvaluator(logger.NewLogger(nil, false), ""); err == nil {
		t.Fatal("expected an error for an empty source")
	}

	e, err := evaluator.NewAPIEvaluator(logger.NewLogger(nil, false), "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.SetDataSyncAndGetChangedKeys(sync.DataSync{FlagData: apiEvaluatorFlags, Source: "b"}); err == nil {
		t.Fatal("expected an error for a payload from another source")
	}
	changed, err := e.SetDataSyncAndGetChangedKeys(sync.DataSync{FlagData: apiEvaluatorFlags, Source: "a"})
	if err != nil || len(changed) == 0 {
		t.Fatalf("changed keys = %v, error %v", changed, err)
	}
}
