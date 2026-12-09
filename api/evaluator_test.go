package flagdapi_test

import (
	"errors"
	"fmt"
	"testing"

	flagdapi "github.com/open-feature/flagd/api"
	"github.com/open-feature/flagd/api/internal/zerodep"
)

// zerodep.Evaluator does not import flagdapi: Go interfaces are satisfied structurally.
var _ flagdapi.Evaluator = zerodep.Evaluator{}

type codedError struct{ code string }

func (e codedError) Error() string     { return "evaluation failed" }
func (e codedError) ErrorCode() string { return e.code }

func TestErrorCode(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"error string", errors.New(flagdapi.ErrorCodeFlagNotFound), flagdapi.ErrorCodeFlagNotFound},
		{"ErrorCode method", codedError{flagdapi.ErrorCodeTypeMismatch}, flagdapi.ErrorCodeTypeMismatch},
		{"wrapped ErrorCode method", fmt.Errorf("wrapped: %w", codedError{flagdapi.ErrorCodeParseError}), flagdapi.ErrorCodeParseError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := flagdapi.ErrorCode(tt.err); got != tt.want {
				t.Fatalf("ErrorCode() = %q, want %q", got, tt.want)
			}
		})
	}
}
