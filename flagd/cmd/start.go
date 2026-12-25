package cmd

import (
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/open-feature/flagd/core/pkg/evaluator"
	"github.com/open-feature/flagd/core/pkg/fips"
	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/sync"
	syncbuilder "github.com/open-feature/flagd/core/pkg/sync/builder"
	"github.com/open-feature/flagd/flagd/pkg/runtime"
	"github.com/spf13/cast"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

const (
	corsFlagName               = "cors-origin"
	logFormatFlagName          = "log-format"
	managementPortFlagName     = "management-port"
	metricsExporter            = "metrics-exporter"
	ofrepPortFlagName          = "ofrep-port"
	ofrepSSEEnabledFlagName    = "ofrep-sse-enabled"
	ofrepSSEInactivityFlagName = "ofrep-sse-inactivity-delay"
	ofrepSSEPublicURLFlagName  = "ofrep-sse-public-url"
	otelCollectorURI           = "otel-collector-uri"
	otelCertPathFlagName       = "otel-cert-path"
	otelKeyPathFlagName        = "otel-key-path"
	otelCAPathFlagName         = "otel-ca-path"
	otelReloadIntervalFlagName = "otel-reload-interval"
	portFlagName               = "port"
	serverCertPathFlagName     = "server-cert-path"
	serverKeyPathFlagName      = "server-key-path"
	socketPathFlagName         = "socket-path"
	sourcesFlagName            = "sources"
	syncPortFlagName           = "sync-port"
	syncHTTPFlagName           = "sync-http-enabled"
	syncSocketPathFlagName     = "sync-socket-path"
	uriFlagName                = "uri"
	disableSyncMetadata        = "disable-sync-metadata"
	strictNumericRangeFlagName = "strict-numeric-range" // TODO(#2101): remove
	validationModeFlagName     = "validation-mode"
	contextValueFlagName       = "context-value"
	headerToContextKeyFlagName = "context-from-header"
	streamDeadlineFlagName     = "stream-deadline"
	maxRequestBodyFlagName     = "max-request-body"
	maxRequestHeaderFlagName   = "max-request-header"

	keepAliveMinTimeFlagName             = "keep-alive-min-time"
	keepAlivePermitWithoutStreamFlagName = "keep-alive-permit-without-stream"
)

func init() {
	flags := startCmd.Flags()
	// allows environment variables to use _ instead of -
	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_")) // sync-provider-args becomes SYNC_PROVIDER_ARGS
	viper.SetEnvPrefix("FLAGD")                            // port becomes FLAGD_PORT

	flags.Int32P(managementPortFlagName, "m", 8014, "Port for management operations")
	flags.Int32P(portFlagName, "p", 8013, "Port to listen on")
	flags.Int32P(syncPortFlagName, "g", 8015, "Flag sync service port, serving gRPC, gRPC-Web and Connect")
	flags.Int32P(ofrepPortFlagName, "r", 8016, "ofrep service port")
	flags.Bool(syncHTTPFlagName, true, "Serve the flag configuration document over HTTP at /v1/flags on the sync port. Defaults to true.")

	flags.Bool(ofrepSSEEnabledFlagName, true, "Enable the OFREP SSE change-notification endpoint (ADR-0008) at /ofrep/v1/sse/{channel} on the ofrep port, where the channel is a selector expression. Defaults to true.")
	flags.Int(ofrepSSEInactivityFlagName, 120, "Inactivity delay (seconds) advertised to OFREP SSE clients in the eventStreams block. Clients close idle connections after this. Defaults to 120.")
	flags.String(ofrepSSEPublicURLFlagName, "", "Origin (scheme://host) advertised as the OFREP SSE eventStreams endpoint.origin. Omitted when empty, so clients resolve the requestUri against the OFREP base URL. Set when flagd is behind a proxy.")
	flags.StringP(socketPathFlagName, "d", "", "Flagd unix socket path. "+
		"With grpc the evaluations service will become available on this address. "+
		"With http(s) the grpc-gateway proxy will use this address internally.")
	flags.StringP(syncSocketPathFlagName, "e", "", "Flagd sync service socket path. "+
		"With grpc the sync service will be available on this address.")
	flags.StringP(serverCertPathFlagName, "c", "", "Server side tls certificate path")
	flags.StringP(serverKeyPathFlagName, "k", "", "Server side tls key path")
	flags.StringSliceP(
		uriFlagName, "f", []string{}, "Set a sync provider uri to read data from, this can be a filepath,"+
			" URL (HTTP and gRPC), FeatureFlag custom resource, or GCS, Azure Blob or S3. "+
			"When flag keys are duplicated across multiple providers the "+
			"merge priority follows the index of the flag arguments, as such flags from the uri at index 0 take the "+
			"lowest precedence, with duplicated keys being overwritten by those from the uri at index 1. "+
			"Please note that if you are using filepath, flagd only supports files with `.yaml/.yml/.json` extension.",
	)
	flags.StringSliceP(corsFlagName, "C", []string{}, "CORS allowed origins, * will allow all origins")
	flags.StringP(
		sourcesFlagName, "s", "", "JSON representation of an array of SourceConfig objects. "+
			"Required fields: uri (string) and provider (string). "+
			"Optional source-specific fields are also available, "+
			"see https://flagd.dev/reference/sync-configuration/#source-configuration",
	)
	flags.StringP(logFormatFlagName, "z", "console", "Set the logging format, e.g. console or json")
	flags.StringP(metricsExporter, "t", "", "Set the metrics exporter. Default(if unset) is Prometheus."+
		" Can be override to otel - OpenTelemetry metric exporter. Overriding to otel require otelCollectorURI to"+
		" be present")
	flags.StringP(otelCollectorURI, "o", "", "Set the grpc URI of the OpenTelemetry collector "+
		"for flagd runtime. If unset, the collector setup will be ignored and traces will not be exported.")
	flags.StringP(otelCertPathFlagName, "D", "", "tls certificate path to use with OpenTelemetry collector")
	flags.StringP(otelKeyPathFlagName, "K", "", "tls key path to use with OpenTelemetry collector")
	flags.StringP(otelCAPathFlagName, "A", "", "tls certificate authority path to use with OpenTelemetry collector")
	flags.DurationP(otelReloadIntervalFlagName, "I", time.Hour, "how long between reloading the otel tls certificate "+
		"from disk")
	flags.StringToStringP(contextValueFlagName, "X", map[string]string{}, "add arbitrary key value pairs "+
		"to the flag evaluation context")
	flags.StringToStringP(headerToContextKeyFlagName, "H", map[string]string{}, "add key-value pairs to map "+
		"header values to context values, where key is Header name, value is context key")
	flags.Duration(streamDeadlineFlagName, 0, "Set a server-side deadline for flagd sync and event streams (default 0, means no deadline).")
	flags.Bool(disableSyncMetadata, false, "Disables the getMetadata endpoint of the sync service. Defaults to false, but will default to true in later versions.")
	flags.Bool(strictNumericRangeFlagName, false, "Rejects numeric flag values outside [-(2^53-1), 2^53-1] with TYPE_MISMATCH. Defaults to false, but will default to true in later versions.")
	flags.String(validationModeFlagName, "WARN", "How to handle flag configurations which violate the JSON schema: OFF skips schema validation, WARN logs violations and applies the configuration anyway, FAIL rejects the update and keeps the last good configuration. With FAIL, flagd is not ready until every source has provided a valid configuration.")
	flags.Int64P(maxRequestBodyFlagName, "B", 1_000_000, "Maximum allowed request body size in bytes. Requests exceeding this are rejected with HTTP 413 (OFREP) or 429 (connect). Set to 0 to disable. WARNING: disabling this limit may allow memory exhaustion from oversized requests.")
	flags.Int64P(maxRequestHeaderFlagName, "R", 1_000_000, "Maximum allowed request header size in bytes. Requests exceeding this are rejected with HTTP 431. Set to 0 to use Go's built-in default (1 MiB). WARNING: setting a very large or zero value may allow memory exhaustion from oversized headers.")
	flags.Duration(keepAliveMinTimeFlagName, runtime.KeepAliveMinTimeDefault, "No-op, accepted for compatibility. The flag sync server is served by connect over net/http, which has no keepalive enforcement policy to configure and imposes no minimum ping interval.")
	flags.Bool(keepAlivePermitWithoutStreamFlagName, runtime.KeepAlivePermitWithoutStreamDefault, "No-op, accepted for compatibility. The flag sync server is served by connect over net/http, which always permits keepalive pings without an active stream.")

	bindFlags(flags)
}

func bindFlags(flags *pflag.FlagSet) {
	_ = viper.BindPFlag(corsFlagName, flags.Lookup(corsFlagName))
	_ = viper.BindPFlag(logFormatFlagName, flags.Lookup(logFormatFlagName))
	_ = viper.BindPFlag(metricsExporter, flags.Lookup(metricsExporter))
	_ = viper.BindPFlag(managementPortFlagName, flags.Lookup(managementPortFlagName))
	_ = viper.BindPFlag(otelCollectorURI, flags.Lookup(otelCollectorURI))
	_ = viper.BindPFlag(otelCertPathFlagName, flags.Lookup(otelCertPathFlagName))
	_ = viper.BindPFlag(otelKeyPathFlagName, flags.Lookup(otelKeyPathFlagName))
	_ = viper.BindPFlag(otelCAPathFlagName, flags.Lookup(otelCAPathFlagName))
	_ = viper.BindPFlag(portFlagName, flags.Lookup(portFlagName))
	_ = viper.BindPFlag(serverCertPathFlagName, flags.Lookup(serverCertPathFlagName))
	_ = viper.BindPFlag(serverKeyPathFlagName, flags.Lookup(serverKeyPathFlagName))
	_ = viper.BindPFlag(socketPathFlagName, flags.Lookup(socketPathFlagName))
	_ = viper.BindPFlag(sourcesFlagName, flags.Lookup(sourcesFlagName))
	_ = viper.BindPFlag(uriFlagName, flags.Lookup(uriFlagName))
	_ = viper.BindPFlag(syncPortFlagName, flags.Lookup(syncPortFlagName))
	_ = viper.BindPFlag(syncHTTPFlagName, flags.Lookup(syncHTTPFlagName))
	_ = viper.BindPFlag(syncSocketPathFlagName, flags.Lookup(syncSocketPathFlagName))
	_ = viper.BindPFlag(ofrepPortFlagName, flags.Lookup(ofrepPortFlagName))
	_ = viper.BindPFlag(ofrepSSEEnabledFlagName, flags.Lookup(ofrepSSEEnabledFlagName))
	_ = viper.BindPFlag(ofrepSSEInactivityFlagName, flags.Lookup(ofrepSSEInactivityFlagName))
	_ = viper.BindPFlag(ofrepSSEPublicURLFlagName, flags.Lookup(ofrepSSEPublicURLFlagName))
	_ = viper.BindPFlag(contextValueFlagName, flags.Lookup(contextValueFlagName))
	_ = viper.BindPFlag(headerToContextKeyFlagName, flags.Lookup(headerToContextKeyFlagName))
	_ = viper.BindPFlag(streamDeadlineFlagName, flags.Lookup(streamDeadlineFlagName))
	_ = viper.BindPFlag(disableSyncMetadata, flags.Lookup(disableSyncMetadata))
	_ = viper.BindPFlag(strictNumericRangeFlagName, flags.Lookup(strictNumericRangeFlagName))
	_ = viper.BindPFlag(validationModeFlagName, flags.Lookup(validationModeFlagName))
	_ = viper.BindPFlag(maxRequestBodyFlagName, flags.Lookup(maxRequestBodyFlagName))
	_ = viper.BindPFlag(maxRequestHeaderFlagName, flags.Lookup(maxRequestHeaderFlagName))
	_ = viper.BindPFlag(keepAliveMinTimeFlagName, flags.Lookup(keepAliveMinTimeFlagName))
	_ = viper.BindPFlag(keepAlivePermitWithoutStreamFlagName, flags.Lookup(keepAlivePermitWithoutStreamFlagName))
}

// startCmd represents the start command
var startCmd = &cobra.Command{
	Use:   "start",
	Short: "Start flagd",
	Long:  ``,
	Run: func(cmd *cobra.Command, args []string) {
		// Configure loggers -------------------------------------------------------
		var level zapcore.Level
		var err error
		if Debug {
			level = zapcore.DebugLevel
		} else {
			level = zapcore.InfoLevel
		}
		l, err := logger.NewZapLogger(level, viper.GetString(logFormatFlagName))
		if err != nil {
			log.Fatalf("can't initialize zap logger: %v", err)
		}
		logger := logger.NewLogger(l, Debug)
		rtLogger := logger.WithFields(zap.String("component", "start"))

		rtLogger.Info("flagd version",
			zap.String("version", Version),
			zap.String("commit", Commit),
			zap.String("date", Date),
			zap.String("variant", fips.Variant),
			zap.Stringer("FIPS 140-3 mode", fips.Current()),
		)
		if err := fips.Check(); err != nil {
			rtLogger.Fatal("refusing to start", zap.Error(err))
		}

		syncProviders, err := syncbuilder.ParseSyncProviderURIs(viper.GetStringSlice(uriFlagName))
		if err != nil {
			log.Fatal(err)
		}

		syncProvidersFromConfig := []sync.SourceConfig{}
		if cfgFile == "" && viper.GetString(sourcesFlagName) != "" {
			syncProvidersFromConfig, err = syncbuilder.ParseSources(viper.GetString(sourcesFlagName))
			if err != nil {
				log.Fatal(err)
			}
		} else {
			err = viper.UnmarshalKey(sourcesFlagName, &syncProvidersFromConfig)
			if err != nil {
				log.Fatal(err)
			}
		}
		syncProviders = append(syncProviders, syncProvidersFromConfig...)

		contextValuesToMap := make(map[string]any)
		for k, v := range viper.GetStringMapString(contextValueFlagName) {
			contextValuesToMap[k] = v
		}

		headerToContextKeyMappings := make(map[string]string)
		for k, v := range viper.GetStringMapString(headerToContextKeyFlagName) {
			headerToContextKeyMappings[k] = v
		}

		// Request size limits
		maxRequestBodyBytes := viper.GetInt64(maxRequestBodyFlagName)
		if maxRequestBodyBytes > 0 {
			rtLogger.Info(fmt.Sprintf("request body limit set to %d bytes", maxRequestBodyBytes))
		}
		maxRequestHeaderBytes := viper.GetInt64(maxRequestHeaderFlagName)
		if maxRequestHeaderBytes > 0 {
			rtLogger.Info(fmt.Sprintf("request header limit set to %d bytes", maxRequestHeaderBytes))
		}

		managementPort, err := getPort(managementPortFlagName)
		if err != nil {
			log.Fatal(err)
		}
		ofrepPort, err := getPort(ofrepPortFlagName)
		if err != nil {
			log.Fatal(err)
		}
		servicePort, err := getPort(portFlagName)
		if err != nil {
			log.Fatal(err)
		}
		syncPort, err := getPort(syncPortFlagName)
		if err != nil {
			log.Fatal(err)
		}

		validationMode, err := evaluator.ParseValidationMode(viper.GetString(validationModeFlagName))
		if err != nil {
			log.Fatal(err)
		}

		// Build Runtime -----------------------------------------------------------
		rt, err := runtime.FromConfig(logger, Version, runtime.Config{
			CORS:                   viper.GetStringSlice(corsFlagName),
			MetricExporter:         viper.GetString(metricsExporter),
			ManagementPort:         managementPort,
			OfrepServicePort:       ofrepPort,
			OfrepSSEEnabled:        viper.GetBool(ofrepSSEEnabledFlagName),
			OfrepSSEInactivityDel:  viper.GetInt(ofrepSSEInactivityFlagName),
			OfrepSSEPublicURL:      viper.GetString(ofrepSSEPublicURLFlagName),
			OtelCollectorURI:       viper.GetString(otelCollectorURI),
			OtelCertPath:           viper.GetString(otelCertPathFlagName),
			OtelKeyPath:            viper.GetString(otelKeyPathFlagName),
			OtelReloadInterval:     viper.GetDuration(otelReloadIntervalFlagName),
			OtelCAPath:             viper.GetString(otelCAPathFlagName),
			ServiceCertPath:        viper.GetString(serverCertPathFlagName),
			ServiceKeyPath:         viper.GetString(serverKeyPathFlagName),
			ServicePort:            servicePort,
			ServiceSocketPath:      viper.GetString(socketPathFlagName),
			SyncServicePort:        syncPort,
			SyncServiceHTTPEnabled: viper.GetBool(syncHTTPFlagName),
			SyncServiceSocketPath:  viper.GetString(syncSocketPathFlagName),
			StreamDeadline:         viper.GetDuration(streamDeadlineFlagName),
			DisableSyncMetadata:    viper.GetBool(disableSyncMetadata),
			StrictNumericRange:     viper.GetBool(strictNumericRangeFlagName),
			ValidationMode:         validationMode,
			//nolint:staticcheck // SA1019 no-ops, read so FromConfig can warn when they are set
			KeepAliveMinTime: viper.GetDuration(keepAliveMinTimeFlagName),
			//nolint:staticcheck // SA1019 see above
			KeepAlivePermitWithoutStream: viper.GetBool(keepAlivePermitWithoutStreamFlagName),
			SyncProviders:                syncProviders,
			ContextValues:                contextValuesToMap,
			HeaderToContextKeyMappings:   headerToContextKeyMappings,
			MaxRequestBodyBytes:          maxRequestBodyBytes,
			MaxRequestHeaderBytes:        maxRequestHeaderBytes,
		})
		if err != nil {
			rtLogger.Fatal(err.Error())
		}

		if err := rt.Start(); err != nil {
			rtLogger.Fatal(err.Error())
		}
	},
}

func getPort(flagName string) (uint16, error) {
	val := viper.Get(flagName)
	if val == nil {
		return 0, nil
	}
	if str, ok := val.(string); ok {
		if strings.HasPrefix(str, "tcp://") {
			return 0, fmt.Errorf("invalid port value for '%s': %q (this can be caused by Kubernetes service links, set enableServiceLinks: false on the pod)", flagName, str)
		}
		p, err := strconv.ParseUint(str, 10, 16)
		if err != nil {
			return 0, fmt.Errorf("invalid port value for '%s': %w", flagName, err)
		}
		return uint16(p), nil
	}
	switch v := val.(type) {
	case bool:
		return 0, fmt.Errorf("invalid port value for '%s': must be an integer", flagName)
	case float32:
		if math.Trunc(float64(v)) != float64(v) {
			return 0, fmt.Errorf("invalid port value for '%s': must be an integer", flagName)
		}
	case float64:
		if math.Trunc(v) != v {
			return 0, fmt.Errorf("invalid port value for '%s': must be an integer", flagName)
		}
	}
	p, err := cast.ToUint16E(val)
	if err != nil {
		return 0, fmt.Errorf("invalid port value for '%s': %w", flagName, err)
	}
	if i, err := cast.ToInt64E(val); err == nil && (i < 0 || i > math.MaxUint16) {
		return 0, fmt.Errorf("invalid port value for '%s': value out of range", flagName)
	}
	return p, nil
}
