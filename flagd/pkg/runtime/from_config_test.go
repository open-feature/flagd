package runtime

import (
	"testing"
	"time"

	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// An operator who set one has to be told rather than left assuming it took effect.
//
//nolint:staticcheck // SA1019 the no-op fields are what is under test
func TestWarnOnNoOpConfig(t *testing.T) {
	tests := []struct {
		name     string
		config   Config
		wantWarn string
	}{
		{
			name: "defaults stay silent",
			config: Config{
				KeepAliveMinTime:             KeepAliveMinTimeDefault,
				KeepAlivePermitWithoutStream: KeepAlivePermitWithoutStreamDefault,
				OtelReloadInterval:           OtelReloadIntervalDefault,
			},
		},
		{
			name: "changed min time warns",
			config: Config{
				KeepAliveMinTime:             10 * time.Second,
				KeepAlivePermitWithoutStream: KeepAlivePermitWithoutStreamDefault,
				OtelReloadInterval:           OtelReloadIntervalDefault,
			},
			wantWarn: "keep-alive-min-time",
		},
		{
			name: "changed permit without stream warns",
			config: Config{
				KeepAliveMinTime:             KeepAliveMinTimeDefault,
				KeepAlivePermitWithoutStream: false,
				OtelReloadInterval:           OtelReloadIntervalDefault,
			},
			wantWarn: "keep-alive-min-time",
		},
		{
			name: "changed otel reload interval warns",
			config: Config{
				KeepAliveMinTime:             KeepAliveMinTimeDefault,
				KeepAlivePermitWithoutStream: KeepAlivePermitWithoutStreamDefault,
				OtelReloadInterval:           5 * time.Minute,
			},
			wantWarn: "otel-reload-interval",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			core, logs := observer.New(zap.WarnLevel)

			warnOnNoOpConfig(logger.NewLogger(zap.New(core), false), test.config)

			if test.wantWarn == "" {
				assert.Zero(t, logs.Len())
				return
			}
			assert.Equal(t, 1, logs.Len())
			assert.Equal(t, 1, logs.FilterMessageSnippet(test.wantWarn).Len())
		})
	}
}
