// Package flagdapi defines the interface between the flagd provider's in-process resolver and a flag
// evaluator, the Go counterpart of the Java flagd-api module
// (dev.openfeature.contrib.tools.flagd.api.Evaluator).
//
// The module lives in the flagd repository, next to flagd/core, the reference implementation, so that
// flagd/core, other evaluators and the flagd provider can all depend on it. Its import path is
// github.com/open-feature/flagd/api; the package is named flagdapi:
//
//	import flagdapi "github.com/open-feature/flagd/api"
//
// Every signature uses only builtin and standard-library types. Go interfaces are satisfied structurally, so
// an evaluator implements Evaluator without importing this module (or the flagd provider, or flagd/core).
// Importing it, for example for a compile-time check, is optional:
//
//	var _ flagdapi.Evaluator = (*MyEvaluator)(nil)
//
// Experimental: this API may change in future versions.
package flagdapi

import "context"

// Evaluator combines flag storage and flag evaluation in a single abstraction: it is given the flagd flag
// configuration JSON of every sync and evaluates flags against it.
//
// # Resolution results
//
// The Resolve methods return the value, the variant, the reason, the flag metadata and an error. The metadata is
// the flag's metadata, including the flag set metadata it inherits; it may be nil.
//
// No variant means no value: without an error, an empty variant tells the provider to return the caller's
// default value, for example for a disabled flag or a flag without a default variant. ReasonFallback says that
// the flag has no variant to serve, and the provider reports it to the SDK as ReasonDefault; a reason is
// otherwise free-form and passed on as it is.
//
// # Errors
//
// An evaluation error carries a flagd error code (one of the ErrorCode* constants). The code is taken from
// the error's ErrorCode() string method if the error, or any error it wraps, has one; otherwise err.Error()
// is the code itself, as returned by errors.New(ErrorCodeFlagNotFound). See ErrorCode. Unknown codes are
// reported as ErrorCodeGeneral.
//
// Implementations must be safe for concurrent use: flags are resolved while new configurations are set.
type Evaluator interface {
	// SetFlags replaces the flag configuration with the given flagd flag configuration JSON.
	SetFlags(flagConfigurationJSON string) error

	// SetFlagsAndGetChangedKeys replaces the flag configuration like SetFlags and returns the keys of the flags
	// that were added, modified or removed. The provider emits PROVIDER_CONFIGURATION_CHANGED with these keys
	// when there are any.
	SetFlagsAndGetChangedKeys(flagConfigurationJSON string) ([]string, error)

	// FlagSetMetadata returns the flag set metadata: the top-level "metadata" of the current flag configuration.
	FlagSetMetadata() map[string]any

	// ResolveBooleanValue resolves a boolean flag.
	ResolveBooleanValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (
		value bool, variant string, reason string, metadata map[string]any, err error)

	// ResolveStringValue resolves a string flag.
	ResolveStringValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (
		value string, variant string, reason string, metadata map[string]any, err error)

	// ResolveIntValue resolves an integer flag.
	ResolveIntValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (
		value int64, variant string, reason string, metadata map[string]any, err error)

	// ResolveFloatValue resolves a float flag.
	ResolveFloatValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (
		value float64, variant string, reason string, metadata map[string]any, err error)

	// ResolveObjectValue resolves an object flag.
	ResolveObjectValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (
		value map[string]any, variant string, reason string, metadata map[string]any, err error)
}
