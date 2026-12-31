package model

import "encoding/json"

const Key = "Key"
const FlagSetId = "FlagSetId"
const Source = "Source"
const Priority = "Priority"

type Flag struct {
	Key            string          `json:"key"`
	FlagSetId      string          `json:"-"` // not serialized, used only for indexing
	Priority       int             `json:"-"` // not serialized, used only for indexing
	State          string          `json:"state"`
	DefaultVariant string          `json:"defaultVariant"`
	Variants       map[string]any  `json:"variants"`
	Targeting      json.RawMessage `json:"targeting,omitempty"`
	Source         string          `json:"source"`
	Metadata       Metadata        `json:"metadata,omitempty"`

	// decoded Targeting, shared by all copies and read-only; refresh with WithParsedTargeting when Targeting changes
	parsedTargeting any
	targetingParsed bool // distinguishes a decoded JSON null from not decoded
}

type Evaluators struct {
	Evaluators map[string]json.RawMessage `json:"$evaluators"`
}

type Metadata = map[string]interface{}

// WithParsedTargeting returns the flag with its targeting decoded,
// so evaluations can apply it without decoding it each time.
// Call it again whenever Targeting changes, or evaluation applies the stale rule.
func (f Flag) WithParsedTargeting() (Flag, error) {
	f.parsedTargeting, f.targetingParsed = nil, false
	if len(f.Targeting) == 0 {
		return f, nil
	}
	var parsed any
	if err := json.Unmarshal(f.Targeting, &parsed); err != nil {
		return f, err
	}
	f.parsedTargeting, f.targetingParsed = parsed, true
	return f, nil
}

// ParsedTargeting returns the decoded targeting, and false if it was not decoded
func (f Flag) ParsedTargeting() (any, bool) {
	return f.parsedTargeting, f.targetingParsed
}

func (f Flag) MarshalJSON() ([]byte, error) {
	type flagAlias Flag
	return json.Marshal(struct {
		*flagAlias
		Key interface{} `json:"key,omitempty"`
	}{
		flagAlias: (*flagAlias)(&f),
		Key:       nil,
	})
}
