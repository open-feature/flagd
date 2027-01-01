package subscriptions

import (
	"errors"
	"fmt"
	"strings"
)

const (
	crdSelectorPrefix  = "core.openfeature.dev/"
	fileSelectorPrefix = "file:"
)

// ErrInvalidSelector is returned when a client asks for a selector that flagd-proxy does not serve.
var ErrInvalidSelector = errors.New("invalid selector")

// validateSelector checks a client-supplied selector before a sync source is built from it.
//
// By default only FeatureFlag custom resources (core.openfeature.dev/<namespace>/<name>) are accepted.
// A file: selector makes the proxy read a local path chosen by the client, so it is only accepted when
// allowFileSources is set, which is meant for debugging and load testing.
func validateSelector(selector string, allowFileSources bool) error {
	switch {
	case strings.HasPrefix(selector, crdSelectorPrefix):
		parts := strings.Split(strings.TrimPrefix(selector, crdSelectorPrefix), "/")
		if len(parts) != 2 || !validResourceSegment(parts[0]) || !validResourceSegment(parts[1]) {
			return fmt.Errorf("%w %q: expected %s<namespace>/<name>", ErrInvalidSelector, selector, crdSelectorPrefix)
		}
		return nil
	case strings.HasPrefix(selector, fileSelectorPrefix):
		if allowFileSources {
			return nil
		}
		return fmt.Errorf(
			"%w %q: file selectors are disabled, start flagd-proxy with --allow-file-sources to enable them for testing",
			ErrInvalidSelector, selector,
		)
	default:
		return fmt.Errorf("%w %q: expected %s<namespace>/<name>", ErrInvalidSelector, selector, crdSelectorPrefix)
	}
}

// The selector has already been split on "/". Reject empty components and
// the remaining path segments that the Kubernetes REST client refuses.
func validResourceSegment(segment string) bool {
	return segment != "" && segment != "." && segment != ".." && !strings.Contains(segment, "%")
}
