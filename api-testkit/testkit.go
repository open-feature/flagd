// Package testkit is a conformance suite for flagd evaluators: implementations of the flagd-api Evaluator
// interface (github.com/open-feature/flagd/api), the Go counterpart of the Java flagd-api-testkit module.
//
// It runs the flagd testbed's evaluator Gherkin features (evaluator/gherkin) against an evaluator loaded with
// the testbed's evaluator flags (evaluator/flags, see FlagsFor). Both are embedded by the testbed's root module
// (github.com/open-feature/flagd-testbed/v4), so no submodule is needed:
//
//	func TestConformance(t *testing.T) {
//		testkit.Run(t, func(flagsJSON string) (testkit.Evaluator, error) {
//			e := myevaluator.New()
//			return e, e.SetFlags(flagsJSON)
//		})
//	}
//
// Experimental: this API may change in future versions.
package testkit

import (
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/cucumber/godog"
	testbed "github.com/open-feature/flagd-testbed/v4"
	flagdapi "github.com/open-feature/flagd/api"
)

// Evaluator is the interface under test, flagdapi.Evaluator.
type Evaluator = flagdapi.Evaluator

// EvaluatorFactory creates an evaluator loaded with the given flag configuration JSON, the counterpart of the
// Java testkit's EvaluatorFactory.create. It is called once per scenario.
type EvaluatorFactory func(flagsJSON string) (Evaluator, error)

// Option configures Run.
type Option func(*options)

type options struct {
	excludedTags []string
}

// WithExcludedTags skips the scenarios with any of the given tags (with or without the leading "@"), like
// JUnit's @ExcludeTags on a Java testkit subclass.
func WithExcludedTags(tags ...string) Option {
	return func(o *options) {
		o.excludedTags = append(o.excludedTags, tags...)
	}
}

// TestbedVersion reports the flagd-testbed release the features and flags are taken from, without the
// leading "v". It is the version of the github.com/open-feature/flagd-testbed/v4 module in the build.
func TestbedVersion() string {
	return testbed.Version()
}

// Features returns the evaluator Gherkin features, testbed.EvaluatorFeatures.
func Features() fs.FS {
	return testbed.EvaluatorFeatures()
}

// DefaultFlagsFile is the flag file of the evaluator features that have no flag file of their own.
const DefaultFlagsFile = "testkit-flags.json"

// Flags returns the default flag configuration JSON, the testbed's evaluator/flags/testkit-flags.json.
func Flags() string {
	return FlagsFor("")
}

// FlagsFor returns the flag configuration JSON that Run passes to the factory for the scenarios of the given
// feature file: evaluator/flags/<name>-flags.json for <name>.feature if the testbed has that file (as
// jsonlogic-operators-flags.json for jsonlogic-operators.feature), otherwise testkit-flags.json. The flag
// files are not merged: a flag key may exist in one file and be expected to be missing in another.
func FlagsFor(feature string) string {
	flagsFS := testbed.EvaluatorFlags()
	if feature != "" {
		name := strings.TrimSuffix(path.Base(feature), ".feature")
		if content, err := fs.ReadFile(flagsFS, name+"-flags.json"); err == nil {
			return string(content)
		}
	}
	content, err := fs.ReadFile(flagsFS, DefaultFlagsFile)
	if err != nil {
		// Unreachable for a testbed release with evaluator flags; a test of this module checks it.
		panic(err)
	}
	return string(content)
}

// Run runs the evaluator features against the evaluators created by newEvaluator. Every scenario becomes a
// subtest of t.
func Run(t *testing.T, newEvaluator EvaluatorFactory, opts ...Option) {
	t.Helper()
	o := options{}
	for _, opt := range opts {
		opt(&o)
	}

	suite := godog.TestSuite{
		Name: "flagd-evaluator-testkit",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			initializeScenario(sc, newEvaluator)
		},
		Options: &godog.Options{
			Format:   "pretty",
			FS:       Features(),
			Paths:    []string{"."},
			Tags:     tagExpression(o.excludedTags),
			TestingT: t,
			Strict:   true,
		},
	}
	if status := suite.Run(); status != 0 {
		t.Fatalf("flagd evaluator testkit failed with status %d", status)
	}
}

func tagExpression(excluded []string) string {
	expressions := make([]string, 0, len(excluded))
	for _, tag := range excluded {
		expressions = append(expressions, "~@"+strings.TrimPrefix(tag, "@"))
	}
	return strings.Join(expressions, " && ")
}
