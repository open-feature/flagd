---
description: flagd resolve custom operation
---

# Resolve Operation

!!! tip "Introduced in flagd v0.20.0"

    `resolve` was introduced in flagd v0.20.0 (see the [ADR](../../architecture-decisions/targeting-variant-metadata.md)).
    Upgrade flagd and all in-process providers to the [supported versions](#supported-versions) before using it in a configuration.

`resolve` ends a targeting rule with a variant, and optionally a custom reason and metadata for the branch that fired.

`"red"` and `{ "resolve": ["red"] }` select the same variant.

The variant is coerced like a plain targeting result: booleans become `"true"` or `"false"`, and the behavior of numbers is not defined.

A `null` variant falls back like a plain `null` result: to `defaultVariant`, or to the caller's code default if there is none.

The reason is free-form, and replaces the reason the equivalent plain result would report (`TARGETING_MATCH` for a variant, `DEFAULT` for `null`); a missing or null reason keeps it.

Standard reasons such as `DISABLED` are passed through like any other; they never change the outcome, so use them sensibly.

Metadata is a shallow list of `[key, value]` pairs.

Values are strings, numbers, or booleans.

Rule metadata overwrites flag metadata, which overwrites flag set metadata.

`flagSetId` and `version` are reserved for flag set metadata and can't be overridden.

`resolve` is terminal.

It is valid as the whole targeting rule, as a result of `if`, or as the variant of a `fractional` bucket, as in the [example below](#fractional-split).

The [targeting schema](../schema.md) rejects `resolve` anywhere else, such as inside `==`, `cat`, or the bucketing value or weight of `fractional`, and rejects malformed literal arguments.

Like any other configuration that doesn't conform to the schema, flagd logs a warning at load, and the evaluation result is undefined.

Every argument may be computed with other operators, such as `var` or `cat`: the variant, the reason, and the metadata list, its pairs, their keys, and their values.

When a computed argument is malformed, such as an object variant or a metadata number that is `NaN` or infinite, `resolve` returns null like the other custom operations, and the flag falls back to its default variant.

```json
{
  "resolve": [
    "on",
    "SPLIT_RANDOM",
    [["details", "us-10pct-rollout"]]
  ]
}
```

## Example

```json
{
  "flags": {
    "acceptable-feature-stability": {
      "state": "ENABLED",
      "defaultVariant": "ga",
      "variants": {
        "alpha": "alpha",
        "beta": "beta",
        "ga": "ga"
      },
      "targeting": {
        "if": [
          { "===": [{ "var": "customerId" }, "customer-A"] },
          {
            "resolve": [
              "alpha",
              "TARGETING_MATCH",
              [["details", "explicit allowlist for enterprise pilot"]]
            ]
          },
          { "in": [{ "var": "customerId" }, ["customer-B1", "customer-B2"]] },
          { "resolve": ["beta", "TARGETING_MATCH"] },
          { "resolve": ["ga", "FALLTHROUGH"] }
        ]
      }
    }
  }
}
```

The `alpha` and `beta` branches both say why they matched.

The final branch selects `ga` with reason `FALLTHROUGH`.

## Fractional split

```json
{
  "fractional": [
    [{ "resolve": ["on", "SPLIT", [["details", "treatment"]]] }, 10],
    [{ "resolve": ["off", "SPLIT", [["details", "holdback"]]] }, 90]
  ]
}
```

Each bucket reports which one fired.

Wrapping a bucket's variant in `resolve` does not change which bucket a user lands in.

## Supported versions

Older versions don't support `resolve`, and fail to evaluate flags that use it.

| Language | Package                                                  | Minimum version |
| -------- | -------------------------------------------------------- | --------------- |
| flagd    | `flagd`                                                  | v0.20.0         |
| Go       | `github.com/open-feature/flagd/core`                     | v0.20.0         |
| Go       | `github.com/open-feature/go-sdk-contrib/providers/flagd` | v0.8.2          |
| Java     | `dev.openfeature.contrib.tools:flagd-core`               | 4.0.0           |
| Java     | `dev.openfeature.contrib.providers:flagd`                | 0.15.1          |
| JS       | `@openfeature/flagd-core`                                | 5.1.0           |
| JS       | `@openfeature/flagd-provider`                            | 0.18.1          |
| Python   | `openfeature-flagd-core`                                 | 2.1.0           |
| Python   | `openfeature-provider-flagd`                             | 0.6.2           |
| .NET     | `OpenFeature.Providers.Flagd.Core`                       | 2.1.0           |
| .NET     | `OpenFeature.Providers.Flagd`                            | 0.8.3           |
| Ruby     | `openfeature-flagd-provider`                             | 0.2.3           |
| C++      | `cpp-sdk-contrib/providers/flagd`                        | unreleased      |
| Rust     | `open-feature-flagd`                                     | planned         |

Providers that only support RPC, such as PHP, Elixir, and Kotlin, get `resolve` from flagd, so flagd v0.20.0 is enough.
