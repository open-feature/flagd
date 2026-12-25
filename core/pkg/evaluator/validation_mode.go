package evaluator

import (
	"fmt"
	"strings"
)

// ValidationMode controls what happens when a flag configuration does not conform to the JSON schema.
type ValidationMode int

const (
	// ValidationModeWarn logs schema violations and applies the configuration anyway. This is the default.
	ValidationModeWarn ValidationMode = iota
	// ValidationModeOff skips schema validation.
	ValidationModeOff
	// ValidationModeFail rejects configurations which violate the schema, so the last good one stays in force.
	ValidationModeFail
)

// ParseValidationMode converts "OFF", "WARN" or "FAIL" (in any case) to a ValidationMode.
func ParseValidationMode(mode string) (ValidationMode, error) {
	switch strings.ToUpper(mode) {
	case "OFF":
		return ValidationModeOff, nil
	case "WARN":
		return ValidationModeWarn, nil
	case "FAIL":
		return ValidationModeFail, nil
	default:
		return ValidationModeWarn, fmt.Errorf("invalid validation mode '%s': must be one of OFF, WARN, FAIL", mode)
	}
}

// WithValidationMode sets how flag configurations which violate the JSON schema are handled.
func WithValidationMode(mode ValidationMode) JSONEvaluatorOption {
	return func(je *JSON) {
		je.validationMode = mode
	}
}
