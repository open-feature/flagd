import type { Scenario } from "../types";
import { contextToPrettyJson, featureDefinitionToPrettyJson } from "../utils";

export const customReason: Scenario = {
  description: [
    'In this scenario, we have a feature flag with the key "smart-search" that is enabled and has two variants: on and off.',
    'Normally, every targeting match reports the same reason, "TARGETING_MATCH", so you can\'t tell why a user got a variant.',
    'Here, each branch uses the "resolve" operator to explain why, with a custom reason and metadata.',
    '"resolve" is a long form of returning a variant name: {"resolve": ["on"]} is equivalent to "on", and the reason and metadata are optional.',
    'Users who opted in to the beta program ("betaTester" is true) get "on" with the reason "BETA_TESTER", so support can tell why a user sees the new search experience.',
    'Everyone else is split 10/90 between "on" and "off" with the reason "SPLIT", and a "cohort" of "treatment" or "holdback", so analytics can compare search engagement between the two groups.',
    'Experiment by setting "betaTester" to false, then changing the "targetingKey"; for example, "user-a" lands in the holdback cohort and "user-5" in the treatment cohort.',
  ].join(" "),
  flagDefinition: featureDefinitionToPrettyJson({
    flags: {
      "smart-search": {
        state: "ENABLED",
        defaultVariant: "off",
        variants: {
          on: true,
          off: false,
        },
        targeting: {
          if: [
            { var: "betaTester" },
            {
              resolve: [
                "on",
                "BETA_TESTER",
                [["details", "opted in to the beta program"]],
              ],
            },
            {
              fractional: [
                [{ resolve: ["on", "SPLIT", [["cohort", "treatment"]]] }, 10],
                [{ resolve: ["off", "SPLIT", [["cohort", "holdback"]]] }, 90],
              ],
            },
          ],
        },
      },
    },
  }),
  flagKey: "smart-search",
  returnType: "boolean",
  context: contextToPrettyJson({
    targetingKey: "user-a",
    betaTester: true,
  }),
  codeDefault: "false",
};
