# flagd API

> [!WARNING]
> This module is experimental and may change in future versions.

```go
import flagdapi "github.com/open-feature/flagd/api"
```

`flagdapi.Evaluator` is the interface between the in-process resolver of the Go [flagd provider](https://github.com/open-feature/go-sdk-contrib/tree/main/providers/flagd) and a flag evaluator.
It is the Go counterpart of the Java [`flagd-api`](https://github.com/open-feature/java-sdk-contrib/tree/main/tools/flagd-api) module's `Evaluator`.
An evaluator owns its flag storage: it is given the flagd flag configuration JSON of every sync and evaluates flags against it.

```go
type Evaluator interface {
    SetFlags(flagConfigurationJSON string) error
    SetFlagsAndGetChangedKeys(flagConfigurationJSON string) ([]string, error)
    FlagSetMetadata() map[string]any

    ResolveBooleanValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (value bool, variant string, reason string, metadata map[string]any, err error)
    ResolveStringValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (value string, variant string, reason string, metadata map[string]any, err error)
    ResolveIntValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (value int64, variant string, reason string, metadata map[string]any, err error)
    ResolveFloatValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (value float64, variant string, reason string, metadata map[string]any, err error)
    ResolveObjectValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (value map[string]any, variant string, reason string, metadata map[string]any, err error)
}
```

## Where it fits

| Java (`java-sdk-contrib/tools`) | Go                                                    |
|---------------------------------|-------------------------------------------------------|
| `flagd-api`                     | `github.com/open-feature/flagd/api` (this module)     |
| `flagd-core`                    | `github.com/open-feature/flagd/core`                  |
| `flagd-api-testkit`             | `github.com/open-feature/flagd/api-testkit`, running the [flagd testbed](https://github.com/open-feature/flagd-testbed)'s evaluator features |

The module lives next to flagd/core, the reference evaluator, so the dependencies point one way:
evaluators (flagd/core or your own) implement this interface, and the flagd provider consumes it.

## No dependency needed

Every signature uses only builtin and standard-library types, and Go interfaces are satisfied structurally.
An evaluator therefore implements `Evaluator` without importing this module, the flagd provider or flagd/core.
This module itself has no dependencies; importing it for a compile-time check is optional:

```go
var _ flagdapi.Evaluator = (*MyEvaluator)(nil)
```

## Conventions

- **No value:** without an error, an empty variant means no value, and the provider returns the caller's default value.
  This is what a disabled flag (reason `DISABLED`) and a flag without a default variant (reason `FALLBACK`) return.
- **Reasons:** `FALLBACK` says that the flag has no variant to serve; the provider reports it to the SDK as `DEFAULT`.
  A reason is otherwise free-form and passed on as it is.
  The `Reason*` constants are `STATIC`, `DEFAULT`, `TARGETING_MATCH`, `SPLIT`, `DISABLED`, `UNKNOWN`, `ERROR` and `FALLBACK`.
- **Errors:** an evaluation error carries a flagd error code (`FLAG_NOT_FOUND`, `PARSE_ERROR`, `TYPE_MISMATCH`, `GENERAL`, ...).
  The code is the result of the error's `ErrorCode() string` method if it, or an error it wraps, has one; otherwise `err.Error()` is the code, as in `errors.New("FLAG_NOT_FOUND")`.
  `flagdapi.ErrorCode(err)` reads it. Unknown codes are reported as `GENERAL`.
- **Metadata:** a resolution's metadata is the flag's metadata, including the flag set metadata it inherits; it may be nil.
- **Changed keys:** `SetFlagsAndGetChangedKeys` returns the keys of the flags that were added, modified or removed.
  The provider emits `PROVIDER_CONFIGURATION_CHANGED` with them when there are any.
- **Concurrency:** flags are resolved while new configurations are set, so implementations must be safe for concurrent use.
