// Package conformance_test runs the flagd-api testkit against the evaluators of this repository. It is a module
// of its own so that core does not require api-testkit, and it is not released.
package conformance_test

import (
	"testing"

	testkit "github.com/open-feature/flagd/api-testkit"
	"github.com/open-feature/flagd/core/pkg/evaluator"
	"github.com/open-feature/flagd/core/pkg/logger"
)

// TestAPIEvaluatorConformance runs the flagd-api testkit (the flagd testbed's evaluator features) against
// flagd/core, like the Java FlagdCoreEvaluatorTest runs the flagd-api-testkit against flagd-core.
func TestAPIEvaluatorConformance(t *testing.T) {
	testkit.Run(t, func(flagsJSON string) (testkit.Evaluator, error) {
		e, err := evaluator.NewAPIEvaluator(logger.NewLogger(nil, false), "testkit")
		if err != nil {
			return nil, err
		}
		return e, e.SetFlags(flagsJSON)
	},
		// flagd/core implements neither the legacy (v1) nor the pre-cbor (v2) fractional bucketing.
		testkit.WithExcludedTags("fractional-v1", "fractional-v2"),
	)
}
