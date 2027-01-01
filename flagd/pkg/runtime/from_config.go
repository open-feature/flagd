package runtime

import (
	"context"
	"fmt"
	"time"

	"github.com/open-feature/flagd/core/pkg/evaluator"
	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/service"
	"github.com/open-feature/flagd/core/pkg/store"
	"github.com/open-feature/flagd/core/pkg/sync"
	syncbuilder "github.com/open-feature/flagd/core/pkg/sync/builder"
	"github.com/open-feature/flagd/core/pkg/sync/syncmetrics"
	"github.com/open-feature/flagd/core/pkg/telemetry"
	flageval "github.com/open-feature/flagd/flagd/pkg/service/flag-evaluation"
	"github.com/open-feature/flagd/flagd/pkg/service/flag-evaluation/ofrep"
	flagsync "github.com/open-feature/flagd/flagd/pkg/service/flag-sync"
	"go.uber.org/zap"
)

// from_config is a collection of structures and parsers responsible for deriving flagd runtime

const svcName = "flagd"

// Config is the configuration structure derived from startup arguments.
type Config struct {
	MetricExporter         string
	ManagementPort         uint16
	OfrepServicePort       uint16
	OfrepSSEEnabled        bool
	OfrepSSEInactivityDel  int
	OfrepSSEPublicURL      string
	OtelCollectorURI       string
	OtelCertPath           string
	OtelKeyPath            string
	OtelCAPath             string
	ServiceCertPath        string
	ServiceKeyPath         string
	ServicePort            uint16
	ServiceSocketPath      string
	SyncServicePort        uint16
	SyncServiceHTTPEnabled bool
	SyncServiceSocketPath  string
	StreamDeadline         time.Duration
	DisableSyncMetadata    bool
	StrictNumericRange     bool // TODO(#2101): remove

	// Deprecated: no-op, retained so existing configurations keep working. See warnOnNoOpConfig.
	KeepAliveMinTime time.Duration
	// Deprecated: no-op, see KeepAliveMinTime.
	KeepAlivePermitWithoutStream bool
	// Deprecated: no-op, the OTLP exporters read the certificates once at startup. See warnOnNoOpConfig.
	OtelReloadInterval time.Duration

	SyncProviders []sync.SourceConfig
	CORS          []string

	ContextValues              map[string]any
	HeaderToContextKeyMappings map[string]string
	MaxRequestBodyBytes        int64
	MaxRequestHeaderBytes      int64
}

// Defaults of the removed keepalive enforcement policy, kept so an unchanged config stays silent.
const (
	KeepAliveMinTimeDefault             = 30 * time.Second
	KeepAlivePermitWithoutStreamDefault = true
)

// OtelReloadIntervalDefault is the default of the no-op otel-reload-interval, kept so an unchanged config stays silent.
const OtelReloadIntervalDefault = time.Hour

// warnOnNoOpConfig reports settings that are still accepted but no longer do anything.
func warnOnNoOpConfig(logger *logger.Logger, config Config) {
	//nolint:staticcheck // SA1019 reading the no-op fields is the point
	if config.KeepAliveMinTime != KeepAliveMinTimeDefault ||
		config.KeepAlivePermitWithoutStream != KeepAlivePermitWithoutStreamDefault {
		logger.Warn("keep-alive-min-time and keep-alive-permit-without-stream are no-ops and will be " +
			"removed in a later version. The flag sync server is served by connect over net/http, which " +
			"imposes no minimum keepalive ping interval and always permits pings without an active stream.")
	}
	//nolint:staticcheck // SA1019 see above
	if config.OtelReloadInterval != OtelReloadIntervalDefault {
		logger.Warn("otel-reload-interval is deprecated, has no effect and will be removed in a later version. " +
			"The OpenTelemetry exporters read the TLS certificates once at startup.")
	}
}

// FromConfig builds a runtime from startup configurations
// nolint: funlen
func FromConfig(logger *logger.Logger, version string, config Config) (*Runtime, error) {
	warnOnNoOpConfig(logger, config)

	telCfg := telemetry.Config{
		MetricsExporter: config.MetricExporter,
		CollectorConfig: telemetry.CollectorConfig{
			Target:   config.OtelCollectorURI,
			CertPath: config.OtelCertPath,
			KeyPath:  config.OtelKeyPath,
			CAPath:   config.OtelCAPath,
		},
	}

	// register error handling for OpenTelemetry
	telemetry.RegisterErrorHandling(logger)

	// register trace provider for the runtime
	err := telemetry.BuildTraceProvider(context.Background(), logger, svcName, version, telCfg)
	if err != nil {
		// log the error but continue
		logger.Error(fmt.Sprintf("error building trace provider: %v", err))
	}

	// build metrics recorder with startup configurations
	recorder, err := telemetry.BuildMetricsRecorder(context.Background(), svcName, version, telCfg)
	if err != nil {
		// log the error but continue
		logger.Error(fmt.Sprintf("error building metrics recorder: %v", err))
	}

	sources := []string{}

	// URIs are registered verbatim (including any blob query string like
	// s3://bucket/key?use_path_style=true); the sync implementation must
	// emit DataSync.Source matching this exact string. See flagd#1973.
	for _, provider := range config.SyncProviders {
		sources = append(sources, provider.URI)
	}
	sourceReadiness := make(map[string]bool, len(sources))
	for _, source := range sources {
		sourceReadiness[source] = false
	}

	// build flag store, collect flag sources & fill sources details
	store, err := store.NewStore(logger, sources)
	if err != nil {
		return nil, fmt.Errorf("error creating flag store: %w", err)
	}

	// derive evaluator
	var evalOpts []evaluator.JSONEvaluatorOption
	// TODO(#2101): remove
	if config.StrictNumericRange {
		evalOpts = append(evalOpts, evaluator.WithStrictNumericRange())
	}
	jsonEvaluator := evaluator.NewJSON(logger, store, evalOpts...)

	// derive services

	// connect service
	connectService := flageval.NewConnectService(
		logger.WithFields(zap.String("component", "service")),
		jsonEvaluator,
		store,
		recorder)

	// ofrep service
	ofrepService, err := ofrep.NewOfrepService(jsonEvaluator, store, config.CORS, ofrep.SvcConfiguration{
		Logger:                logger.WithFields(zap.String("component", "OFREPService")),
		Port:                  config.OfrepServicePort,
		ServiceName:           svcName,
		MetricsRecorder:       recorder,
		MaxRequestBodyBytes:   config.MaxRequestBodyBytes,
		MaxRequestHeaderBytes: config.MaxRequestHeaderBytes,
		SSEEnabled:            config.OfrepSSEEnabled,
		SSEInactivityDelaySec: config.OfrepSSEInactivityDel,
		SSEPublicURL:          config.OfrepSSEPublicURL,
	},
		config.ContextValues,
		config.HeaderToContextKeyMappings,
	)
	if err != nil {
		return nil, fmt.Errorf("error creating OFREP service: %w", err)
	}

	options, err := telemetry.BuildConnectOptions(telCfg)
	if err != nil {
		// log the error but continue
		logger.Error("failed to build connect options", zap.Error(err))
	}

	// flag sync service
	flagSyncService, err := flagsync.NewSyncService(flagsync.SvcConfigurations{
		Logger:              logger.WithFields(zap.String("component", "FlagSyncService")),
		Port:                config.SyncServicePort,
		Sources:             sources,
		Store:               store,
		ContextValues:       config.ContextValues,
		KeyPath:             config.ServiceKeyPath,
		CertPath:            config.ServiceCertPath,
		SocketPath:          config.SyncServiceSocketPath,
		HTTPEnabled:         config.SyncServiceHTTPEnabled,
		ServiceName:         svcName,
		CORS:                config.CORS,
		Options:             options,
		StreamDeadline:      config.StreamDeadline,
		DisableSyncMetadata: config.DisableSyncMetadata,
		MetricsRecorder:     recorder,

		MaxRequestHeaderBytes: config.MaxRequestHeaderBytes,
		MaxRequestBodyBytes:   config.MaxRequestBodyBytes,
	})
	if err != nil {
		return nil, fmt.Errorf("error creating sync service: %w", err)
	}

	// build sync providers with a shared source-agnostic sync-metrics recorder so every
	// provider (grpc, http, file, kubernetes, blob) emits the universal client-side sync
	// metrics into the same reader as the rest of flagd's telemetry.
	syncLogger := logger.WithFields(zap.String("component", "sync"))
	syncMetricsRecorder := syncmetrics.NewRecorder(nil)
	iSyncs, err := syncProvidersFromConfig(syncLogger, config.SyncProviders, syncMetricsRecorder)
	if err != nil {
		return nil, err
	}

	return &Runtime{
		Logger:            logger.WithFields(zap.String("component", "runtime")),
		Evaluator:         jsonEvaluator,
		SyncService:       flagSyncService,
		OfrepService:      ofrepService,
		EvaluationService: connectService,
		ServiceConfig: service.Configuration{
			Port:                       config.ServicePort,
			ManagementPort:             config.ManagementPort,
			ServiceName:                svcName,
			KeyPath:                    config.ServiceKeyPath,
			CertPath:                   config.ServiceCertPath,
			SocketPath:                 config.ServiceSocketPath,
			CORS:                       config.CORS,
			Options:                    options,
			ContextValues:              config.ContextValues,
			HeaderToContextKeyMappings: config.HeaderToContextKeyMappings,
			StreamDeadline:             config.StreamDeadline,
			MaxRequestBodyBytes:        config.MaxRequestBodyBytes,
			MaxRequestHeaderBytes:      config.MaxRequestHeaderBytes,
		},
		Syncs:           iSyncs,
		sourceReadiness: sourceReadiness,
	}, nil
}

// syncProvidersFromConfig is a helper to build ISync implementations from SourceConfig.
// The syncMetricsRecorder is forwarded to every sync provider so they can record the
// universal client-side sync metrics. A nil recorder is safe (methods no-op).
func syncProvidersFromConfig(
	logger *logger.Logger,
	sources []sync.SourceConfig,
	syncMetricsRecorder *syncmetrics.Recorder,
) ([]sync.ISync, error) {
	builder := syncbuilder.NewSyncBuilder()
	builder.SyncMetricsRecorder = syncMetricsRecorder
	syncs, err := builder.SyncsFromConfig(sources, logger)
	if err != nil {
		return nil, fmt.Errorf("could not create sync sources from config: %w", err)
	}

	return syncs, nil
}
