package testkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/cucumber/godog"
	flagdapi "github.com/open-feature/flagd/api"
)

// targetingKey is the evaluation context key of the targeting key, as the flagd provider passes it.
const targetingKey = "targetingKey"

// scenario is the state of one scenario.
type scenario struct {
	newEvaluator EvaluatorFactory
	flags        string
	evaluator    Evaluator
	context      map[string]any

	flagType     string
	flagKey      string
	defaultValue any

	evaluated bool
	result    result
}

// result is a resolution after the provider's conventions are applied (see flagdapi.Evaluator): the default
// value on errors and for the DISABLED and FALLBACK reasons, and the error code normalized like the provider
// does. The reason is kept as the evaluator reported it.
type result struct {
	value     any
	variant   string
	reason    string
	metadata  map[string]any
	errorCode string
	err       error
}

func initializeScenario(sc *godog.ScenarioContext, newEvaluator EvaluatorFactory) {
	s := &scenario{newEvaluator: newEvaluator, context: map[string]any{}}

	sc.Before(func(ctx context.Context, sc *godog.Scenario) (context.Context, error) {
		s.flags = FlagsFor(sc.Uri)
		return ctx, nil
	})

	sc.Step(`^an evaluator$`, s.anEvaluator)

	sc.Step(`^a ([A-Za-z]+)-flag with key "([^"]*)" and a fallback value "(.*)"$`, s.aFlag)
	sc.Step(`^the flag was evaluated with details$`, s.evaluate)
	sc.Step(`^the resolved details value should be "(.*)"$`, s.valueShouldBe)
	sc.Step(`^the reason should be "([^"]*)"$`, s.reasonShouldBe)
	sc.Step(`^the variant should be "([^"]*)"$`, s.variantShouldBe)
	sc.Step(`^the error-code should be "([^"]*)"$`, s.errorCodeShouldBe)
	sc.Step(`^the resolved metadata is empty$`, s.metadataIsEmpty)
	sc.Step(`^the resolved metadata should contain$`, s.metadataShouldContain)

	sc.Step(`^a context containing a key "([^"]*)", with type "([^"]*)" and with value "(.*)"$`, s.contextKey)
	sc.Step(`^a context with the following keys:$`, s.contextKeys)
	sc.Step(`^a context containing a targeting key with value "([^"]*)"$`, s.contextTargetingKey)
	sc.Step(`^a context containing a nested property with outer key "([^"]*)" and inner key "([^"]*)", with value "([^"]*)"$`,
		s.contextNestedProperty)
}

func (s *scenario) anEvaluator() error {
	evaluator, err := s.newEvaluator(s.flags)
	if err != nil {
		return fmt.Errorf("creating the evaluator: %w", err)
	}
	if evaluator == nil {
		return errors.New("the evaluator factory returned nil")
	}
	s.evaluator = evaluator
	return nil
}

func (s *scenario) aFlag(flagType, key, defaultValue string) error {
	value, err := convert(defaultValue, flagType)
	if err != nil {
		return err
	}
	s.flagType, s.flagKey, s.defaultValue = flagType, key, value
	return nil
}

func (s *scenario) evaluate(ctx context.Context) error {
	if s.evaluator == nil {
		return errors.New(`no evaluator: missing step "an evaluator"`)
	}
	var (
		value    any
		variant  string
		reason   string
		metadata map[string]any
		err      error
	)
	switch s.flagType {
	case "Boolean":
		value, variant, reason, metadata, err = s.evaluator.ResolveBooleanValue(ctx, s.flagKey, s.context)
	case "String":
		value, variant, reason, metadata, err = s.evaluator.ResolveStringValue(ctx, s.flagKey, s.context)
	case "Integer":
		value, variant, reason, metadata, err = s.evaluator.ResolveIntValue(ctx, s.flagKey, s.context)
	case "Float":
		value, variant, reason, metadata, err = s.evaluator.ResolveFloatValue(ctx, s.flagKey, s.context)
	case "Object":
		value, variant, reason, metadata, err = s.evaluator.ResolveObjectValue(ctx, s.flagKey, s.context)
	default:
		return fmt.Errorf("unknown flag type %q", s.flagType)
	}

	s.evaluated = true
	switch {
	case err != nil:
		s.result = result{value: s.defaultValue, reason: flagdapi.ReasonError, metadata: metadata,
			errorCode: errorCode(err), err: err}
	case reason == flagdapi.ReasonDisabled:
		s.result = result{value: s.defaultValue, reason: flagdapi.ReasonDisabled, metadata: metadata}
	case reason == flagdapi.ReasonFallback:
		s.result = result{value: s.defaultValue, reason: flagdapi.ReasonFallback, metadata: metadata}
	default:
		s.result = result{value: value, variant: variant, reason: reason, metadata: metadata}
	}
	return nil
}

// errorCode normalizes an evaluation error's code like the flagd provider does.
func errorCode(err error) string {
	switch code := flagdapi.ErrorCode(err); code {
	case flagdapi.ErrorCodeFlagNotFound, flagdapi.ErrorCodeTypeMismatch, flagdapi.ErrorCodeParseError:
		return code
	default:
		return flagdapi.ErrorCodeGeneral
	}
}

func (s *scenario) evaluatedResult() (result, error) {
	if !s.evaluated {
		return result{}, errors.New(`the flag was not evaluated: missing step "the flag was evaluated with details"`)
	}
	return s.result, nil
}

func (s *scenario) valueShouldBe(expected string) error {
	r, err := s.evaluatedResult()
	if err != nil {
		return err
	}
	want, err := convert(expected, s.flagType)
	if err != nil {
		return err
	}
	if !equalValues(r.value, want) {
		return fmt.Errorf("expected value %#v, got %#v (reason %s, error %v)", want, r.value, r.reason, r.err)
	}
	return nil
}

func (s *scenario) reasonShouldBe(expected string) error {
	r, err := s.evaluatedResult()
	if err != nil {
		return err
	}
	if expected == flagdapi.ReasonDefault && !hasDefaultVariant(s.flags, s.flagKey) {
		// Workaround until the testbed's no-default-variant feature expects FALLBACK: at the evaluator level,
		// a flag without a defaultVariant that resolves to no variant reports FALLBACK (the provider reports
		// it as DEFAULT, which is what the feature describes).
		expected = flagdapi.ReasonFallback
	}
	if r.reason != expected {
		return fmt.Errorf("expected reason %s, got %s (error %v)", expected, r.reason, r.err)
	}
	return nil
}

// hasDefaultVariant reports whether the flag has a non-null defaultVariant in the flag configuration. A flag
// that is not in the configuration counts as having one, so the expected reason is compared as it is.
func hasDefaultVariant(flagsJSON, flagKey string) bool {
	var config struct {
		Flags map[string]struct {
			DefaultVariant *string `json:"defaultVariant"`
		} `json:"flags"`
	}
	if err := json.Unmarshal([]byte(flagsJSON), &config); err != nil {
		return true
	}
	flag, ok := config.Flags[flagKey]
	return !ok || (flag.DefaultVariant != nil && *flag.DefaultVariant != "")
}

func (s *scenario) variantShouldBe(expected string) error {
	r, err := s.evaluatedResult()
	if err != nil {
		return err
	}
	if r.variant != expected {
		return fmt.Errorf("expected variant %q, got %q", expected, r.variant)
	}
	return nil
}

func (s *scenario) errorCodeShouldBe(expected string) error {
	r, err := s.evaluatedResult()
	if err != nil {
		return err
	}
	if r.errorCode != expected {
		return fmt.Errorf("expected error code %q, got %q (error %v)", expected, r.errorCode, r.err)
	}
	return nil
}

func (s *scenario) metadataIsEmpty() error {
	r, err := s.evaluatedResult()
	if err != nil {
		return err
	}
	if len(r.metadata) != 0 {
		return fmt.Errorf("expected no metadata, got %v", r.metadata)
	}
	return nil
}

func (s *scenario) metadataShouldContain(table *godog.Table) error {
	r, err := s.evaluatedResult()
	if err != nil {
		return err
	}
	rows, err := tableRows(table)
	if err != nil {
		return err
	}
	for _, row := range rows {
		key, valueType := row["key"], row["metadata_type"]
		want, err := convert(row["value"], valueType)
		if err != nil {
			return err
		}
		got, ok := r.metadata[key]
		if !ok {
			return fmt.Errorf("expected metadata key %q, got %v", key, r.metadata)
		}
		if !equalValues(got, want) {
			return fmt.Errorf("expected metadata %q to be %#v, got %#v", key, want, got)
		}
	}
	return nil
}

func (s *scenario) contextKey(key, valueType, value string) error {
	converted, err := convert(value, valueType)
	if err != nil {
		return err
	}
	s.context[key] = converted
	return nil
}

func (s *scenario) contextKeys(table *godog.Table) error {
	rows, err := tableRows(table)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if err := s.contextKey(row["key"], row["type"], row["value"]); err != nil {
			return err
		}
	}
	return nil
}

func (s *scenario) contextTargetingKey(value string) error {
	s.context[targetingKey] = value
	return nil
}

func (s *scenario) contextNestedProperty(outer, inner, value string) error {
	s.context[outer] = map[string]any{inner: value}
	return nil
}

// tableRows returns the rows of a table with a header row as maps from column name to cell value.
func tableRows(table *godog.Table) ([]map[string]string, error) {
	if len(table.Rows) == 0 {
		return nil, errors.New("expected a table with a header row")
	}
	header := table.Rows[0].Cells
	rows := make([]map[string]string, 0, len(table.Rows)-1)
	for _, row := range table.Rows[1:] {
		values := make(map[string]string, len(header))
		for i, cell := range row.Cells {
			values[header[i].Value] = cell.Value
		}
		rows = append(rows, values)
	}
	return rows, nil
}

// convert converts a Gherkin value to the Go type the Evaluator uses for the given flagd type.
func convert(value, valueType string) (any, error) {
	if valueType == "Null" || (value == "null" && valueType != "String") {
		return nil, nil
	}
	switch valueType {
	case "Boolean":
		return strconv.ParseBool(value)
	case "String":
		return value, nil
	case "Integer":
		if value == "" {
			return int64(0), nil
		}
		return strconv.ParseInt(value, 10, 64)
	case "Float":
		if value == "" {
			return float64(0), nil
		}
		return strconv.ParseFloat(value, 64)
	case "Object":
		if value == "" {
			return map[string]any{}, nil
		}
		// Gherkin table cells escape quotes as \"
		value = strings.ReplaceAll(value, `\"`, `"`)
		var object any
		if err := json.Unmarshal([]byte(value), &object); err != nil {
			return nil, fmt.Errorf("invalid Object value %q: %w", value, err)
		}
		return object, nil
	default:
		return nil, fmt.Errorf("unknown type %q", valueType)
	}
}

// equalValues compares values, treating numbers of different Go types as equal if their values are, and
// objects by their JSON representation.
func equalValues(got, want any) bool {
	if gotInt, ok := toInt(got); ok {
		if wantInt, ok := toInt(want); ok {
			return gotInt == wantInt
		}
	}
	if gotNumber, ok := toFloat(got); ok {
		wantNumber, ok := toFloat(want)
		return ok && gotNumber == wantNumber
	}
	switch want.(type) {
	case map[string]any, []any:
		return reflect.DeepEqual(normalizeJSON(got), normalizeJSON(want))
	}
	return reflect.DeepEqual(got, want)
}

func toInt(value any) (int64, bool) {
	switch v := value.(type) {
	case int:
		return int64(v), true
	case int32:
		return int64(v), true
	case int64:
		return v, true
	}
	return 0, false
}

func toFloat(value any) (float64, bool) {
	switch v := value.(type) {
	case int:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case float32:
		return float64(v), true
	case float64:
		return v, true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	}
	return 0, false
}

func normalizeJSON(value any) any {
	data, err := json.Marshal(value)
	if err != nil {
		return value
	}
	var normalized any
	if err := json.Unmarshal(data, &normalized); err != nil {
		return value
	}
	return normalized
}
