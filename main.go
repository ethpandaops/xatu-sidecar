// Package main provides the Go-to-C FFI interface for Xatu sidecar integration.
package main

/*
#include <stdlib.h>
*/
import "C" //nolint:gocritic // C is a special CGO import, not a duplicate of unsafe
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unsafe" //nolint:gocritic // false positive - C and unsafe are different packages

	"github.com/ethpandaops/xatu-sidecar/pkg/processor"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"
)

// Global instances.
var (
	//nolint:gochecknoglobals // Used by FFI
	log logrus.FieldLogger
	//nolint:gochecknoglobals // Used by FFI
	handler *processor.Handler
)

type Config struct {
	LogLevel *string `yaml:"log_level,omitempty"`
	// MetricsAddr, when set, serves the library's Prometheus metrics (the
	// xatu_processor_* output metrics) at http://<MetricsAddr>/metrics. The
	// host client's own metrics endpoint does not include them.
	MetricsAddr string            `yaml:"metrics_addr,omitempty"`
	Processor   *processor.Config `yaml:"processor"`
}

var errUnsetEnvVar = errors.New("config references unset or empty environment variables")

var envVarPattern = regexp.MustCompile(`\$\{([^}:]+)(?::-([^}]*))?\}`)

// decodeConfig parses data, expands placeholders in scalar values (not
// mapping keys) and decodes the result into out. A ${VAR} without a default
// whose VAR is unset or empty is an error. A ${VAR:-default} uses the default
// when VAR is unset or empty.
func decodeConfig(data []byte, out any) error {
	if !bytes.Contains(data, []byte("${")) {
		return yaml.Unmarshal(data, out)
	}

	var doc yaml.Node

	err := yaml.Unmarshal(data, &doc)
	if err != nil {
		return err
	}

	var missing []string

	expandNode(&doc, &missing)

	if len(missing) > 0 {
		return fmt.Errorf("%w: %s", errUnsetEnvVar, strings.Join(missing, ", "))
	}

	return doc.Decode(out)
}

func expandNode(n *yaml.Node, missing *[]string) {
	switch n.Kind {
	case yaml.ScalarNode:
		expanded := expandEnvVars(n.Value, missing)
		if expanded == n.Value {
			return
		}

		n.Value = expanded

		// The parser tagged the placeholder !!str; clearing the tag lets an
		// unquoted value resolve to int, bool, etc. as if written in the file.
		// A value that would resolve to null stays a string instead of
		// silently decoding as empty.
		if n.Style == 0 {
			n.Tag = ""

			if n.ShortTag() == "!!null" {
				n.Tag = "!!str"
			}
		}
	case yaml.MappingNode:
		for i := 1; i < len(n.Content); i += 2 {
			expandNode(n.Content[i], missing)
		}
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, c := range n.Content {
			expandNode(c, missing)
		}
	case yaml.AliasNode:
		// An alias decodes its anchor's node, which is expanded where it is defined.
	}
}

func expandEnvVars(value string, missing *[]string) string {
	return envVarPattern.ReplaceAllStringFunc(value, func(match string) string {
		parts := envVarPattern.FindStringSubmatchIndex(match)
		name := match[parts[2]:parts[3]]

		if v := os.Getenv(name); v != "" {
			return v
		}

		if parts[4] >= 0 {
			return match[parts[4]:parts[5]]
		}

		if !slices.Contains(*missing, name) {
			*missing = append(*missing, name)
		}

		return ""
	})
}

//export Init
func Init(configJSON *byte) int32 {
	l := logrus.New()
	log = l.WithField("namespace", "xatu")

	// Parse configuration
	if configJSON == nil {
		log.Error("No configuration provided")
		return -1
	}

	goConfigData := C.GoString((*C.char)(unsafe.Pointer(configJSON)))

	var config *Config

	err := decodeConfig([]byte(goConfigData), &config)
	if err != nil {
		log.WithError(err).Error("Failed to parse configuration")
		return -1
	}

	// Set log level if provided
	if config.LogLevel != nil {
		switch *config.LogLevel {
		case "trace":
			l.SetLevel(logrus.TraceLevel)
		case "debug":
			l.SetLevel(logrus.DebugLevel)
		case "info":
			l.SetLevel(logrus.InfoLevel)
		case "warn", "warning":
			l.SetLevel(logrus.WarnLevel)
		case "error":
			l.SetLevel(logrus.ErrorLevel)
		default:
			l.SetLevel(logrus.InfoLevel)
		}
	}

	// Set default NTP server if not specified
	if config.Processor.NTPServer == "" {
		config.Processor.NTPServer = "time.google.com"
	}

	handler, err = processor.NewHandler(context.Background(), log, config.Processor)
	if err != nil {
		log.WithError(err).Error("Failed to create processor handler")

		return -1
	}

	err = handler.Start(context.Background())
	if err != nil {
		log.WithError(err).Error("Failed to start handler")
		return -1
	}

	if config.MetricsAddr != "" {
		startMetricsServer(config.MetricsAddr)
	}

	return 0
}

func startMetricsServer(addr string) {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())

	server := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}

	go func() {
		log.WithField("addr", addr).Info("Serving metrics")

		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.WithError(err).WithField("addr", addr).Error("Metrics server stopped")
		}
	}()
}

//export SendEventBatch
func SendEventBatch(events *byte) int32 {
	defer func() {
		if r := recover(); r != nil {
			log.WithField("panic", r).Error("Recovered from panic in SendEventBatch")
		}
	}()

	if handler == nil {
		log.Error("not initialized")

		return -1
	}

	if events == nil {
		log.Error("events is nil")

		return -2
	}

	// Parse JSON array of events
	goEventsData := C.GoString((*C.char)(unsafe.Pointer(events)))

	jsonLen := len(goEventsData)

	if jsonLen == 0 {
		log.Error("Empty JSON data")

		return -2
	}

	var rawEvents []json.RawMessage
	err := json.Unmarshal([]byte(goEventsData), &rawEvents)
	if err != nil {
		log.WithError(err).WithField("json_length", jsonLen).Error("Failed to parse events array")

		return -2
	}

	log.WithField("batch_size", len(rawEvents)).Debug("Processing event batch")

	// Process each event in the batch
	for i, rawEvent := range rawEvents {
		// First get the event type
		var eventTypeData struct {
			EventType processor.EventType `json:"event_type"`
		}

		err := json.Unmarshal(rawEvent, &eventTypeData)
		if err != nil {
			log.WithError(err).WithField("event_index", i).Error("Failed to parse event type")

			continue
		}

		err = handler.HandleRawEvent(context.Background(), rawEvent, eventTypeData.EventType)
		if err != nil {
			log.WithError(err).WithField("event_index", i).Error("Failed to handle event")

			continue
		}
	}

	return 0
}

//export Shutdown
func Shutdown() {
	log.Info("shutdown")

	if handler != nil {
		if err := handler.Stop(context.Background()); err != nil {
			log.WithError(err).Error("Failed to stop handler")
		}
	}
}

func main() {} // Required for building
