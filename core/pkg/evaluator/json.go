package evaluator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/diegoholiveira/jsonlogic/v3"
	schema "github.com/open-feature/flagd-schemas/json"
	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/model"
	"github.com/open-feature/flagd/core/pkg/store"
	"github.com/open-feature/flagd/core/pkg/sync"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"golang.org/x/exp/maps"
)

const (
	SelectorMetadataKey = "scope"
	flagdPropertiesKey  = "$flagd"
	// targetingKeyKey is used to extract the targetingKey to bucket on in fractional
	// evaluation if the user did not supply the optional bucketing property.
	targetingKeyKey         = "targetingKey"
	Disabled                = "DISABLED"
	ProtoVersionKey         = "__flagd.protoVersion__" // used to mark if the request is coming from an older proto source, which has different fallback behavior
	jsonEvaluatorTracerName = "jsonEvaluator"
	maxExpandedConfigSize   = 4 * 1024 * 1024 // defaulted to 4 MB, same as the default MaxMsgSize for gRPC
)

func addSchemaResource(compiler *jsonschema.Compiler, url string, schemaData string) error {
	unmarshalJSON, err := jsonschema.UnmarshalJSON(strings.NewReader(schemaData))
	if err != nil {
		return err
	}
	if err := compiler.AddResource(url, unmarshalJSON); err != nil {
		return err
	}
	return nil
}

type constraints interface {
	bool | string | map[string]any | float64 | interface{}
}

type JSONEvaluatorOption func(je *JSON)

type flagdProperties struct {
	FlagKey   string `json:"flagKey"`
	Timestamp int64  `json:"timestamp"`
}

type variantEvaluator func(context.Context, string, string, map[string]any) (
	variant string, variants map[string]interface{}, reason string, metadata map[string]interface{}, error error)

// Deprecated - this will be remove in the next release
func WithEvaluator(name string, evalFunc func(interface{}, interface{}) interface{}) JSONEvaluatorOption {
	return func(_ *JSON) {
		jsonlogic.AddOperator(name, evalFunc)
	}
}

// WithStrictNumericRange rejects numeric variants outside [-(2^53-1), 2^53-1] with TYPE_MISMATCH.
// Temporary: this will become the default behavior, after which the option will be removed.
// TODO(#2101): remove
func WithStrictNumericRange() JSONEvaluatorOption {
	return func(je *JSON) {
		je.strictNumericRange = true
	}
}

// WithTracerProvider configures the evaluator (and its resolver) to create spans using the given TracerProvider
// instead of the global one.
func WithTracerProvider(tp trace.TracerProvider) JSONEvaluatorOption {
	return func(je *JSON) {
		tracer := tp.Tracer(jsonEvaluatorTracerName)
		je.jsonEvalTracer = tracer
		je.tracer = tracer
	}
}

// JSON evaluator
type JSON struct {
	store          store.IStore
	Logger         *logger.Logger
	jsonEvalTracer trace.Tracer
	jsonSchema     *jsonschema.Schema
	Resolver
}

func NewJSON(logger *logger.Logger, s store.IStore, opts ...JSONEvaluatorOption) *JSON {
	logger = logger.WithFields(
		zap.String("component", "evaluator"),
		zap.String("evaluator", "json"),
	)
	tracer := otel.Tracer(jsonEvaluatorTracerName)

	// Create a new JSON Schema compiler
	compiler := jsonschema.NewCompiler()

	if err := addSchemaResource(compiler, "https://flagd.dev/schema/v0/flagd.json", schema.FlagdSchema); err != nil {
		logger.Warn("Failed to add schema resource", zap.Error(err))
	}
	if err := addSchemaResource(compiler, "https://flagd.dev/schema/v0/flags.json", schema.FlagSchema); err != nil {
		logger.Warn("Failed to add schema resource", zap.Error(err))
	}
	if err := addSchemaResource(compiler, "https://flagd.dev/schema/v0/targeting.json", schema.TargetingSchema); err != nil {
		logger.Warn("Failed to add schema resource", zap.Error(err))
	}

	jsonSchema, err := compiler.Compile("https://flagd.dev/schema/v0/flagd.json")
	if err != nil {
		logger.Fatal("Failed to compile schema", zap.Error(err))
	}
	ev := JSON{
		store:          s,
		Logger:         logger,
		jsonEvalTracer: tracer,
		jsonSchema:     jsonSchema,
		Resolver:       NewResolver(s, logger, tracer),
	}

	for _, o := range opts {
		o(&ev)
	}

	return &ev
}

func (je *JSON) SetState(payload sync.DataSync) error {
	_, span := je.jsonEvalTracer.Start(
		context.Background(),
		"flagSync",
		trace.WithAttributes(attribute.String("feature_flag.source", payload.Source)))
	defer span.End()

	var definition Definition

	err := je.configToFlagDefinition(payload.FlagData, &definition)
	if err != nil {
		span.SetStatus(codes.Error, "flagSync error")
		span.RecordError(err)
		return err
	}

	je.store.Update(payload.Source, definition.Flags, definition.Metadata, payload.IncrementalUpdates)

	return nil
}

// Resolver implementation for flagd flags. This resolver should be kept reusable, hence must interact with interfaces.
type Resolver struct {
	store              store.IStore
	Logger             *logger.Logger
	tracer             trace.Tracer
	strictNumericRange bool // TODO(#2101): remove
}

func NewResolver(store store.IStore, logger *logger.Logger, jsonEvalTracer trace.Tracer) Resolver {
	// register supported json logic custom operator implementations
	jsonlogic.AddOperator(FractionEvaluationName, NewFractional(logger).Evaluate)
	jsonlogic.AddOperator(StartsWithEvaluationName, NewStringComparisonEvaluator(logger).StartsWithEvaluation)
	jsonlogic.AddOperator(EndsWithEvaluationName, NewStringComparisonEvaluator(logger).EndsWithEvaluation)
	jsonlogic.AddOperator(SemVerEvaluationName, NewSemVerComparison(logger).SemVerEvaluation)
	jsonlogic.AddOperator(ResolveEvaluationName, NewResolveEvaluator(logger).Evaluate)

	return Resolver{store: store, Logger: logger, tracer: jsonEvalTracer}
}

func (je *Resolver) ResolveAllValues(ctx context.Context, reqID string, context map[string]any) ([]AnyValue,
	model.Metadata, error,
) {
	_, span := je.tracer.Start(ctx, "resolveAll")
	defer span.End()

	var selector store.Selector
	s := ctx.Value(store.SelectorContextKey{})
	if s != nil {
		selector = s.(store.Selector)
	}
	allFlags, flagSetMetadata, err := je.store.GetAll(ctx, &selector)
	if err != nil {
		return nil, flagSetMetadata, fmt.Errorf("error retreiving flags from the store: %w", err)
	}

	values := []AnyValue{}
	var value interface{}
	var variant string
	var reason string
	var metadata map[string]interface{}

	for _, flag := range allFlags {
		defaultValue := flag.Variants[flag.DefaultVariant]
		switch defaultValue.(type) {
		case bool:
			value, variant, reason, metadata, err = resolve[bool](ctx, reqID, flag.Key, context, je.evaluateVariant)
		case string:
			value, variant, reason, metadata, err = resolve[string](ctx, reqID, flag.Key, context, je.evaluateVariant)
		case float64:
			value, variant, reason, metadata, err = resolve[float64](ctx, reqID, flag.Key, context, je.evaluateVariant)
		case map[string]any:
			value, variant, reason, metadata, err = resolve[map[string]any](ctx, reqID, flag.Key, context, je.evaluateVariant)
		default:
			if ctx.Value(ProtoVersionKey) == nil {
				value, variant, reason, metadata, err = resolve[interface{}](ctx, reqID, flag.Key, context, je.evaluateVariant)
			} else {
				// old proto version behavior
				continue
			}
		}
		if err != nil {
			je.Logger.ErrorWithID(reqID, fmt.Sprintf("bulk evaluation: key: %s returned error: %s", flag.Key, err.Error()))
		}
		values = append(values, NewAnyValue(value, variant, reason, flag.Key, metadata, err))
	}

	return values, flagSetMetadata, nil
}

func (je *Resolver) ResolveBooleanValue(
	ctx context.Context, reqID string, flagKey string, context map[string]any) (
	value bool,
	variant string,
	reason string,
	metadata map[string]interface{},
	err error,
) {
	_, span := je.tracer.Start(ctx, "resolveBoolean")
	defer span.End()

	je.Logger.DebugWithID(reqID, fmt.Sprintf("evaluating boolean flag: %s", flagKey))
	return resolve[bool](ctx, reqID, flagKey, context, je.evaluateVariant)
}

func (je *Resolver) ResolveStringValue(
	ctx context.Context, reqID string, flagKey string, context map[string]any) (
	value string,
	variant string,
	reason string,
	metadata map[string]interface{},
	err error,
) {
	_, span := je.tracer.Start(ctx, "resolveString")
	defer span.End()

	je.Logger.DebugWithID(reqID, fmt.Sprintf("evaluating string flag: %s", flagKey))
	return resolve[string](ctx, reqID, flagKey, context, je.evaluateVariant)
}

func (je *Resolver) ResolveFloatValue(
	ctx context.Context, reqID string, flagKey string, context map[string]any) (
	value float64,
	variant string,
	reason string,
	metadata map[string]interface{},
	err error,
) {
	_, span := je.tracer.Start(ctx, "resolveFloat")
	defer span.End()

	je.Logger.DebugWithID(reqID, fmt.Sprintf("evaluating float flag: %s", flagKey))
	value, variant, reason, metadata, err = resolve[float64](ctx, reqID, flagKey, context, je.evaluateVariant)
	if err != nil {
		return
	}

	// TODO(#2101): remove this block
	if !je.strictNumericRange {
		return
	}

	if !isSafeRange(value) {
		return 0, variant, model.ErrorReason, metadata, errors.New(model.TypeMismatchErrorCode)
	}
	return
}

func (je *Resolver) ResolveIntValue(ctx context.Context, reqID string, flagKey string, context map[string]any) (
	value int64,
	variant string,
	reason string,
	metadata map[string]interface{},
	err error,
) {
	_, span := je.tracer.Start(ctx, "resolveInt")
	defer span.End()

	je.Logger.DebugWithID(reqID, fmt.Sprintf("evaluating int flag: %s", flagKey))
	var val float64
	val, variant, reason, metadata, err = resolve[float64](ctx, reqID, flagKey, context, je.evaluateVariant)
	if err != nil {
		return
	}

	// TODO(#2101): remove this block
	if !je.strictNumericRange {
		if !isInt64(val) {
			return 0, variant, model.ErrorReason, metadata, errors.New(model.TypeMismatchErrorCode)
		}
		value = int64(val)
		return
	}

	if !isInteger(val) || !isSafeRange(val) {
		return 0, variant, model.ErrorReason, metadata, errors.New(model.TypeMismatchErrorCode)
	}
	value = int64(val)
	return
}

// maxSafeInteger is 2^53-1, the largest integer exactly representable as a float64
const maxSafeInteger = 1<<53 - 1

// reports whether f has no fractional part
func isInteger(f float64) bool {
	return f == math.Trunc(f)
}

// TODO(#2101): remove
// reports whether f has no fractional part and fits in an int64
func isInt64(f float64) bool {
	// 2^63 is exact as a float64; MaxInt64 is not
	return isInteger(f) && f >= math.MinInt64 && f < 1<<63
}

// reports whether f is within [-(2^53-1), 2^53-1]
func isSafeRange(f float64) bool {
	return math.Abs(f) <= maxSafeInteger
}

func (je *Resolver) ResolveObjectValue(
	ctx context.Context, reqID string, flagKey string, context map[string]any) (
	value map[string]any,
	variant string,
	reason string,
	metadata map[string]interface{},
	err error,
) {
	_, span := je.tracer.Start(ctx, "resolveObject")
	defer span.End()

	je.Logger.DebugWithID(reqID, fmt.Sprintf("evaluating object flag: %s", flagKey))
	return resolve[map[string]any](ctx, reqID, flagKey, context, je.evaluateVariant)
}

func (je *Resolver) ResolveAsAnyValue(
	ctx context.Context,
	reqID string,
	flagKey string,
	context map[string]any,
) AnyValue {
	_, span := je.tracer.Start(ctx, "resolveAnyValue")
	defer span.End()

	je.Logger.DebugWithID(reqID, fmt.Sprintf("evaluating flag `%s` as a generic flag", flagKey))
	value, variant, reason, meta, err := resolve[interface{}](ctx, reqID, flagKey, context, je.evaluateVariant)
	return NewAnyValue(value, variant, reason, flagKey, meta, err)
}

// resolve is a helper for generic flag resolving
func resolve[T constraints](ctx context.Context, reqID string, key string, context map[string]any,
	variantEval variantEvaluator) (value T, variant string, reason string, metadata map[string]interface{}, err error,
) {
	variant, variants, reason, metadata, err := variantEval(ctx, reqID, key, context)
	if err != nil {
		return value, variant, reason, metadata, err
	}

	// no variant means no value (code default); reasons only affect telemetry and side effects such as caching
	if variant == "" {
		var zero T
		return zero, "", reason, metadata, nil
	}

	var ok bool
	value, ok = variants[variant].(T)
	if !ok {
		return value, variant, model.ErrorReason, metadata, errors.New(model.TypeMismatchErrorCode)
	}

	return value, variant, reason, metadata, nil
}

// nolint: funlen
func (je *Resolver) evaluateVariant(ctx context.Context, reqID string, flagKey string, evalCtx map[string]any) (
	variant string, variants map[string]interface{}, reason string, metadata map[string]interface{}, err error,
) {
	var selector store.Selector
	s := ctx.Value(store.SelectorContextKey{})
	if s != nil {
		selector = s.(store.Selector)
	}
	flag, metadata, err := je.store.Get(ctx, flagKey, &selector)
	if err != nil {
		// flag not found
		je.Logger.DebugWithID(reqID, fmt.Sprintf("requested flag could not be found: %s", flagKey))
		return "", map[string]interface{}{}, model.ErrorReason, metadata, errors.New(model.FlagNotFoundErrorCode)
	}

	for key, value := range flag.Metadata {
		// If value is not nil or empty, copy to metadata
		if value != nil {
			metadata[key] = value
		}
	}

	if flag.State == Disabled {
		je.Logger.DebugWithID(reqID, fmt.Sprintf("requested flag is disabled: %s", flagKey))
		return "", nil, model.DisabledReason, metadata, nil
	}

	// get the targeting logic, if any
	targeting := flag.Targeting

	if targeting != nil && string(targeting) != "{}" {
		targetingBytes, err := targeting.MarshalJSON()
		if err != nil {
			je.Logger.ErrorWithID(reqID, fmt.Sprintf("Error parsing rules for flag: %s, %s", flagKey, err))
			return "", flag.Variants, model.ErrorReason, metadata, errors.New(model.ParseErrorCode)
		}

		evalCtx = setFlagdProperties(je.Logger, evalCtx, flagdProperties{
			FlagKey:   flagKey,
			Timestamp: time.Now().Unix(),
		})

		b, err := json.Marshal(evalCtx)
		if err != nil {
			je.Logger.ErrorWithID(reqID, fmt.Sprintf("error parsing context for flag: %s, %s, %v", flagKey, err, evalCtx))

			return "", flag.Variants, model.ErrorReason, metadata, errors.New(model.ErrorReason)
		}

		// evaluate JsonLogic rules to determine the variant
		output, err := applyTargeting(targetingBytes, b)
		if err != nil {
			je.Logger.ErrorWithID(reqID, fmt.Sprintf("error applying targeting rules: %s", err))
			return "", flag.Variants, model.ErrorReason, metadata, errors.New(model.ParseErrorCode)
		}

		// the rule ended in resolve
		if resolved, ok := output.(*resolveResult); ok {
			variant, reason, metadata, err := je.applyResolveResult(ctx, reqID, flagKey, flag, metadata, resolved)
			return variant, flag.Variants, reason, metadata, err
		}

		if name, ok := output.(string); ok {
			// a string result is the variant name
			variant = name
		} else {
			result, err := json.Marshal(output)
			if err != nil {
				je.Logger.ErrorWithID(reqID, fmt.Sprintf("error applying targeting rules: %s", err))
				return "", flag.Variants, model.ErrorReason, metadata, errors.New(model.ParseErrorCode)
			}

			trimmed := strings.TrimSpace(string(result))

			if trimmed == "null" {
				variant, reason, err := nullResult(ctx, flag)
				return variant, flag.Variants, reason, metadata, err
			}

			// strip whitespace and quotes from other results, such as booleans
			variant = strings.ReplaceAll(trimmed, "\"", "")
		}

		// if this is a valid variant, return it
		if _, ok := flag.Variants[variant]; ok {
			return variant, flag.Variants, model.TargetingMatchReason, metadata, nil
		}
		je.Logger.ErrorWithID(reqID,
			fmt.Sprintf("invalid or missing variant: %s for flagKey: %s, variant is not valid", variant, flagKey))
		return "", flag.Variants, model.ErrorReason, metadata, errors.New(model.GeneralErrorCode)
	}

	if flag.DefaultVariant == "" {
		if ctx.Value(ProtoVersionKey) != nil {
			// old proto version behavior
			return "", flag.Variants, model.ErrorReason, metadata, errors.New(model.FlagNotFoundErrorCode)
		}
		return "", flag.Variants, model.DefaultReason, metadata, nil
	}

	return flag.DefaultVariant, flag.Variants, model.StaticReason, metadata, nil
}

// nullResult is the outcome of a null targeting result: defaultVariant, or no variant if there is none
func nullResult(ctx context.Context, flag model.Flag) (variant, reason string, err error) {
	if flag.DefaultVariant == "" {
		if ctx.Value(ProtoVersionKey) != nil {
			// old proto version behavior
			return "", model.ErrorReason, errors.New(model.FlagNotFoundErrorCode)
		}
		return "", model.DefaultReason, nil
	}
	return flag.DefaultVariant, model.DefaultReason, nil
}

// applyTargeting is jsonlogic.Apply without the final encode, so operators can return Go values
func applyTargeting(rule, data []byte) (any, error) {
	var parsedRule, parsedData any
	if err := json.Unmarshal(rule, &parsedRule); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &parsedData); err != nil {
		return nil, err
	}
	return jsonlogic.ApplyInterface(parsedRule, parsedData)
}

func setFlagdProperties(
	log *logger.Logger,
	context map[string]any,
	properties flagdProperties,
) map[string]any {
	if context == nil {
		context = map[string]any{}
	}

	newContext := maps.Clone(context) //nolint:govet // linter can't inline generics

	if _, ok := newContext[flagdPropertiesKey]; ok {
		log.Debug("overwriting $flagd properties in the context")
	}

	newContext[flagdPropertiesKey] = properties

	return newContext
}

func getFlagdProperties(context map[string]any) (flagdProperties, bool) {
	properties, ok := context[flagdPropertiesKey]
	if !ok {
		return flagdProperties{}, false
	}

	b, err := json.Marshal(properties)
	if err != nil {
		return flagdProperties{}, false
	}

	var p flagdProperties
	if err := json.Unmarshal(b, &p); err != nil {
		return flagdProperties{}, false
	}

	return p, true
}

// configToFlagDefinition convert string configurations to flags and store them to pointer newFlags
func (je *JSON) configToFlagDefinition(config string, definition *Definition) error {
	// json schema validation
	inst, err := jsonschema.UnmarshalJSON(strings.NewReader(config))
	if err != nil {
		return fmt.Errorf("failed to unmarshal JSON string: %v", err)
	}
	if err := je.jsonSchema.Validate(inst); err != nil {
		je.Logger.Warn(fmt.Sprintf(
			"flag definition does not conform to the schema; validation errors: %s", err),
		)
	}

	type JsonRawDef struct {
		Flags    json.RawMessage        `json:"flags"`
		Metadata map[string]interface{} `json:"metadata"`
	}

	// Transpose evaluators and unmarshal directly into JsonDef
	transposedConfig, err := transposeEvaluators(config)
	if err != nil {
		return fmt.Errorf("transposing evaluators: %w", err)
	}

	var rawDef JsonRawDef
	err = json.Unmarshal([]byte(transposedConfig), &rawDef)
	if err != nil {
		return fmt.Errorf("unmarshalling provided configurations: %w", err)
	}
	definition.Metadata = rawDef.Metadata
	definition.Flags = []model.Flag{}

	// Check if flags is an array or object
	trimmed := strings.TrimSpace(string(rawDef.Flags))
	if strings.HasPrefix(trimmed, "[") {
		// It's an array
		var flags []model.Flag
		if err := json.Unmarshal(rawDef.Flags, &flags); err != nil {
			return fmt.Errorf("unmarshalling flags array: %w", err)
		}
		definition.Flags = flags
	} else {
		// It's an object
		var flagsMap map[string]model.Flag
		if err := json.Unmarshal(rawDef.Flags, &flagsMap); err != nil {
			return fmt.Errorf("unmarshalling flags map: %w", err)
		}
		// convert map to slice
		var flags []model.Flag
		for k, v := range flagsMap {
			v.Key = k
			flags = append(flags, v)
		}
		definition.Flags = flags
	}
	je.warnUnsafeNumericVariants(definition)
	return validateDefaultVariants(definition)
}

// warnUnsafeNumericVariants warns about numeric variants outside the safe range
func (je *JSON) warnUnsafeNumericVariants(definition *Definition) {
	for _, flag := range definition.Flags {
		for name, v := range flag.Variants {
			if f, ok := v.(float64); ok && !isSafeRange(f) {
				// TODO(#2101): update message
				je.Logger.Warn(fmt.Sprintf(
					"variant '%s' of flag '%s' is outside [-(2^53-1), 2^53-1]; it may be inaccurate "+
						"and is rejected in strict numeric range mode (the default in future versions)", name, flag.Key))
			}
		}
	}
}

// validateDefaultVariants returns an error if any of the default variants aren't valid
func validateDefaultVariants(flags *Definition) error {
	for _, flag := range flags.Flags {
		// Default Variant is not provided in the config
		if flag.DefaultVariant == "" {
			continue
		}

		if _, ok := flag.Variants[flag.DefaultVariant]; !ok {
			return fmt.Errorf(
				"default variant: '%s' isn't a valid variant of flag: '%s'", flag.DefaultVariant, flag.Key,
			)
		}
	}

	return nil
}

// transposeEvaluators expands evaluator references into the flag configuration.
func transposeEvaluators(state string) (string, error) {
	if len(state) > maxExpandedConfigSize {
		return "", fmt.Errorf("config exceeds maximum size of %d bytes", maxExpandedConfigSize)
	}

	var evaluators Evaluators
	if err := json.Unmarshal([]byte(state), &evaluators); err != nil {
		return "", fmt.Errorf("unmarshal: %w", err)
	}

	// round-trip to normalize whitespace so we can use plain string matching
	var raw interface{}
	if err := json.Unmarshal([]byte(state), &raw); err != nil {
		return "", fmt.Errorf("normalize: %w", err)
	}

	// track active references to prevent cycles and account for expansion growth
	resolving := make(map[string]bool, len(evaluators.Evaluators))
	expandedSize := len(state)
	var expand func(any) (any, error)

	expand = func(value any) (any, error) {
		switch value := value.(type) {
		case []any:
			for i, item := range value {
				expanded, err := expand(item)
				if err != nil {
					return nil, err
				}
				value[i] = expanded
			}
		case map[string]any:
			if len(value) == 1 {
				if ref, ok := value["$ref"].(string); ok {
					evalRaw, exists := evaluators.Evaluators[ref]
					if !exists {
						return value, nil
					}

					if resolving[ref] {
						return nil, fmt.Errorf("circular evaluator reference %q", ref)
					}

					if len(evalRaw) < 3 {
						return nil, errors.New("evaluator object is empty")
					}

					// reject repeated references before building an oversized tree.
					if expandedSize > maxExpandedConfigSize-len(evalRaw) {
						return nil, fmt.Errorf("expanded config exceeds maximum size of %d bytes", maxExpandedConfigSize)
					}

					expandedSize += len(evalRaw)
					var evaluator interface{}
					if err := json.Unmarshal(evalRaw, &evaluator); err != nil {
						return nil, fmt.Errorf("unmarshal evaluator %q: %w", ref, err)
					}

					resolving[ref] = true
					expanded, err := expand(evaluator)
					delete(resolving, ref) // delete even if expand fails to avoid leaving a dangling reference
					if err != nil {
						return nil, err
					}

					return expanded, nil
				}
			}
			for key, item := range value {
				expanded, err := expand(item)
				if err != nil {
					return nil, err
				}
				value[key] = expanded
			}
		}
		return value, nil
	}

	// expand references and serialize the result for the existing parser
	expanded, err := expand(raw)
	if err != nil {
		return "", fmt.Errorf("expand evaluators: %w", err)
	}

	result, err := json.Marshal(expanded)
	if err != nil {
		return "", fmt.Errorf("marshal expanded config: %w", err)
	}

	if len(result) > maxExpandedConfigSize {
		return "", fmt.Errorf("expanded config exceeds maximum size of %d bytes", maxExpandedConfigSize)
	}

	return string(result), nil
}
