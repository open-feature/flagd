// Package zerodep holds an evaluator that imports nothing from flagdapi, the flagd provider or flagd/core.
// The flagdapi tests check that it satisfies flagdapi.Evaluator, which shows that implementations need no
// dependency on this module.
package zerodep

import "context"

// Evaluator is a minimal evaluator using only builtin and standard-library types.
type Evaluator struct{}

func (Evaluator) SetFlags(string) error                              { return nil }
func (Evaluator) SetFlagsAndGetChangedKeys(string) ([]string, error) { return nil, nil }
func (Evaluator) FlagSetMetadata() map[string]any                    { return nil }

func (Evaluator) ResolveBooleanValue(context.Context, string, map[string]any) (bool, string, string, map[string]any, error) {
	return false, "", "", nil, nil
}

func (Evaluator) ResolveStringValue(context.Context, string, map[string]any) (string, string, string, map[string]any, error) {
	return "", "", "", nil, nil
}

func (Evaluator) ResolveIntValue(context.Context, string, map[string]any) (int64, string, string, map[string]any, error) {
	return 0, "", "", nil, nil
}

func (Evaluator) ResolveFloatValue(context.Context, string, map[string]any) (float64, string, string, map[string]any, error) {
	return 0, "", "", nil, nil
}

func (Evaluator) ResolveObjectValue(context.Context, string, map[string]any) (map[string]any, string, string, map[string]any, error) {
	return nil, "", "", nil, nil
}
