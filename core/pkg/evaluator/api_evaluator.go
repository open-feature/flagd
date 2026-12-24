package evaluator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	gosync "sync"

	flagdapi "github.com/open-feature/flagd/api"
	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/model"
	"github.com/open-feature/flagd/core/pkg/store"
	"github.com/open-feature/flagd/core/pkg/sync"
	"go.uber.org/zap"
)

// ErrChangeDetectionUnavailable means the flag store could not be read before an update, so the changed keys
// are unknown; the update is not applied.
var ErrChangeDetectionUnavailable = errors.New("change detection unavailable")

// APIEvaluator is flagd/core's implementation of the flagd-api Evaluator interface
// (github.com/open-feature/flagd/api), the counterpart of the Java FlagdCore: the JSON evaluator together
// with its own flag store. The flagd provider's in-process resolver uses it as its default evaluator.
//
// The JSON evaluator's own resolve methods take an extra request ID, so it cannot satisfy the interface
// itself; APIEvaluator is the thin adapter that pairs it with a store and maps its results to the flagd-api
// conventions.
type APIEvaluator struct {
	evaluator *JSON
	store     *store.Store
	logger    *logger.Logger
	source    string

	// updateMtx serialises configuration updates, so that the store, the flag set metadata and the change
	// detection snapshots always belong to the same update.
	updateMtx gosync.Mutex

	mtx             gosync.RWMutex
	flagSetMetadata map[string]any
}

// APIEvaluator implements flagdapi.Evaluator; the compiler checks it.
var _ flagdapi.Evaluator = (*APIEvaluator)(nil)

// NewAPIEvaluator creates an APIEvaluator with an empty flag store. source is the flag source URI that
// configurations set through SetFlags are recorded under; it is the store's only source.
func NewAPIEvaluator(log *logger.Logger, source string) (*APIEvaluator, error) {
	if source == "" {
		return nil, errors.New("source cannot be empty")
	}
	flagStore, err := store.NewStore(log, []string{source})
	if err != nil {
		return nil, fmt.Errorf("creating the flag store: %w", err)
	}
	return &APIEvaluator{
		evaluator: NewJSON(log, flagStore),
		store:     flagStore,
		logger:    log,
		source:    source,
	}, nil
}

// SetFlags replaces the flag configuration with the given flagd flag configuration JSON.
func (a *APIEvaluator) SetFlags(flagConfigurationJSON string) error {
	_, err := a.SetFlagsAndGetChangedKeys(flagConfigurationJSON)
	return err
}

// SetFlagsAndGetChangedKeys replaces the flag configuration like SetFlags and returns the keys of the flags
// that were added, modified or removed.
func (a *APIEvaluator) SetFlagsAndGetChangedKeys(flagConfigurationJSON string) ([]string, error) {
	return a.SetDataSyncAndGetChangedKeys(sync.DataSync{FlagData: flagConfigurationJSON, Source: a.source})
}

// SetDataSyncAndGetChangedKeys is SetFlagsAndGetChangedKeys for a whole sync payload rather than only its
// flag configuration JSON, honouring its other fields such as IncrementalUpdates. The flagd provider uses it
// for its own syncs. The payload's source must be the one given to NewAPIEvaluator.
func (a *APIEvaluator) SetDataSyncAndGetChangedKeys(payload sync.DataSync) ([]string, error) {
	if payload.Source != a.source {
		return nil, fmt.Errorf("source %q is not the evaluator's source %q", payload.Source, a.source)
	}

	a.updateMtx.Lock()
	defer a.updateMtx.Unlock()

	// Get current state before update to detect changes
	oldFlags, _, err := a.store.GetAll(context.Background(), &store.Selector{})
	if err != nil {
		a.logger.Error("failed to get old flags for change detection", zap.Error(err))
		return nil, ErrChangeDetectionUnavailable
	}
	oldFlagMap := make(map[flagID]model.Flag, len(oldFlags))
	for _, flag := range oldFlags {
		oldFlagMap[flagID{flagSetID: flag.FlagSetId, key: flag.Key}] = flag
	}

	if err := a.evaluator.SetState(payload); err != nil {
		return nil, err
	}
	a.setFlagSetMetadata(payload.FlagData)

	// Compute changed flags by comparing old and new state
	newFlags, _, err := a.store.GetAll(context.Background(), &store.Selector{})
	if err != nil {
		a.logger.Error("failed to get new flags for change detection", zap.Error(err))
		return nil, nil
	}
	return changedFlagKeys(oldFlagMap, newFlags), nil
}

// setFlagSetMetadata records the top-level metadata of a configuration the JSON evaluator accepted.
func (a *APIEvaluator) setFlagSetMetadata(flagConfigurationJSON string) {
	var definition struct {
		Metadata map[string]any `json:"metadata"`
	}
	if err := json.Unmarshal([]byte(flagConfigurationJSON), &definition); err != nil {
		a.logger.Debug("failed to read flag set metadata", zap.Error(err))
	}
	a.mtx.Lock()
	defer a.mtx.Unlock()
	a.flagSetMetadata = definition.Metadata
}

// FlagSetMetadata returns a copy of the top-level "metadata" of the current flag configuration.
func (a *APIEvaluator) FlagSetMetadata() map[string]any {
	a.mtx.RLock()
	defer a.mtx.RUnlock()
	metadata := make(map[string]any, len(a.flagSetMetadata))
	maps.Copy(metadata, a.flagSetMetadata)
	return metadata
}

// ResolveBooleanValue resolves a boolean flag.
func (a *APIEvaluator) ResolveBooleanValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (
	bool, string, string, map[string]any, error,
) {
	return withFallback(a.evaluator.ResolveBooleanValue(ctx, "", flagKey, evaluationContext))
}

// ResolveStringValue resolves a string flag.
func (a *APIEvaluator) ResolveStringValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (
	string, string, string, map[string]any, error,
) {
	return withFallback(a.evaluator.ResolveStringValue(ctx, "", flagKey, evaluationContext))
}

// ResolveIntValue resolves an integer flag.
func (a *APIEvaluator) ResolveIntValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (
	int64, string, string, map[string]any, error,
) {
	return withFallback(a.evaluator.ResolveIntValue(ctx, "", flagKey, evaluationContext))
}

// ResolveFloatValue resolves a float flag.
func (a *APIEvaluator) ResolveFloatValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (
	float64, string, string, map[string]any, error,
) {
	return withFallback(a.evaluator.ResolveFloatValue(ctx, "", flagKey, evaluationContext))
}

// ResolveObjectValue resolves an object flag.
func (a *APIEvaluator) ResolveObjectValue(ctx context.Context, flagKey string, evaluationContext map[string]any) (
	map[string]any, string, string, map[string]any, error,
) {
	return withFallback(a.evaluator.ResolveObjectValue(ctx, "", flagKey, evaluationContext))
}

// withFallback maps the JSON evaluator's "no value" result to the flagd-api convention. The evaluator returns
// an empty variant (and the zero value) when the code default applies, for example when a flag has no
// defaultVariant, with the reason it would report (DEFAULT, or a resolve rule's free-form reason); flagd-api
// expects the FALLBACK reason instead. Disabled flags keep DISABLED, which flagd-api handles itself.
func withFallback[T any](value T, variant, reason string, metadata map[string]any, err error) (
	T, string, string, map[string]any, error,
) {
	if err == nil && variant == "" && reason != model.DisabledReason {
		reason = flagdapi.ReasonFallback
	}
	return value, variant, reason, metadata, err
}

// flagID identifies a flag in the store: incremental updates can keep flags with the same key in different
// flag sets.
type flagID struct {
	flagSetID string
	key       string
}

// changedFlagKeys compares old and new flag states and returns the keys that were added, modified or removed,
// each key once.
func changedFlagKeys(oldFlagMap map[flagID]model.Flag, newFlags []model.Flag) []string {
	changedKeys := make([]string, 0)
	seenKeys := make(map[string]struct{})
	addKey := func(key string) {
		if _, seen := seenKeys[key]; !seen {
			seenKeys[key] = struct{}{}
			changedKeys = append(changedKeys, key)
		}
	}
	newIDs := make(map[flagID]struct{}, len(newFlags))

	for _, flag := range newFlags {
		id := flagID{flagSetID: flag.FlagSetId, key: flag.Key}
		newIDs[id] = struct{}{}
		oldFlag, exists := oldFlagMap[id]
		if !exists || !reflect.DeepEqual(oldFlag, flag) {
			addKey(flag.Key)
		}
	}

	for id := range oldFlagMap {
		if _, exists := newIDs[id]; !exists {
			addKey(id.key)
		}
	}

	return changedKeys
}
