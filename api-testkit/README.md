# flagd API testkit

> [!WARNING]
> This module is experimental and may change in future versions.

```shell
go get github.com/open-feature/flagd/api-testkit
```

A conformance suite for flagd evaluators: implementations of the [flagd-api](../api/README.md) `Evaluator` interface (`github.com/open-feature/flagd/api`).
It is the Go counterpart of the Java [`flagd-api-testkit`](https://github.com/open-feature/java-sdk-contrib/tree/main/tools/flagd-api-testkit).

It runs the evaluator Gherkin features of the [flagd testbed](https://github.com/open-feature/flagd-testbed) (`evaluator/gherkin`) with [godog](https://github.com/cucumber/godog) against your evaluator, loaded with the testbed's evaluator flags (`evaluator/flags`).
The features and flags come from the testbed's Go module (`testbed.EvaluatorFeatures()`, `testbed.EvaluatorFlags()`), so you need no submodule and nothing is copied into this module.
flagd/core runs it against its own implementation (`core/pkg/evaluator`).

## Usage

Add the module as a test dependency and write one test:

```go
import testkit "github.com/open-feature/flagd/api-testkit"

func TestEvaluatorConformance(t *testing.T) {
    testkit.Run(t, func(flagsJSON string) (testkit.Evaluator, error) {
        evaluator := myevaluator.New()
        return evaluator, evaluator.SetFlags(flagsJSON)
    })
}
```

The factory is called once per scenario with the flag configuration of its feature (`testkit.FlagsFor`): `evaluator/flags/<name>-flags.json` for `<name>.feature` if the testbed has it (as for `jsonlogic-operators.feature`), otherwise `testkit-flags.json`.
The files are not merged: a flag key may exist in one file and be expected to be missing in another.
Every scenario runs as a subtest of `t`.

To skip scenarios your evaluator does not support yet, exclude their tags, like `@ExcludeTags` on a Java testkit subclass:

```go
testkit.Run(t, factory, testkit.WithExcludedTags("fractional-v1", "fractional-v2"))
```

## What it checks

The steps resolve flags through the `Evaluator` and apply the flagd provider's conventions (see the [flagd-api README](../api/README.md#conventions)):

- on an error, the default value, reason `ERROR` and the error code, normalized to `FLAG_NOT_FOUND`, `TYPE_MISMATCH`, `PARSE_ERROR` or `GENERAL`;
- for reason `DISABLED`, the default value;
- for reason `FALLBACK`, the default value.

Reasons are compared strictly. `FALLBACK` is the evaluator-level reason for a flag without a `defaultVariant` that resolves to no variant, as in the Java and .NET testkits.
Until the testbed's `no-default-variant.feature` expects `FALLBACK` itself, an expected `DEFAULT` for a flag without a `defaultVariant` in the scenario's flag file is checked as `FALLBACK`.

Context values use `bool`, `string`, `int64`, `float64` and `map[string]any`; the targeting key is passed as `targetingKey`.

## Versions

The features and flags are those of the `github.com/open-feature/flagd-testbed/v4` version in your build (`testkit.TestbedVersion()`).
This module requires the testbed release its steps were written for; if you upgrade the testbed past a release whose features need new steps, upgrade this module too.
