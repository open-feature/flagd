package flagdapi

import "errors"

// Resolution reasons flagd reports. The reason of a resolution is free-form: a targeting rule may set any other.
const (
	ReasonStatic         = "STATIC"
	ReasonDefault        = "DEFAULT"
	ReasonTargetingMatch = "TARGETING_MATCH"
	ReasonSplit          = "SPLIT"
	ReasonDisabled       = "DISABLED"
	ReasonUnknown        = "UNKNOWN"
	ReasonError          = "ERROR"
	// ReasonFallback says that the flag has no variant to serve; the provider reports it to the SDK as
	// ReasonDefault.
	ReasonFallback = "FALLBACK"
)

// Evaluation error codes, as defined by flagd.
const (
	ErrorCodeFlagNotFound = "FLAG_NOT_FOUND"
	ErrorCodeParseError   = "PARSE_ERROR"
	ErrorCodeTypeMismatch = "TYPE_MISMATCH"
	ErrorCodeGeneral      = "GENERAL"
	ErrorCodeFlagDisabled = "FLAG_DISABLED"
)

// ErrorCode returns the flagd error code an evaluation error carries: the result of its ErrorCode() string
// method if err, or an error it wraps, has one; otherwise err.Error(). It returns "" for a nil error.
//
// Implementations do not need this function: returning errors.New(ErrorCodeFlagNotFound), or any error with
// an ErrorCode() string method, is enough.
func ErrorCode(err error) string {
	if err == nil {
		return ""
	}
	var coded interface{ ErrorCode() string }
	if errors.As(err, &coded) {
		return coded.ErrorCode()
	}
	return err.Error()
}
