package evaluator_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	flagdEvaluator "github.com/open-feature/flagd/core/pkg/evaluator"
	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/store"
	"github.com/open-feature/flagd/core/pkg/sync"
)

// bulkFlagConfig is n flags: 40% static, 30% an "in" list of 20 tenants, 20%
// a fractional split, and 10% a user rule falling back to a split.
func bulkFlagConfig(b *testing.B, n int) string {
	b.Helper()
	tenants := make([]any, 20)
	for i := range tenants {
		tenants[i] = fmt.Sprintf("tenant-%04d", i)
	}
	flags := map[string]any{}
	for i := range n {
		key := fmt.Sprintf("flag-%04d", i)
		split := map[string]any{"fractional": []any{
			map[string]any{"cat": []any{key, map[string]any{"var": "tenant.key"}}},
			[]any{"on", 25}, []any{"off", 75},
		}}
		flag := map[string]any{"state": "ENABLED", "defaultVariant": "off", "variants": map[string]any{"on": true, "off": false}}
		switch i % 10 {
		case 4, 5, 6:
			flag["targeting"] = map[string]any{"if": []any{
				map[string]any{"in": []any{map[string]any{"var": "tenant.key"}, tenants}}, "on",
			}}
		case 7, 8:
			flag["targeting"] = split
		case 9:
			flag["targeting"] = map[string]any{"if": []any{
				map[string]any{"and": []any{
					map[string]any{"==": []any{map[string]any{"var": "user.isEmployee"}, true}},
					map[string]any{"ends_with": []any{map[string]any{"var": "user.email"}, "@faas.com"}},
				}}, "on", split,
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

func BenchmarkResolveAllValues(b *testing.B) {
	evalContext := map[string]any{
		"targetingKey": "user-0009",
		"user": map[string]any{
			"key": "user-0009", "name": "Jane Doe", "email": "jane@faas.com", "isEmployee": true, "groups": []any{"a", "b"},
		},
		"tenant": map[string]any{"key": "tenant-0001", "type": "CLIENT"},
	}
	for _, n := range []int{50, 200} {
		b.Run(fmt.Sprintf("flags=%d", n), func(b *testing.B) {
			evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
			if err := evaluator.SetState(sync.DataSync{FlagData: bulkFlagConfig(b, n), Source: "testSource"}); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				values, _, err := evaluator.ResolveAllValues(context.Background(), "", evalContext)
				if err != nil || len(values) != n {
					b.Fatalf("got %d values, %v", len(values), err)
				}
			}
		})
	}
}
