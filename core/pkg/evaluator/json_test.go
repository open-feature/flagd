//nolint:wrapcheck
package evaluator_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	flagdEvaluator "github.com/open-feature/flagd/core/pkg/evaluator"
	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/model"
	"github.com/open-feature/flagd/core/pkg/store"
	"github.com/open-feature/flagd/core/pkg/sync"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

const InvalidFlags = `{
  "flags": {
    "invalidFlag": {
      "notState": "ENABLED",
      "notVariants": {
        "on": true,
        "off": false
      },
      "notDefaultVariant": "on"
    }
  }
}`

const ValidFlags = `{
  "flags": {
    "validFlag": {
      "state": "ENABLED",
      "variants": {
        "on": true,
        "off": false
      },
      "defaultVariant": "on"
    }
  }
}`

const ValidArrayFlags = `{
  "flags": [
    {
      "key": "validFlag",
      "state": "ENABLED",
      "variants": {
        "on": true,
        "off": false
      },
      "defaultVariant": "on",
      "metadata": {
        "flagSetId": "test",
        "version": 3
      }
    }
  ]
}`

const NullDefault = `{
  "flags": {
    "validFlag": {
      "state": "ENABLED",
      "variants": {
        "on": true,
        "off": false
      },
      "defaultVariant": null
    }
  }
}`

const UndefinedDefault = `{
  "flags": {
    "validFlag": {
      "state": "ENABLED",
      "variants": {
        "on": true,
        "off": false
      }
    }
  }
}`

const NullDefaultWithTargetting = `{
  "flags": {
    "validFlag": {
      "state": "ENABLED",
      "variants": {
        "on": true,
        "off": false
      },
      "defaultVariant": null,
	  "targeting": {
        "if": [
          {
            "==": [
              {
                "var": [
                  "key"
                ]
              },
              "value"
            ]
          },
          "on"
        ]
      }
    }
  }
}`

const UndefinedDefaultWithTargetting = `{
  "flags": {
    "validFlag": {
      "state": "ENABLED",
      "variants": {
        "on": true,
        "off": false
      },
	  "targeting": {
        "if": [
          {
            "==": [
              {
                "var": [
                  "key"
                ]
              },
              "value"
            ]
          },
          "on"
        ]
      }
    }
  }
}`

const (
	FlagSetID                  = "testSetId"
	Version                    = "v33"
	ValidFlag                  = "validFlag"
	MissingFlag                = "missingFlag"
	StaticBoolFlag             = "staticBoolFlag"
	StaticBoolValue            = true
	StaticStringFlag           = "staticStringFlag"
	StaticStringValue          = "#CC0000"
	StaticFloatFlag            = "staticFloatFlag"
	StaticFloatValue   float64 = 1
	StaticIntFlag              = "staticIntFlag"
	StaticIntValue     int64   = 1
	StaticObjectFlag           = "staticObjectFlag"
	StaticObjectValue          = `{"abc": 123}`
	DynamicBoolFlag            = "targetingBoolFlag"
	DynamicBoolValue           = true
	DynamicStringFlag          = "targetingStringFlag"
	DynamicStringValue         = "my-string"
	DynamicFloatFlag           = "targetingFloatFlag"
	DynamicFloatValue  float64 = 100
	DynamicIntFlag             = "targetingNumberFlag"
	DynamicIntValue    int64   = 100
	DynamicObjectFlag          = "targetingObjectFlag"
	DynamicObjectValue         = `{ "key": true }`
	ColorProp                  = "color"
	ColorValue                 = "yellow"
	DisabledFlag               = "disabledFlag"
	MetadataFlag               = "metadataFlag"
	VersionOverride            = "v66"
)

var flagConfig = fmt.Sprintf(`{
	"metadata": {
		"flagSetId": "%s",
		"version": "%s"
	},
  "flags": {
    "%s": {
      "state": "ENABLED",
      "variants": {
        "on": %t,
        "off": false
      },
      "defaultVariant": "on"
    },
		"%s": {
      "state": "ENABLED",
      "variants": {
        "red": "%s",
        "blue": "#0000CC"
      },
      "defaultVariant": "red"
    },
		"%s": {
      "state": "ENABLED",
      "variants": {
        "one": %f,
        "two": 2
      },
      "defaultVariant": "one"
    },
	"%s": {
		"state": "ENABLED",
		"variants": {
		  "one": %d,
		  "two": 2
		},
		"defaultVariant": "one"
	  },
		"%s": {
      "state": "ENABLED",
      "variants": {
        "obj1": %s,
        "obj2": {
					"xyz": true
				}
      },
      "defaultVariant": "obj1"
    },
		"%s": {
      "state": "ENABLED",
      "variants": {
        "bool1": %t,
        "bool2": false
      },
      "defaultVariant": "bool2",
			"targeting": {
        "if": [
          {
            "==": [
              {
                "var": [
                  "%s"
                ]
              },
              "%s"
            ]
          },
          "bool1",
          null
        ]
      }
    },
		"%s": {
      "state": "ENABLED",
      "variants": {
        "str1": "%s",
        "str2": "other"
      },
      "defaultVariant": "str2",
			"targeting": {
        "if": [
          {
            "==": [
              {
                "var": [
                  "%s"
                ]
              },
              "%s"
            ]
          },
          "str1",
          null
        ]
      }
    },
		"%s": {
      "state": "ENABLED",
      "variants": {
        "number1": %f,
        "number2": 200
      },
      "defaultVariant": "number2",
			"targeting": {
        "if": [
          {
            "==": [
              {
                "var": [
                  "%s"
                ]
              },
              "%s"
            ]
          },
          "number1",
          null
        ]
      }
    },
	"%s": {
		"state": "ENABLED",
		"variants": {
		  "number1": %d,
		  "number2": 200
		},
		"defaultVariant": "number2",
			  "targeting": {
		  "if": [
			{
			  "==": [
				{
				  "var": [
					"%s"
				  ]
				},
				"%s"
			  ]
			},
			"number1",
			null
		  ]
		}
	  },
		"%s": {
      "state": "ENABLED",
      "variants": {
        "object1": %s,
        "object2": {}
      },
      "defaultVariant": "object2",
			"targeting": {
        "if": [
          {
            "==": [
              {
                "var": [
                  "%s"
                ]
              },
              "%s"
            ]
          },
          "object1",
          null
        ]
      }
    },
	"%s": {
      "state": "DISABLED",
      "variants": {
        "on": true,
        "off": false
      },
      "defaultVariant": "on"
    },
	"%s": {
      "state": "ENABLED",
      "variants": {
        "on": true,
        "off": false
      },
      "defaultVariant": "on",
			"metadata": {
				"version": "%s"
			}
    }
  }
}`,
	FlagSetID,
	Version,
	StaticBoolFlag,
	StaticBoolValue,
	StaticStringFlag,
	StaticStringValue,
	StaticFloatFlag,
	StaticFloatValue,
	StaticIntFlag,
	StaticIntValue,
	StaticObjectFlag,
	StaticObjectValue,
	DynamicBoolFlag,
	DynamicBoolValue,
	ColorProp,
	ColorValue,
	DynamicStringFlag,
	DynamicStringValue,
	ColorProp,
	ColorValue,
	DynamicFloatFlag,
	DynamicFloatValue,
	ColorProp,
	ColorValue,
	DynamicIntFlag,
	DynamicIntValue,
	ColorProp,
	ColorValue,
	DynamicObjectFlag,
	DynamicObjectValue,
	ColorProp,
	ColorValue,
	DisabledFlag,
	MetadataFlag,
	VersionOverride)

func TestGetState_Valid_ContainsFlag(t *testing.T) {
	testCases := map[string]string{
		"map configuration":   ValidFlags,
		"array configuration": ValidArrayFlags,
	}

	for name, tc := range testCases {
		flagConfig := tc // Capture loop variable
		t.Run(name, func(t *testing.T) {
			evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
			err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
			if err != nil {
				t.Fatalf("Expected no error")
			}

			// get the state
			state := evaluator.ResolveAsAnyValue(context.Background(), "", ValidFlag, nil)
			if state.Error != nil {
				t.Fatalf("expected no error %v: %v", state.Error, state.Reason)
			}
		})
	}
}

func TestSetState_Invalid_Error(t *testing.T) {
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())

	// set state with an invalid flag definition
	err := evaluator.SetState(sync.DataSync{FlagData: InvalidFlags, Source: "testSource"})
	if err != nil {
		t.Fatalf("unexpected error")
	}
}

func TestSetState_Valid_NoError(t *testing.T) {
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())

	// set state with a valid flag definition
	err := evaluator.SetState(sync.DataSync{FlagData: ValidFlags, Source: "testSource"})
	if err != nil {
		t.Fatalf("expected no error")
	}
}

func TestResolveAllValues(t *testing.T) {
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
	if err != nil {
		t.Fatalf("expected no error")
	}
	tests := []struct {
		context map[string]interface{}
	}{
		{
			context: map[string]interface{}{},
		},
		{
			context: map[string]interface{}{ColorProp: ColorValue},
		},
	}
	const reqID = "default"
	for _, test := range tests {
		vals, _, err := evaluator.ResolveAllValues(context.TODO(), reqID, test.context)
		if err != nil {
			t.Error("error from resolver", err)
		}

		for _, val := range vals {
			// disabled flag must not be ignored from bulk evaluation
			if val.FlagKey == DisabledFlag {
				assert.Equal(t, model.DisabledReason, val.Reason)
				assert.Nil(t, val.Error)
				continue
			}

			switch vT := val.Value.(type) {
			case bool:
				v, _, reason, _, _ := evaluator.ResolveBooleanValue(context.TODO(), reqID, val.FlagKey, test.context)
				assert.Equal(t, v, vT)
				assert.Equal(t, val.Reason, reason)
				assert.Equalf(t, val.Error, nil, "expected no errors, but got %v for flag key %s", val.Error, val.FlagKey)
			case string:
				v, _, reason, _, _ := evaluator.ResolveStringValue(context.TODO(), reqID, val.FlagKey, test.context)
				assert.Equal(t, v, vT)
				assert.Equal(t, val.Reason, reason)
				assert.Equalf(t, val.Error, nil, "expected no errors, but got %v for flag key %s", val.Error, val.FlagKey)
			case float64:
				v, _, reason, _, _ := evaluator.ResolveFloatValue(context.TODO(), reqID, val.FlagKey, test.context)
				assert.Equal(t, v, vT)
				assert.Equal(t, val.Reason, reason)
				assert.Equalf(t, val.Error, nil, "expected no errors, but got %v for flag key %s", val.Error, val.FlagKey)
			case interface{}:
				v, _, reason, _, _ := evaluator.ResolveObjectValue(context.TODO(), reqID, val.FlagKey, test.context)
				assert.Equal(t, v, vT)
				assert.Equal(t, val.Reason, reason)
				assert.Equalf(t, val.Error, nil, "expected no errors, but got %v for flag key %s", val.Error, val.FlagKey)
			}
		}
	}
}

func TestResolveBooleanValue(t *testing.T) {
	tests := []struct {
		flagKey   string
		context   map[string]interface{}
		val       bool
		reason    string
		errorCode string
	}{
		{StaticBoolFlag, nil, StaticBoolValue, model.StaticReason, ""},
		{DynamicBoolFlag, map[string]interface{}{ColorProp: ColorValue}, StaticBoolValue, model.TargetingMatchReason, ""},
		{StaticObjectFlag, nil, StaticBoolValue, model.ErrorReason, model.TypeMismatchErrorCode},
		{MissingFlag, nil, StaticBoolValue, model.ErrorReason, model.FlagNotFoundErrorCode},
		{DisabledFlag, nil, false, model.DisabledReason, ""},
	}
	const reqID = "default"
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
	if err != nil {
		t.Fatalf("expected no error")
	}

	for _, test := range tests {
		val, _, reason, _, err := evaluator.ResolveBooleanValue(context.TODO(), reqID, test.flagKey, test.context)
		if test.errorCode == "" {
			if assert.NoError(t, err) {
				assert.Equal(t, test.val, val)
				assert.Equal(t, test.reason, reason)
			}
		} else {
			assert.Equal(t, model.ErrorReason, reason)
			assert.EqualError(t, err, test.errorCode)
		}
	}
}

func BenchmarkResolveBooleanValue(b *testing.B) {
	tests := []struct {
		flagKey   string
		context   map[string]interface{}
		val       bool
		reason    string
		errorCode string
	}{
		{StaticBoolFlag, nil, StaticBoolValue, model.StaticReason, ""},
		{DynamicBoolFlag, map[string]interface{}{ColorProp: ColorValue}, StaticBoolValue, model.TargetingMatchReason, ""},
		{StaticObjectFlag, nil, StaticBoolValue, model.ErrorReason, model.TypeMismatchErrorCode},
		{MissingFlag, nil, StaticBoolValue, model.ErrorReason, model.FlagNotFoundErrorCode},
		{DisabledFlag, nil, false, model.DisabledReason, ""},
	}

	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
	if err != nil {
		b.Fatalf("expected no error")
	}
	reqID := "test"
	for _, test := range tests {
		b.Run(fmt.Sprintf("test %s", test.flagKey), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				val, _, reason, _, err := evaluator.ResolveBooleanValue(context.TODO(), reqID, test.flagKey, test.context)

				if test.errorCode == "" {
					if assert.NoError(b, err) {
						assert.Equal(b, test.val, val)
						assert.Equal(b, test.reason, reason)
					}
				} else {
					assert.Equal(b, model.ErrorReason, reason)
					assert.EqualError(b, err, test.errorCode)
				}
			}
		})
	}
}

func TestResolveStringValue(t *testing.T) {
	tests := []struct {
		flagKey   string
		context   map[string]interface{}
		val       string
		reason    string
		errorCode string
	}{
		{StaticStringFlag, nil, StaticStringValue, model.StaticReason, ""},
		{DynamicStringFlag, map[string]interface{}{ColorProp: ColorValue}, DynamicStringValue, model.TargetingMatchReason, ""},
		{StaticObjectFlag, nil, "", model.ErrorReason, model.TypeMismatchErrorCode},
		{MissingFlag, nil, "", model.ErrorReason, model.FlagNotFoundErrorCode},
		{DisabledFlag, nil, "", model.DisabledReason, ""},
	}
	const reqID = "default"
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
	if err != nil {
		t.Fatalf("expected no error")
	}

	for _, test := range tests {
		val, _, reason, _, err := evaluator.ResolveStringValue(context.TODO(), reqID, test.flagKey, test.context)

		if test.errorCode == "" {
			if assert.NoError(t, err) {
				assert.Equal(t, test.val, val)
				assert.Equal(t, test.reason, reason)
			}
		} else {
			assert.Equal(t, model.ErrorReason, reason)
			assert.EqualError(t, err, test.errorCode)
		}
	}
}

func BenchmarkResolveStringValue(b *testing.B) {
	tests := []struct {
		flagKey   string
		context   map[string]interface{}
		val       string
		reason    string
		errorCode string
	}{
		{StaticStringFlag, nil, StaticStringValue, model.StaticReason, ""},
		{DynamicStringFlag, map[string]interface{}{ColorProp: ColorValue}, DynamicStringValue, model.TargetingMatchReason, ""},
		{StaticObjectFlag, nil, "", model.ErrorReason, model.TypeMismatchErrorCode},
		{MissingFlag, nil, "", model.ErrorReason, model.FlagNotFoundErrorCode},
		{DisabledFlag, nil, "", model.DisabledReason, ""},
	}

	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
	if err != nil {
		b.Fatalf("expected no error")
	}
	reqID := "test"
	for _, test := range tests {
		b.Run(fmt.Sprintf("test %s", test.flagKey), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				val, _, reason, _, err := evaluator.ResolveStringValue(context.TODO(), reqID, test.flagKey, test.context)

				if test.errorCode == "" {
					if assert.NoError(b, err) {
						assert.Equal(b, test.val, val)
						assert.Equal(b, test.reason, reason)
					}
				} else {
					assert.Equal(b, model.ErrorReason, reason)
					assert.EqualError(b, err, test.errorCode)
				}
			}
		})
	}
}

func TestResolveFloatValue(t *testing.T) {
	tests := []struct {
		flagKey   string
		context   map[string]interface{}
		val       float64
		reason    string
		errorCode string
	}{
		{StaticFloatFlag, nil, StaticFloatValue, model.StaticReason, ""},
		{DynamicFloatFlag, map[string]interface{}{ColorProp: ColorValue}, DynamicFloatValue, model.TargetingMatchReason, ""},
		{StaticObjectFlag, nil, 13, model.ErrorReason, model.TypeMismatchErrorCode},
		{MissingFlag, nil, 13, model.ErrorReason, model.FlagNotFoundErrorCode},
		{DisabledFlag, nil, 0, model.DisabledReason, ""},
	}
	const reqID = "default"
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
	if err != nil {
		t.Fatalf("expected no error")
	}

	for _, test := range tests {
		val, _, reason, _, err := evaluator.ResolveFloatValue(context.TODO(), reqID, test.flagKey, test.context)

		if test.errorCode == "" {
			if assert.NoError(t, err) {
				assert.Equal(t, test.val, val)
				assert.Equal(t, test.reason, reason)
			}
		} else {
			assert.Equal(t, model.ErrorReason, reason)
			assert.EqualError(t, err, test.errorCode)
		}
	}
}

func BenchmarkResolveFloatValue(b *testing.B) {
	tests := []struct {
		flagKey   string
		context   map[string]interface{}
		val       float64
		reason    string
		errorCode string
	}{
		{StaticFloatFlag, nil, StaticFloatValue, model.StaticReason, ""},
		{DynamicFloatFlag, map[string]interface{}{ColorProp: ColorValue}, DynamicFloatValue, model.TargetingMatchReason, ""},
		{StaticObjectFlag, nil, 13, model.ErrorReason, model.TypeMismatchErrorCode},
		{MissingFlag, nil, 13, model.ErrorReason, model.FlagNotFoundErrorCode},
		{DisabledFlag, nil, 0, model.DisabledReason, ""},
	}

	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
	if err != nil {
		b.Fatalf("expected no error")
	}
	reqID := "test"
	for _, test := range tests {
		b.Run(fmt.Sprintf("test: %s", test.flagKey), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				val, _, reason, _, err := evaluator.ResolveFloatValue(context.TODO(), reqID, test.flagKey, test.context)

				if test.errorCode == "" {
					if assert.NoError(b, err) {
						assert.Equal(b, test.val, val)
						assert.Equal(b, test.reason, reason)
					}
				} else {
					assert.Equal(b, model.ErrorReason, reason)
					assert.EqualError(b, err, test.errorCode)
				}
			}
		})
	}
}

func TestResolveIntValue(t *testing.T) {
	tests := []struct {
		flagKey   string
		context   map[string]interface{}
		val       int64
		reason    string
		errorCode string
	}{
		{StaticIntFlag, nil, StaticIntValue, model.StaticReason, ""},
		{DynamicIntFlag, map[string]interface{}{ColorProp: ColorValue}, DynamicIntValue, model.TargetingMatchReason, ""},
		{StaticObjectFlag, nil, 13, model.ErrorReason, model.TypeMismatchErrorCode},
		{MissingFlag, nil, 13, model.ErrorReason, model.FlagNotFoundErrorCode},
		{DisabledFlag, nil, 0, model.DisabledReason, ""},
	}
	const reqID = "default"
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
	if err != nil {
		t.Fatalf("expected no error")
	}

	for _, test := range tests {
		val, _, reason, _, err := evaluator.ResolveIntValue(context.TODO(), reqID, test.flagKey, test.context)

		if test.errorCode == "" {
			if assert.NoError(t, err) {
				assert.Equal(t, test.val, val)
				assert.Equal(t, test.reason, reason)
			}
		} else {
			assert.Equal(t, model.ErrorReason, reason)
			assert.EqualError(t, err, test.errorCode)
		}
	}
}

func TestResolveNumericCoercion(t *testing.T) {
	const cfg = `{"flags":{
		"integral-float":{"state":"ENABLED","variants":{"v":10.0},"defaultVariant":"v"},
		"fractional":{"state":"ENABLED","variants":{"v":0.5},"defaultVariant":"v"},
		"max-safe":{"state":"ENABLED","variants":{"v":9007199254740991},"defaultVariant":"v"},
		"min-safe":{"state":"ENABLED","variants":{"v":-9007199254740991},"defaultVariant":"v"},
		"over-max":{"state":"ENABLED","variants":{"v":9007199254740992},"defaultVariant":"v"},
		"under-min":{"state":"ENABLED","variants":{"v":-9007199254740992},"defaultVariant":"v"},
		"over-int64":{"state":"ENABLED","variants":{"v":9223372036854775807},"defaultVariant":"v"},
		"under-int64":{"state":"ENABLED","variants":{"v":-1e19},"defaultVariant":"v"},
		"huge":{"state":"ENABLED","variants":{"v":1e300},"defaultVariant":"v"}
	}}`
	const mismatch = int64(-1)
	tests := []struct {
		flagKey     string
		intDefault  int64
		intStrict   int64
		floatStrict bool
	}{
		{"integral-float", 10, 10, true},
		{"fractional", mismatch, mismatch, true},
		{"max-safe", 9007199254740991, 9007199254740991, true},
		{"min-safe", -9007199254740991, -9007199254740991, true},
		{"over-max", 9007199254740992, mismatch, false},
		{"under-min", -9007199254740992, mismatch, false},
		// rounds to 2^63 when parsed, so overflows int64
		{"over-int64", mismatch, mismatch, false},
		{"under-int64", mismatch, mismatch, false},
		{"huge", mismatch, mismatch, false},
	}

	// TODO(#2101): drop the non-strict pass and intDefault
	for _, strict := range []bool{false, true} {
		var opts []flagdEvaluator.JSONEvaluatorOption
		if strict {
			opts = append(opts, flagdEvaluator.WithStrictNumericRange())
		}
		evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags(), opts...)
		if err := evaluator.SetState(sync.DataSync{FlagData: cfg, Source: "testSource"}); err != nil {
			t.Fatalf("expected no error: %v", err)
		}
		for _, test := range tests {
			t.Run(fmt.Sprintf("%s/strict=%v", test.flagKey, strict), func(t *testing.T) {
				want := test.intDefault
				if strict {
					want = test.intStrict
				}
				val, _, reason, _, err := evaluator.ResolveIntValue(context.TODO(), "req", test.flagKey, nil)
				if want == mismatch {
					assert.Equal(t, model.ErrorReason, reason)
					assert.EqualError(t, err, model.TypeMismatchErrorCode)
				} else {
					assert.NoError(t, err)
					assert.Equal(t, want, val)
				}

				_, _, reason, _, err = evaluator.ResolveFloatValue(context.TODO(), "req", test.flagKey, nil)
				if strict && !test.floatStrict {
					assert.Equal(t, model.ErrorReason, reason)
					assert.EqualError(t, err, model.TypeMismatchErrorCode)
				} else {
					assert.NoError(t, err)
				}
			})
		}
	}
}

func TestUnsafeNumericVariantWarning(t *testing.T) {
	const cfg = `{"flags":{
		"safe":{"state":"ENABLED","variants":{"v":9007199254740991},"defaultVariant":"v"},
		"unsafe":{"state":"ENABLED","variants":{"a":1,"b":9007199254740992},"defaultVariant":"a"}
	}}`
	core, logs := observer.New(zap.WarnLevel)
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(zap.New(core), false), store.NewFlags())
	if err := evaluator.SetState(sync.DataSync{FlagData: cfg, Source: "testSource"}); err != nil {
		t.Fatalf("expected no error: %v", err)
	}
	warnings := logs.FilterMessageSnippet("outside [-(2^53-1), 2^53-1]").All()
	if assert.Len(t, warnings, 1) {
		assert.Contains(t, warnings[0].Message, "variant 'b' of flag 'unsafe'")
	}
}

func BenchmarkResolveIntValue(b *testing.B) {
	tests := []struct {
		flagKey   string
		context   map[string]interface{}
		val       int64
		reason    string
		errorCode string
	}{
		{StaticIntFlag, nil, StaticIntValue, model.StaticReason, ""},
		{DynamicIntFlag, map[string]interface{}{ColorProp: ColorValue}, DynamicIntValue, model.TargetingMatchReason, ""},
		{StaticObjectFlag, nil, 13, model.ErrorReason, model.TypeMismatchErrorCode},
		{MissingFlag, nil, 13, model.ErrorReason, model.FlagNotFoundErrorCode},
		{DisabledFlag, nil, 0, model.DisabledReason, ""},
	}

	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
	if err != nil {
		b.Fatalf("expected no error")
	}
	reqID := "test"
	for _, test := range tests {
		b.Run(fmt.Sprintf("test %s", test.flagKey), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				val, _, reason, _, err := evaluator.ResolveIntValue(context.TODO(), reqID, test.flagKey, test.context)

				if test.errorCode == "" {
					if assert.NoError(b, err) {
						assert.Equal(b, test.val, val)
						assert.Equal(b, test.reason, reason)
					}
				} else {
					assert.Equal(b, model.ErrorReason, reason)
					assert.EqualError(b, err, test.errorCode)
				}
			}
		})
	}
}

func assertObjectResolveResult(
	t *testing.T,
	flagKey, expectedJSON, expectedReason, errorCode string,
	val map[string]any,
	reason string,
	err error,
) {
	t.Helper()
	if errorCode != "" {
		assert.Equal(t, model.ErrorReason, reason)
		assert.EqualError(t, err, errorCode)
		return
	}
	if !assert.NoError(t, err) {
		return
	}
	if flagKey == DisabledFlag {
		assert.Nil(t, val)
	} else {
		marshalled, marshalErr := json.Marshal(val)
		if assert.NoError(t, marshalErr) {
			assert.JSONEq(t, expectedJSON, string(marshalled))
		}
	}
	assert.Equal(t, expectedReason, reason)
}

func TestResolveObjectValue(t *testing.T) {
	tests := []struct {
		flagKey   string
		context   map[string]interface{}
		val       string
		reason    string
		errorCode string
	}{
		{StaticObjectFlag, nil, StaticObjectValue, model.StaticReason, ""},
		{DynamicObjectFlag, map[string]interface{}{ColorProp: ColorValue}, DynamicObjectValue, model.TargetingMatchReason, ""},
		{StaticBoolFlag, nil, "{}", model.ErrorReason, model.TypeMismatchErrorCode},
		{MissingFlag, nil, "{}", model.ErrorReason, model.FlagNotFoundErrorCode},
		{DisabledFlag, nil, "", model.DisabledReason, ""},
	}
	const reqID = "default"
	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
	if err != nil {
		t.Fatalf("expected no error")
	}

	for _, test := range tests {
		val, _, reason, _, err := evaluator.ResolveObjectValue(context.TODO(), reqID, test.flagKey, test.context)
		assertObjectResolveResult(t, test.flagKey, test.val, test.reason, test.errorCode, val, reason, err)
	}
}

func BenchmarkResolveObjectValue(b *testing.B) {
	tests := []struct {
		flagKey   string
		context   map[string]interface{}
		val       string
		reason    string
		errorCode string
	}{
		{StaticObjectFlag, nil, StaticObjectValue, model.StaticReason, ""},
		{DynamicObjectFlag, map[string]interface{}{ColorProp: ColorValue}, DynamicObjectValue, model.TargetingMatchReason, ""},
		{StaticBoolFlag, nil, "{}", model.ErrorReason, model.TypeMismatchErrorCode},
		{MissingFlag, nil, "{}", model.ErrorReason, model.FlagNotFoundErrorCode},
		{DisabledFlag, nil, "null", model.DisabledReason, ""},
	}

	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
	if err != nil {
		b.Fatalf("expected no error")
	}
	reqID := "test"
	for _, test := range tests {
		b.Run(fmt.Sprintf("test %s", test.flagKey), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				val, _, reason, _, err := evaluator.ResolveObjectValue(context.TODO(), reqID, test.flagKey, test.context)

				if test.errorCode == "" {
					if assert.NoError(b, err) {
						marshalled, err := json.Marshal(val)
						if assert.NoError(b, err) {
							assert.JSONEq(b, test.val, string(marshalled))
							assert.Equal(b, test.reason, reason)
						}
					}
				} else {
					assert.Equal(b, model.ErrorReason, reason)
					assert.EqualError(b, err, test.errorCode)
				}
			}
		})
	}
}

func TestResolveAsAnyValue(t *testing.T) {
	tests := []struct {
		flagKey   string
		context   map[string]interface{}
		val       string
		reason    string
		errorCode string
	}{
		// success
		{StaticBoolFlag, nil, "{}", model.StaticReason, ""},
		{StaticObjectFlag, nil, StaticObjectValue, model.StaticReason, ""},
		{DynamicObjectFlag, map[string]interface{}{ColorProp: ColorValue}, DynamicObjectValue, model.TargetingMatchReason, ""},
		// errors
		{MissingFlag, nil, "{}", model.ErrorReason, model.FlagNotFoundErrorCode},
		{DisabledFlag, nil, "{}", model.DisabledReason, ""},
	}

	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	err := evaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
	if err != nil {
		t.Fatalf("expected no error")
	}

	for _, test := range tests {
		t.Run(fmt.Sprintf("evaluating flag: %s", test.flagKey), func(t *testing.T) {
			anyResult := evaluator.ResolveAsAnyValue(context.TODO(), "", test.flagKey, test.context)

			if test.errorCode == "" {
				assert.NoError(t, anyResult.Error)
			} else {
				assert.Equal(t, model.ErrorReason, anyResult.Reason)
				assert.EqualError(t, anyResult.Error, test.errorCode)
			}
		})
	}
}

func TestResolve_DefaultVariant(t *testing.T) {
	tests := []struct {
		flags     string
		flagKey   string
		context   map[string]interface{}
		reason    string
		errorCode string
	}{
		{NullDefault, ValidFlag, nil, model.DefaultReason, ""},
		{UndefinedDefault, ValidFlag, nil, model.DefaultReason, ""},
		{NullDefaultWithTargetting, ValidFlag, nil, model.DefaultReason, ""},
		{UndefinedDefaultWithTargetting, ValidFlag, nil, model.DefaultReason, ""},
	}

	for _, test := range tests {
		t.Run("", func(t *testing.T) {
			evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
			err := evaluator.SetState(sync.DataSync{FlagData: test.flags, Source: "testSource"})

			if err != nil {
				t.Fatalf("expected no error")
			}

			anyResult := evaluator.ResolveAsAnyValue(context.TODO(), "", test.flagKey, test.context)

			assert.Equal(t, model.DefaultReason, anyResult.Reason)
			// for code defaults, there should be no error
			assert.NoError(t, anyResult.Error)
		})
	}
}

func TestSetState_DefaultVariantValidation(t *testing.T) {
	tests := map[string]struct {
		jsonFlags string
		valid     bool
	}{
		"is valid": {
			jsonFlags: `
				{
				  "flags": {
					"foo": {
					  "state": "ENABLED",
					  "variants": {
						"on": true,
						"off": false
					  },
					  "defaultVariant": "on"
					},
					"bar": {
					  "state": "ENABLED",
					  "variants": {
						"black": "#000000",
						"white": "#FFFFFF"
					  },
					  "defaultVariant": "black"
					}
				  }
			    }
			`,
			valid: true,
		},
		"is not valid": {
			jsonFlags: `
				{
				  "flags": {
					"foo": {
					  "state": "ENABLED",
					  "variants": {
						"black": "#000000",
						"white": "#FFFFFF"
					  },
					  "defaultVariant": "yellow"
					}
				  }
			    }
			`,
			valid: false,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			jsonEvaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())

			err := jsonEvaluator.SetState(sync.DataSync{FlagData: tt.jsonFlags, Source: "testSource"})

			if tt.valid && err != nil {
				t.Error(err)
			}
		})
	}
}

func TestState_Evaluator(t *testing.T) {
	tests := map[string]struct {
		inputState          string
		expectedOutputState map[string]model.Flag
		expectedError       bool
		expectedResync      bool
	}{
		"success": {
			inputState: `
				{
  					"flags": {
						"fibAlgo": {
						  "variants": {
							"recursive": "recursive",
							"memo": "memo",
							"loop": "loop",
							"binet": "binet"
						  },
						  "defaultVariant": "recursive",
						  "state": "ENABLED",
						  "metadata": {
						    "flagSetId": "flagSetId"
						  },
						  "targeting": {
							"if": [
							  {
								"$ref": "emailWithFaas"
							  }, "binet", null
							]
						  }
    					}
					},
					"$evaluators": {
						"emailWithFaas": {
							  "in": ["@faas.com", {
								"var": ["email"]
							  }]
						}
  					}
				}
			`,
			expectedOutputState: map[string]model.Flag{
				"fibAlgo": {
					Key: "fibAlgo",
					Variants: map[string]any{
						"recursive": "recursive",
						"memo":      "memo",
						"loop":      "loop",
						"binet":     "binet",
					},
					DefaultVariant: "recursive",
					State:          "ENABLED",
					Source:         "testSource",
					Targeting: json.RawMessage(`{
							"if": [
							  {
								"in": ["@faas.com", {
								"var": ["email"]
							  }]
							  }, "binet", null
							]
						  }`),
					Metadata: map[string]interface{}{
						"flagSetId": "flagSetId",
					},
					FlagSetId: "flagSetId",
				},
			},
		},
		"no-indentation": {
			inputState: `
				{
				"flags": {
				"fibAlgo": {
				"variants": {
				"recursive": "recursive",
				"memo": "memo",
				"loop": "loop",
				"binet": "binet"
				},
				"defaultVariant": "recursive",
				"state": "ENABLED",
				"metadata": {
				  "flagSetId": "flagSetId"
				},
				"targeting": {
				"if": [
				{
				"$ref": "emailWithFaas"
				}, "binet", null
				]
				}
				}
				},
				"$evaluators": {
				"emailWithFaas": {
				"in": ["@faas.com", {
				"var": ["email"]
				}]
				}
				}
				}
			`,
			expectedOutputState: map[string]model.Flag{
				"fibAlgo": {
					Key: "fibAlgo",
					Variants: map[string]any{
						"recursive": "recursive",
						"memo":      "memo",
						"loop":      "loop",
						"binet":     "binet",
					},
					DefaultVariant: "recursive",
					State:          "ENABLED",
					Source:         "testSource",
					Targeting: json.RawMessage(`{
							"if": [
							  {
								"in": ["@faas.com", {
								"var": ["email"]
							  }]
							  }, "binet", null
							]
						  }`),
					Metadata: map[string]interface{}{
						"flagSetId": "flagSetId",
					},
					FlagSetId: "flagSetId",
				},
			},
		},
		"string-valued evaluator": {
			// string-valued evaluators are valid; the string is substituted as-is (with quotes)
			inputState: `
				{
  					"flags": {
					"fibAlgo": {
					  "variants": {
						"recursive": "recursive",
						"memo": "memo",
						"loop": "loop",
						"binet": "binet"
					  },
					  "defaultVariant": "recursive",
					  "state": "ENABLED",
					  "metadata": {
					    "flagSetId": "flagSetId"
					  },
					  "targeting": {
						"if": [
						  {
							"$ref": "emailWithFaas"
						  }, "binet", null
						]
					  }
    				}
				},
				"$evaluators": {
					"emailWithFaas": "foo"
  				}
			}
		`,
			expectedOutputState: map[string]model.Flag{
				"fibAlgo": {
					Key: "fibAlgo",
					Variants: map[string]any{
						"recursive": "recursive",
						"memo":      "memo",
						"loop":      "loop",
						"binet":     "binet",
					},
					DefaultVariant: "recursive",
					State:          "ENABLED",
					Source:         "testSource",
					Targeting:      json.RawMessage(`{"if":["foo","binet",null]}`),
					Metadata: map[string]interface{}{
						"flagSetId": "flagSetId",
					},
					FlagSetId: "flagSetId",
				},
			},
		},
		"invalid targeting": {
			inputState: `
			{
					"flags": {
					"fibAlgo": {
						"variants": {
						"recursive": "recursive",
						"memo": "memo",
						"loop": "loop",
						"binet": "binet"
						},
						"defaultVariant": "recursive",
						"state": "ENABLED",
						"metadata": {
						  "flagSetId": "flagSetId"
						},
						"targeting": {
						"if": [
							{
							"in": ["@faas.com", {
							"var": ["email"]
							}]
							}, "binet", "null", "loop"
						]
						}
						},
					"isColorYellow": {
						"state": "ENABLED",
						"variants": {
							"on": true,
							"off": false
						},
						"defaultVariant": "off",
						"source":"testSource",
						"metadata": {
						  "flagSetId": "flagSetId"
						},
						"targeting": {
							"if": [
								{
									"==": [
										{
											"varr": ["color"]
										},
										"yellow"
									]
								},
								"on",
								"off",
								"none"
							]
						}
					}
				},
				"flagSources":null
			}
		`,
			expectedError: false,
			expectedOutputState: map[string]model.Flag{
				"fibAlgo": {
					Key: "fibAlgo",
					Variants: map[string]any{
						"recursive": "recursive",
						"memo":      "memo",
						"loop":      "loop",
						"binet":     "binet",
					},
					DefaultVariant: "recursive",
					State:          "ENABLED",
					Source:         "testSource",
					Targeting: json.RawMessage(`{
					  "if": [
						{
						  "in": [
							"@faas.com",
							{
							  "var": [
								"email"
							  ]
							}
						  ]
						},
						"binet",
						"null",
						"loop"
					  ]
					}`),
					Metadata: map[string]interface{}{
						"flagSetId": "flagSetId",
					},
					FlagSetId: "flagSetId",
				},
				"isColorYellow": {
					Key: "isColorYellow",
					Variants: map[string]any{
						"on":  true,
						"off": false,
					},
					DefaultVariant: "off",
					State:          "ENABLED",
					Source:         "testSource",
					Targeting: json.RawMessage(`{
							"if": [
								{
									"==": [
										{
											"varr": ["color"]
										},
										"yellow"
									]
								},
								"on",
								"off",
								"none"
							]
						}`),
					Metadata: map[string]interface{}{
						"flagSetId": "flagSetId",
					},
					FlagSetId: "flagSetId",
				},
			},
		},
		"empty evaluator": {
			inputState: `
				{
  					"flags": {
						"fibAlgo": {
						  "variants": {
							"recursive": "recursive",
							"memo": "memo",
							"loop": "loop",
							"binet": "binet"
						  },
						  "defaultVariant": "recursive",
						  "state": "ENABLED",
						  "targeting": {
							"if": [
							  {
								"$ref": "emailWithFaas"
							  }, "binet", null
							]
						  }
    					}
					},
					"$evaluators": {
						"emailWithFaas": ""
  					}
				}
			`,
			expectedError: true,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			flagStore := store.NewFlags()
			jsonEvaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), flagStore)

			err := jsonEvaluator.SetState(sync.DataSync{FlagData: tt.inputState, Source: "testSource"})
			if err != nil {
				if !tt.expectedError {
					t.Error(err)
				}
				return
			} else if tt.expectedError {
				t.Error("expected error, got nil")
				return
			}

			got, _, err := flagStore.GetAll(context.Background(), nil)
			if err != nil {
				t.Error(err)
			}

			require.Len(t, got, len(tt.expectedOutputState))

			for _, v := range got {
				expectedFlag, ok := tt.expectedOutputState[v.Key]
				require.True(t, ok, "unexpected flag in results: %s", v.Key)

				// json data can be formatted differently, hence we remove it from the object and compare separately
				gotTargeting, err := normalizeJSON(v.Targeting)
				require.NoError(t, err)
				expectedTargeting, err := normalizeJSON(expectedFlag.Targeting)
				require.NoError(t, err)
				assert.Equal(t, expectedTargeting, gotTargeting)

				// nil out targeting for struct comparison
				v.Targeting = nil
				expectedFlag.Targeting = nil

				assert.Equal(t, expectedFlag, v)
			}
		})
	}
}

func normalizeJSON(jsonData []byte) (interface{}, error) {
	var result interface{}
	if jsonData == nil {
		return nil, nil // Handle nil gracefully
	}
	err := json.Unmarshal(jsonData, &result)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal JSON: %w", err)
	}
	return result, nil
}

func TestFlagStateSafeForConcurrentReadWrites(t *testing.T) {
	tests := map[string]struct {
		flagResolution func(evaluator *flagdEvaluator.JSON) error
	}{
		"Add_ResolveAllValues": {
			flagResolution: func(evaluator *flagdEvaluator.JSON) error {
				_, _, err := evaluator.ResolveAllValues(context.TODO(), "", nil)
				if err != nil {
					return err
				}
				return nil
			},
		},
		"Update_ResolveAllValues": {
			flagResolution: func(evaluator *flagdEvaluator.JSON) error {
				_, _, err := evaluator.ResolveAllValues(context.TODO(), "", nil)
				if err != nil {
					return err
				}
				return nil
			},
		},
		"Delete_ResolveAllValues": {
			flagResolution: func(evaluator *flagdEvaluator.JSON) error {
				_, _, err := evaluator.ResolveAllValues(context.TODO(), "", nil)
				if err != nil {
					return err
				}
				return nil
			},
		},
		"Add_ResolveBooleanValue": {
			flagResolution: func(evaluator *flagdEvaluator.JSON) error {
				_, _, _, _, err := evaluator.ResolveBooleanValue(context.TODO(), "", StaticBoolFlag, nil)
				return err
			},
		},
		"Update_ResolveStringValue": {
			flagResolution: func(evaluator *flagdEvaluator.JSON) error {
				_, _, _, _, err := evaluator.ResolveStringValue(context.TODO(), "", StaticStringFlag, nil)
				return err
			},
		},
		"Delete_ResolveIntValue": {
			flagResolution: func(evaluator *flagdEvaluator.JSON) error {
				_, _, _, _, err := evaluator.ResolveIntValue(context.TODO(), "", StaticIntFlag, nil)
				return err
			},
		},
		"Add_ResolveFloatValue": {
			flagResolution: func(evaluator *flagdEvaluator.JSON) error {
				_, _, _, _, err := evaluator.ResolveFloatValue(context.TODO(), "", StaticFloatFlag, nil)
				return err
			},
		},
		"Update_ResolveObjectValue": {
			flagResolution: func(evaluator *flagdEvaluator.JSON) error {
				_, _, _, _, err := evaluator.ResolveObjectValue(context.TODO(), "", StaticObjectFlag, nil)
				return err
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			jsonEvaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())

			err := jsonEvaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
			if err != nil {
				t.Fatal(err)
			}

			errChan := make(chan error)

			timeoutDur := 25 * time.Millisecond

			go func() {
				defer func() {
					if r := recover(); r != nil {
						errChan <- fmt.Errorf("%v", r)
					}
				}()
				timeout := time.After(timeoutDur)

				for {
					select {
					case <-timeout:
						errChan <- nil
						return
					default:
						err := jsonEvaluator.SetState(sync.DataSync{FlagData: flagConfig, Source: "testSource"})
						if err != nil {
							errChan <- err
							return
						}
					}
				}
			}()

			go func() {
				defer func() {
					if r := recover(); r != nil {
						errChan <- fmt.Errorf("%v", r)
					}
				}()
				timeout := time.After(timeoutDur)

				for {
					select {
					case <-timeout:
						errChan <- nil
						return
					default:
						_ = tt.flagResolution(jsonEvaluator)
					}
				}
			}()

			for i := 0; i < 2; i++ {
				err := <-errChan
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestFlagdAmbientProperties(t *testing.T) {
	t.Run("flagKeyIsInTheContext", func(t *testing.T) {
		evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())

		err := evaluator.SetState(sync.DataSync{Source: "testSource", FlagData: `{
			"flags": {
				"welcome-banner": {
					"state": "ENABLED",
					"variants": {
						"true": true,
						"false": false
					},
					"defaultVariant": "false",
					"targeting": {
						"==": [ { "var": "$flagd.flagKey" }, "welcome-banner" ]
					}
				}
			}
		}`})
		if err != nil {
			t.Fatal(err)
		}

		value, variant, reason, _, err := evaluator.ResolveBooleanValue(context.Background(), "default", "welcome-banner", nil)
		if err != nil {
			t.Fatal(err)
		}

		if !value {
			t.Fatal("expected true, got false")
		}

		if variant != "true" {
			t.Fatal("expected true, got false")
		}

		if reason != model.TargetingMatchReason {
			t.Fatalf("expected %s, got %s", model.TargetingMatchReason, reason)
		}
	})

	t.Run("timestampIsInTheContext", func(t *testing.T) {
		evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())

		err := evaluator.SetState(sync.DataSync{Source: "testSource", FlagData: `{
			"flags": {
				"welcome-banner": {
					"state": "ENABLED",
					"variants": {
						"true": true,
						"false": false
					},
					"defaultVariant": "false",
					"targeting": {
						"<": [ 1696904426, { "var": "$flagd.timestamp" } ]
					}
				}
			}
		}`})
		if err != nil {
			t.Fatal(err)
		}

		value, variant, reason, _, err := evaluator.ResolveBooleanValue(context.Background(), "default", "welcome-banner", nil)
		if err != nil {
			t.Fatal(err)
		}

		if !value || variant != "true" || reason != model.TargetingMatchReason {
			t.Fatal("timestamp was not in the context")
		}
	})
}

func TestTargetingVariantBehavior(t *testing.T) {
	t.Run("missing variant error", func(t *testing.T) {
		evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())

		err := evaluator.SetState(sync.DataSync{Source: "testSource", FlagData: `{
			"flags": {
				"missing-variant": {
					"state": "ENABLED",
					"variants": {
						"foo": true,
						"bar": false
					},
					"defaultVariant": "foo",
					"targeting": {
						"if": [ true, "buz", "baz"]
					}
				}
			}
		}`})
		if err != nil {
			t.Fatal(err)
		}

		_, _, _, _, err = evaluator.ResolveBooleanValue(context.Background(), "default", "missing-variant", nil)
		if err == nil {
			t.Fatal("missing variant did not result in error")
		}
	})

	t.Run("null fallback", func(t *testing.T) {
		evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())

		err := evaluator.SetState(sync.DataSync{Source: "testSource", FlagData: `{
			"flags": {
				"null-fallback": {
					"state": "ENABLED",
					"variants": {
						"foo": true,
						"bar": false
					},
					"defaultVariant": "foo",
					"targeting": {
						"if": [ true, null, "baz"]
					}
				}
			}
		}`})
		if err != nil {
			t.Fatal(err)
		}

		value, variant, reason, _, err := evaluator.ResolveBooleanValue(context.Background(), "default", "null-fallback", nil)
		if err != nil {
			t.Fatal(err)
		}

		if !value || variant != "foo" || reason != model.DefaultReason {
			t.Fatal("did not fallback to defaultValue")
		}
	})

	t.Run("match booleans", func(t *testing.T) {
		evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())

		//nolint:dupword
		err := evaluator.SetState(sync.DataSync{Source: "testSource", FlagData: `{
			"flags": {
				"match-boolean": {
					"state": "ENABLED",
					"variants": {
						"false": 1,
						"true": 2
					},
					"defaultVariant": "false",
					"targeting": {
						"if": [ true, true, false]
					}
				}
			}
		}`})
		if err != nil {
			t.Fatal(err)
		}

		value, variant, reason, _, err := evaluator.ResolveIntValue(context.Background(), "default", "match-boolean", nil)
		if err != nil {
			t.Fatal(err)
		}

		if value != 2 || variant != "true" || reason != model.TargetingMatchReason {
			t.Fatal("did not map to stringified boolean")
		}
	})

	t.Run("match variant names with JSON-escaped characters", func(t *testing.T) {
		evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())

		err := evaluator.SetState(sync.DataSync{Source: "testSource", FlagData: `{
			"flags": {
				"special-variants": {
					"state": "ENABLED",
					"variants": {
						"off": "off",
						"R&D": "rd",
						"<beta>": "beta",
						"back\\slash": "backslash",
						"quote\"d": "quoted"
					},
					"defaultVariant": "off",
					"targeting": {
						"var": "variant"
					}
				}
			}
		}`})
		if err != nil {
			t.Fatal(err)
		}

		tests := map[string]string{
			"R&D":        "rd",
			"<beta>":     "beta",
			`back\slash`: "backslash",
			`quote"d`:    "quoted",
		}
		for wantVariant, wantValue := range tests {
			value, variant, reason, _, err := evaluator.ResolveStringValue(
				context.Background(), "default", "special-variants", map[string]any{"variant": wantVariant})
			if err != nil {
				t.Errorf("variant %q: unexpected error: %v", wantVariant, err)
				continue
			}
			if value != wantValue || variant != wantVariant || reason != model.TargetingMatchReason {
				t.Errorf("variant %q: got value %q, variant %q, reason %q", wantVariant, value, variant, reason)
			}
		}
	})
}

func TestResolveMixedVariantTypesConsistency(t *testing.T) {
	// Reproduces mixed-type variant config from issue #1481 where defaultVariant is bool
	// and a targeting branch evaluates to an int variant.
	const mixedFlagConfig = `{
		"flags": {
			"is-enabled": {
				"defaultVariant": "off",
				"state": "ENABLED",
				"targeting": {
					"if": [
						{ "<": [ { "%": [ { "var": "request_id" }, 1000 ] }, 100 ] },
						"on",
						"off"
					]
				},
				"variants": {
					"on": 1,
					"off": false
				}
			},
			"string-default-int-target": {
				"defaultVariant": "def",
				"state": "ENABLED",
				"targeting": { "if": [ true, "num", "def" ] },
				"variants": {
					"def": "hello",
					"num": 42
				}
			},
			"object-default-string-target": {
				"defaultVariant": "def",
				"state": "ENABLED",
				"targeting": { "if": [ true, "str", "def" ] },
				"variants": {
					"def": { "a": 1 },
					"str": "plain"
				}
			},
			"no-default-mixed": {
				"state": "ENABLED",
				"targeting": { "if": [ { "var": "use_str" }, "str", "num" ] },
				"variants": {
					"str": "hello",
					"num": 7
				}
			},
			"disabled-mixed": {
				"defaultVariant": "off",
				"state": "DISABLED",
				"variants": {
					"on": 1,
					"off": false
				}
			},
			"null-default-string-target": {
				"defaultVariant": "off",
				"state": "ENABLED",
				"targeting": { "if": [ true, "on", "off" ] },
				"variants": {
					"on": "hello",
					"off": null
				}
			},
			"null-targeting-mixed": {
				"defaultVariant": "off",
				"state": "ENABLED",
				"targeting": { "if": [ false, "on", null ] },
				"variants": {
					"on": 1,
					"off": false
				}
			},
			"numeric-int-default-float-target": {
				"defaultVariant": "whole",
				"state": "ENABLED",
				"targeting": { "if": [ true, "frac", "whole" ] },
				"variants": {
					"whole": 1,
					"frac": 1.5
				}
			}
		}
	}`

	evaluator := flagdEvaluator.NewJSON(logger.NewLogger(nil, false), store.NewFlags())
	require.NoError(t, evaluator.SetState(sync.DataSync{Source: "testSource", FlagData: mixedFlagConfig}))

	t.Run("ResolveIntValue rejects int variant when defaultVariant is bool", func(t *testing.T) {
		val, variant, reason, _, err := evaluator.ResolveIntValue(
			context.Background(), "req-1", "is-enabled", map[string]any{"request_id": 50},
		)
		assert.Zero(t, val)
		assert.Equal(t, "on", variant)
		assert.Equal(t, model.ErrorReason, reason)
		assert.EqualError(t, err, model.TypeMismatchErrorCode)
	})

	t.Run("ResolveFloatValue rejects numeric variant when defaultVariant is bool", func(t *testing.T) {
		val, variant, reason, _, err := evaluator.ResolveFloatValue(
			context.Background(), "req-2", "is-enabled", map[string]any{"request_id": 50},
		)
		assert.Zero(t, val)
		assert.Equal(t, "on", variant)
		assert.Equal(t, model.ErrorReason, reason)
		assert.EqualError(t, err, model.TypeMismatchErrorCode)
	})

	t.Run("ResolveBooleanValue rejects int variant when defaultVariant is bool", func(t *testing.T) {
		val, variant, reason, _, err := evaluator.ResolveBooleanValue(
			context.Background(), "req-3", "is-enabled", map[string]any{"request_id": 50},
		)
		assert.False(t, val)
		assert.Equal(t, "on", variant)
		assert.Equal(t, model.ErrorReason, reason)
		assert.EqualError(t, err, model.TypeMismatchErrorCode)
	})

	t.Run("ResolveBooleanValue succeeds when targeting selects bool defaultVariant", func(t *testing.T) {
		val, variant, reason, _, err := evaluator.ResolveBooleanValue(
			context.Background(), "req-4", "is-enabled", map[string]any{"request_id": 500},
		)
		assert.NoError(t, err)
		assert.False(t, val)
		assert.Equal(t, "off", variant)
		assert.Equal(t, model.TargetingMatchReason, reason)
	})

	t.Run("ResolveAsAnyValue succeeds on mixed-type flag with non-null defaultVariant", func(t *testing.T) {
		res := evaluator.ResolveAsAnyValue(
			context.Background(), "req-4b", "is-enabled", map[string]any{"request_id": 50},
		)
		assert.NoError(t, res.Error)
		assert.Equal(t, float64(1), res.Value)
		assert.Equal(t, "on", res.Variant)
		assert.Equal(t, model.TargetingMatchReason, res.Reason)
	})

	t.Run("ResolveAllValues matches Resolve<T> across mixed-type flags", func(t *testing.T) {
		vals, _, err := evaluator.ResolveAllValues(
			context.Background(), "req-5", map[string]any{"request_id": 50, "use_str": true},
		)
		require.NoError(t, err)
		byKey := map[string]flagdEvaluator.AnyValue{}
		for _, v := range vals {
			byKey[v.FlagKey] = v
		}

		require.Contains(t, byKey, "is-enabled")
		assert.Equal(t, false, byKey["is-enabled"].Value)
		assert.Equal(t, "on", byKey["is-enabled"].Variant)
		assert.Equal(t, model.ErrorReason, byKey["is-enabled"].Reason)
		assert.EqualError(t, byKey["is-enabled"].Error, model.TypeMismatchErrorCode)

		require.Contains(t, byKey, "string-default-int-target")
		assert.Equal(t, "", byKey["string-default-int-target"].Value)
		assert.Equal(t, "num", byKey["string-default-int-target"].Variant)
		assert.Equal(t, model.ErrorReason, byKey["string-default-int-target"].Reason)
		assert.EqualError(t, byKey["string-default-int-target"].Error, model.TypeMismatchErrorCode)

		require.Contains(t, byKey, "object-default-string-target")
		assert.Nil(t, byKey["object-default-string-target"].Value)
		assert.Equal(t, "str", byKey["object-default-string-target"].Variant)
		assert.Equal(t, model.ErrorReason, byKey["object-default-string-target"].Reason)
		assert.EqualError(t, byKey["object-default-string-target"].Error, model.TypeMismatchErrorCode)

		require.Contains(t, byKey, "null-default-string-target")
		assert.Nil(t, byKey["null-default-string-target"].Value)
		assert.Equal(t, "on", byKey["null-default-string-target"].Variant)
		assert.Equal(t, model.ErrorReason, byKey["null-default-string-target"].Reason)
		assert.EqualError(t, byKey["null-default-string-target"].Error, model.TypeMismatchErrorCode)

		require.Contains(t, byKey, "no-default-mixed")
		assert.NoError(t, byKey["no-default-mixed"].Error)
		assert.Equal(t, "hello", byKey["no-default-mixed"].Value)
		assert.Equal(t, "str", byKey["no-default-mixed"].Variant)
		assert.Equal(t, model.TargetingMatchReason, byKey["no-default-mixed"].Reason)

		require.Contains(t, byKey, "disabled-mixed")
		assert.NoError(t, byKey["disabled-mixed"].Error)
		assert.Equal(t, model.DisabledReason, byKey["disabled-mixed"].Reason)
	})

	t.Run("ResolveIntValue rejects int variant when defaultVariant is string", func(t *testing.T) {
		val, variant, reason, _, err := evaluator.ResolveIntValue(
			context.Background(), "req-6", "string-default-int-target", nil,
		)
		assert.Zero(t, val)
		assert.Equal(t, "num", variant)
		assert.Equal(t, model.ErrorReason, reason)
		assert.EqualError(t, err, model.TypeMismatchErrorCode)
	})

	t.Run("ResolveStringValue rejects string variant when defaultVariant is object", func(t *testing.T) {
		val, variant, reason, _, err := evaluator.ResolveStringValue(
			context.Background(), "req-7", "object-default-string-target", nil,
		)
		assert.Empty(t, val)
		assert.Equal(t, "str", variant)
		assert.Equal(t, model.ErrorReason, reason)
		assert.EqualError(t, err, model.TypeMismatchErrorCode)
	})

	t.Run("ResolveObjectValue rejects string variant when defaultVariant is object", func(t *testing.T) {
		val, variant, reason, _, err := evaluator.ResolveObjectValue(
			context.Background(), "req-8", "object-default-string-target", nil,
		)
		assert.Nil(t, val)
		assert.Equal(t, "str", variant)
		assert.Equal(t, model.ErrorReason, reason)
		assert.EqualError(t, err, model.TypeMismatchErrorCode)
	})

	t.Run("omitted defaultVariant still resolves matching evaluated variant type", func(t *testing.T) {
		val, variant, reason, _, err := evaluator.ResolveStringValue(
			context.Background(), "req-9", "no-default-mixed", map[string]any{"use_str": true},
		)
		assert.NoError(t, err)
		assert.Equal(t, "hello", val)
		assert.Equal(t, "str", variant)
		assert.Equal(t, model.TargetingMatchReason, reason)
	})

	t.Run("disabled flag returns DISABLED without type mismatch", func(t *testing.T) {
		val, variant, reason, _, err := evaluator.ResolveIntValue(
			context.Background(), "req-10", "disabled-mixed", nil,
		)
		assert.NoError(t, err)
		assert.Zero(t, val)
		assert.Empty(t, variant)
		assert.Equal(t, model.DisabledReason, reason)
	})

	t.Run("null defaultVariant triggers TYPE_MISMATCH for typed and any resolution", func(t *testing.T) {
		val, variant, reason, _, err := evaluator.ResolveStringValue(
			context.Background(), "req-11", "null-default-string-target", nil,
		)
		assert.Empty(t, val)
		assert.Equal(t, "on", variant)
		assert.Equal(t, model.ErrorReason, reason)
		assert.EqualError(t, err, model.TypeMismatchErrorCode)

		anyRes := evaluator.ResolveAsAnyValue(
			context.Background(), "req-11b", "null-default-string-target", nil,
		)
		assert.Nil(t, anyRes.Value)
		assert.Equal(t, "on", anyRes.Variant)
		assert.Equal(t, model.ErrorReason, anyRes.Reason)
		assert.EqualError(t, anyRes.Error, model.TypeMismatchErrorCode)
	})

	t.Run("targeting returning null falls back to defaultVariant with type check", func(t *testing.T) {
		val, variant, reason, _, err := evaluator.ResolveBooleanValue(
			context.Background(), "req-12", "null-targeting-mixed", nil,
		)
		assert.NoError(t, err)
		assert.False(t, val)
		assert.Equal(t, "off", variant)
		assert.Equal(t, model.DefaultReason, reason)

		intVal, intVariant, intReason, _, intErr := evaluator.ResolveIntValue(
			context.Background(), "req-12b", "null-targeting-mixed", nil,
		)
		assert.Zero(t, intVal)
		assert.Equal(t, "off", intVariant)
		assert.Equal(t, model.ErrorReason, intReason)
		assert.EqualError(t, intErr, model.TypeMismatchErrorCode)
	})

	t.Run("mixed int and float variants allow float resolution and reject non-int in ResolveIntValue", func(t *testing.T) {
		fVal, fVariant, fReason, _, fErr := evaluator.ResolveFloatValue(
			context.Background(), "req-13", "numeric-int-default-float-target", nil,
		)
		assert.NoError(t, fErr)
		assert.Equal(t, 1.5, fVal)
		assert.Equal(t, "frac", fVariant)
		assert.Equal(t, model.TargetingMatchReason, fReason)

		iVal, iVariant, iReason, _, iErr := evaluator.ResolveIntValue(
			context.Background(), "req-13b", "numeric-int-default-float-target", nil,
		)
		assert.Zero(t, iVal)
		assert.Equal(t, "frac", iVariant)
		assert.Equal(t, model.ErrorReason, iReason)
		assert.EqualError(t, iErr, model.TypeMismatchErrorCode)
	})
}
