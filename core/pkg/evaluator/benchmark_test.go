package evaluator_test

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"testing"

	flagdEvaluator "github.com/open-feature/flagd/core/pkg/evaluator"
	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/store"
	"github.com/open-feature/flagd/core/pkg/sync"
)

// Package-level sinks keep benchmark results observable so the compiler cannot
// optimize away the evaluated work. They are written on every iteration and
// never read; that is intentional.
var (
	benchBool    bool
	benchString  string
	benchFloat   float64
	benchInt     int64
	benchMap     map[string]any
	benchValues  []flagdEvaluator.AnyValue
	benchReason  string
	benchVariant string
	benchErr     error
)

// benchmarkFlagConfig generates a deterministic flag configuration of n flags
// exercising the main targeting shapes: static flags, simple equality rules,
// nested boolean logic, "in" lists and fractional splits.
func benchmarkFlagConfig(b *testing.B, n int) string {
	b.Helper()

	tenants := make([]any, 20)
	for i := range tenants {
		tenants[i] = fmt.Sprintf("tenant-%04d", i)
	}

	flags := make(map[string]any, n)
	for i := range n {
		key := fmt.Sprintf("flag-%04d", i)
		flag := map[string]any{
			"state":          "ENABLED",
			"defaultVariant": "off",
			"variants":       map[string]any{"on": true, "off": false},
		}
		switch i % 10 {
		case 4, 5, 6:
			flag["targeting"] = map[string]any{"if": []any{
				map[string]any{"in": []any{map[string]any{"var": "tenant.key"}, tenants}}, "on",
			}}
		case 7, 8:
			flag["targeting"] = map[string]any{"fractional": []any{
				map[string]any{"cat": []any{key, map[string]any{"var": "user.key"}}},
				[]any{"on", 25}, []any{"off", 75},
			}}
		case 9:
			flag["targeting"] = map[string]any{"if": []any{
				map[string]any{"and": []any{
					map[string]any{"==": []any{map[string]any{"var": "user.isEmployee"}, true}},
					map[string]any{"ends_with": []any{map[string]any{"var": "user.email"}, "@example.com"}},
				}}, "on", map[string]any{"fractional": []any{
					map[string]any{"cat": []any{key, map[string]any{"var": "user.key"}}},
					[]any{"on", 50}, []any{"off", 50},
				}},
			}}
		case 1, 2, 3:
			flag["targeting"] = map[string]any{"if": []any{
				map[string]any{"==": []any{map[string]any{"var": "user.plan"}, "pro"}}, "on",
			}}
		}
		flags[key] = flag
	}

	config, err := json.Marshal(map[string]any{"flags": flags})
	if err != nil {
		b.Fatal(err)
	}
	return string(config)
}

// benchmarkContext returns a realistic evaluation context: a user object, a
// tenant object and a flat set of attributes.
func benchmarkContext() map[string]any {
	return map[string]any{
		"targetingKey": "user-0009",
		"user": map[string]any{
			"key":        "user-0009",
			"name":       "Jane Doe",
			"email":      "jane@example.com",
			"isEmployee": true,
			"plan":       "pro",
			"groups":     []any{"a", "b", "c"},
		},
		"tenant": map[string]any{"key": "tenant-0001", "type": "CLIENT"},
	}
}

// BenchmarkBulkEvaluation measures ResolveAllValues, the bulk evaluation path
// used by OFREP bulk requests, over a mixed flag set.
func BenchmarkBulkEvaluation(b *testing.B) {
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	if err := evaluator.SetState(sync.DataSync{
		FlagData: benchmarkFlagConfig(b, 100),
		Source:   "testSource",
	}); err != nil {
		b.Fatal(err)
	}

	evalContext := benchmarkContext()
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		values, _, err := evaluator.ResolveAllValues(ctx, "bench", evalContext)
		benchValues, benchErr = values, err
	}
}

// BenchmarkSetState measures the flag configuration load path: schema
// validation, JSON decoding and store update. This runs on every sync update,
// not per evaluation, so it is expected to be far slower than evaluation.
func BenchmarkSetState(b *testing.B) {
	config := benchmarkFlagConfig(b, 200)
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchErr = evaluator.SetState(sync.DataSync{FlagData: config, Source: "testSource"})
	}
}

// BenchmarkResolveBooleanValueNestedTargeting measures evaluation of a flag
// whose targeting nests boolean operators several levels deep.
func BenchmarkResolveBooleanValueNestedTargeting(b *testing.B) {
	const config = `{
		"flags": {
			"nestedFlag": {
				"state": "ENABLED",
				"variants": {"on": true, "off": false},
				"defaultVariant": "off",
				"targeting": {
					"if": [
						{"and": [
							{"or": [
								{"==": [{"var": "user.country"}, "US"]},
								{"==": [{"var": "user.country"}, "CA"]}
							]},
							{"or": [
								{">=": [{"var": "user.age"}, 18]},
								{"==": [{"var": "user.vip"}, true]}
							]},
							{"in": [{"var": "user.plan"}, ["pro", "enterprise"]]},
							{"!":[{"==": [{"var": "user.blocked"}, true]}]}
						]},
						"on",
						"off"
					]
				}
			}
		}
	}`

	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	if err := evaluator.SetState(sync.DataSync{FlagData: config, Source: "testSource"}); err != nil {
		b.Fatal(err)
	}

	evalContext := map[string]any{
		"user": map[string]any{
			"country": "US",
			"age":     42,
			"vip":     false,
			"plan":    "pro",
			"blocked": false,
		},
	}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		val, variant, reason, _, err := evaluator.ResolveBooleanValue(ctx, "bench", "nestedFlag", evalContext)
		benchBool, benchVariant, benchReason, benchErr = val, variant, reason, err
	}
}

// BenchmarkResolveBooleanValueLargeContext measures evaluation when the
// evaluation context carries many attributes, representative of real-world
// contexts assembled from headers and user profiles.
func BenchmarkResolveBooleanValueLargeContext(b *testing.B) {
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	if err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"}); err != nil {
		b.Fatal(err)
	}

	evalContext := benchmarkContext()
	for i := range 100 {
		evalContext[fmt.Sprintf("attr-%03d", i)] = fmt.Sprintf("value-%d", i)
	}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		val, variant, reason, _, err := evaluator.ResolveBooleanValue(ctx, "bench", DynamicBoolFlag, evalContext)
		benchBool, benchVariant, benchReason, benchErr = val, variant, reason, err
	}
}

// BenchmarkResolveBooleanValueParallel measures concurrent evaluation of a
// targeting rule. It also serves as a race-detector check that evaluation does
// not mutate the shared context or evaluator state.
func BenchmarkResolveBooleanValueParallel(b *testing.B) {
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	if err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"}); err != nil {
		b.Fatal(err)
	}

	evalContext := map[string]interface{}{ColorProp: ColorValue}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		var val bool
		var err error
		for pb.Next() {
			val, _, _, _, err = evaluator.ResolveBooleanValue(ctx, "bench", DynamicBoolFlag, evalContext)
		}
		// Keep the results observable without sharing writes between workers.
		runtime.KeepAlive(val)
		runtime.KeepAlive(err)
	})
}

// BenchmarkResolveTypedValues exercises each typed resolution entry point used
// by the connect evaluation service.
func BenchmarkResolveTypedValues(b *testing.B) {
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	if err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"}); err != nil {
		b.Fatal(err)
	}

	evalContext := map[string]interface{}{ColorProp: ColorValue}
	ctx := context.Background()

	b.Run("boolean", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			benchBool, _, benchReason, _, benchErr = evaluator.ResolveBooleanValue(ctx, "bench", DynamicBoolFlag, evalContext)
		}
	})
	b.Run("string", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			benchString, _, benchReason, _, benchErr = evaluator.ResolveStringValue(ctx, "bench", DynamicStringFlag, evalContext)
		}
	})
	b.Run("float", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			benchFloat, _, benchReason, _, benchErr = evaluator.ResolveFloatValue(ctx, "bench", DynamicFloatFlag, evalContext)
		}
	})
	b.Run("int", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			benchInt, _, benchReason, _, benchErr = evaluator.ResolveIntValue(ctx, "bench", DynamicIntFlag, evalContext)
		}
	})
	b.Run("object", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			benchMap, _, benchReason, _, benchErr = evaluator.ResolveObjectValue(ctx, "bench", DynamicObjectFlag, evalContext)
		}
	})
}
