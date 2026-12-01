package processor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	//nolint:gosec // only exposed if pprofAddr config is set
	_ "net/http/pprof"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/beevik/ntp"
	"github.com/ethpandaops/ethwallclock"
	"github.com/ethpandaops/xatu-sidecar/pkg/cache"
	"github.com/ethpandaops/xatu-sidecar/pkg/event/gossipsub"
	"github.com/ethpandaops/xatu-sidecar/pkg/version"
	"github.com/ethpandaops/xatu/pkg/output"
	"github.com/ethpandaops/xatu/pkg/proto/xatu"
	"github.com/go-co-op/gocron/v2"
	"github.com/google/uuid"
	"github.com/sirupsen/logrus"
)

const unknown = "unknown"

// Define static errors.
var (
	ErrConfigRequired        = errors.New("config is required")
	ErrFailedCreateWallclock = errors.New("failed to create wallclock")
	ErrUnsupportedEventType  = errors.New("unsupported event type")
)

// Handler processes blockchain events from the sidecar.
type Handler struct {
	sinks          []output.Sink
	Config         *Config
	duplicateCache *cache.DuplicateCache
	blockSlots     *cache.BlockSlotCache
	wallclock      *ethwallclock.EthereumBeaconChain
	summary        *Summary
	log            logrus.FieldLogger
	scheduler      gocron.Scheduler
	id             uuid.UUID
	clockDrift     atomic.Int64
}

// EventType represents the type of blockchain event.
type EventType string

const (
	// EventTypeBeaconBlock represents a beacon block event.
	EventTypeBeaconBlock EventType = "BEACON_BLOCK"
	// EventTypeAttestation represents an attestation event.
	EventTypeAttestation EventType = "ATTESTATION"
	// EventTypeAggregateAndProof represents an aggregate and proof event.
	EventTypeAggregateAndProof EventType = "AGGREGATE_AND_PROOF"
	// EventTypeBlobSidecar represents a blob sidecar event.
	EventTypeBlobSidecar EventType = "BLOB_SIDECAR"
	// EventTypeDataColumnSidecar represents a data column sidecar event.
	EventTypeDataColumnSidecar EventType = "DATA_COLUMN_SIDECAR"
	// EventTypeDataColumnSidecarGloas represents a Gloas-shaped data column sidecar event.
	EventTypeDataColumnSidecarGloas EventType = "DATA_COLUMN_SIDECAR_GLOAS"
	// EventTypeExecutionPayloadEnvelope represents an ePBS execution payload envelope event.
	EventTypeExecutionPayloadEnvelope EventType = "EXECUTION_PAYLOAD_ENVELOPE"
	// EventTypeExecutionPayloadBid represents an ePBS execution payload bid event.
	EventTypeExecutionPayloadBid EventType = "EXECUTION_PAYLOAD_BID"
	// EventTypePayloadAttestationMessage represents an ePBS payload attestation message (PTC vote) event.
	EventTypePayloadAttestationMessage EventType = "PAYLOAD_ATTESTATION_MESSAGE"
	// EventTypeProposerPreferences represents an ePBS proposer preferences event.
	EventTypeProposerPreferences EventType = "PROPOSER_PREFERENCES"
	// EventTypePartialDataColumn represents a gossipsub partial messages extension part on a data column topic.
	EventTypePartialDataColumn EventType = "PARTIAL_DATA_COLUMN"
	// EventTypeDataColumnCompleted represents a custody data column becoming fully available.
	EventTypeDataColumnCompleted EventType = "DATA_COLUMN_COMPLETED"
	// EventTypePartialDataColumnOutcome represents the validation verdict for a received partial data column.
	EventTypePartialDataColumnOutcome EventType = "PARTIAL_DATA_COLUMN_OUTCOME"
)

// decoratedEventSource is a raw client event that can be filtered and decorated for export.
type decoratedEventSource interface {
	ShouldIgnore(ctx context.Context) (bool, error)
	Decorate(ctx context.Context) (*xatu.DecoratedEvent, error)
}

// NewHandler creates a new Handler instance.
func NewHandler(_ context.Context, log logrus.FieldLogger, config *Config) (*Handler, error) {
	entry := log.WithField("module", "processor")
	log = entry

	if config == nil {
		return nil, ErrConfigRequired
	}

	if err := config.Validate(); err != nil {
		return nil, err
	}

	sinks, err := config.CreateSinks(entry)
	if err != nil {
		return nil, err
	}

	wallclock := ethwallclock.NewEthereumBeaconChain(time.Unix(int64(config.Ethereum.GenesisTime), 0), time.Duration(config.Ethereum.SecondsPerSlot)*time.Second, config.Ethereum.SlotsPerEpoch) //nolint:gosec // genesis time won't overflow
	if wallclock == nil {
		return nil, ErrFailedCreateWallclock
	}

	duplicateCache := cache.NewDuplicateCache()
	duplicateCache.Start()

	blockSlots := cache.NewBlockSlotCache()
	blockSlots.Start()

	scheduler, err := gocron.NewScheduler(gocron.WithLocation(time.Local))
	if err != nil {
		return nil, err
	}

	s := &Handler{
		Config:         config,
		sinks:          sinks,
		log:            log,
		duplicateCache: duplicateCache,
		blockSlots:     blockSlots,
		wallclock:      wallclock,
		id:             uuid.New(),
		summary:        NewSummary(log, time.Duration(60)*time.Second),
		scheduler:      scheduler,
	}

	return s, nil
}

// Start initializes and starts the handler.
func (h *Handler) Start(ctx context.Context) error {
	h.log.
		WithField("version", version.Full()).
		WithField("id", h.id.String()).
		Info("Starting xatu-sidecar")

	if err := h.startCrons(ctx); err != nil {
		h.log.WithError(err).Fatal("Failed to start crons")
	}

	for _, sink := range h.sinks {
		h.log.WithField("type", sink.Type()).WithField("name", sink.Name()).Info("Starting sink")

		if err := sink.Start(ctx); err != nil {
			return err
		}
	}

	go h.summary.Start(ctx)

	return nil
}

// HandleRawEvent processes a raw event based on its type.
//
//nolint:gocyclo // This function handles multiple event types in a switch statement
func (h *Handler) HandleRawEvent(ctx context.Context, rawEvent json.RawMessage, eventType EventType) error {
	// Decode only the optional timestamp header in addition to the typed payload.
	// A missing/null timestamp must not become a claimed raw epoch-zero time.
	var sourceHeader struct {
		TimestampMs *int64 `json:"timestamp_ms"`
	}
	if err := json.Unmarshal(rawEvent, &sourceHeader); err != nil {
		return err
	}
	sourceTime := h.sourceTime(sourceHeader.TimestampMs)
	clockDrift := h.currentClockDrift()
	clientMeta := h.createNewClientMeta(ctx, clockDrift)

	switch eventType {
	case EventTypeBeaconBlock:
		var eventData gossipsub.RawBeaconBlock
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		h.blockSlots.Resolve(eventData.BlockRoot, eventData.Slot)

		beaconBlock := gossipsub.NewBeaconBlock(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.GossipsubBeaconBlock, clientMeta)

		ignore, err := beaconBlock.ShouldIgnore(ctx)
		if err != nil {
			return err
		}

		if ignore {
			return nil
		}

		decoratedEvent, err := beaconBlock.Decorate(ctx)
		if err != nil {
			return err
		}

		return h.handleSourceEvent(ctx, decoratedEvent, sourceTime)

	case EventTypeAttestation:
		var eventData gossipsub.RawAttestation
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		attestation := gossipsub.NewAttestation(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.GossipsubAttestation, clientMeta)

		ignore, err := attestation.ShouldIgnore(ctx)
		if err != nil {
			return err
		}

		if ignore {
			return nil
		}

		decoratedEvent, err := attestation.Decorate(ctx)
		if err != nil {
			return err
		}

		return h.handleSourceEvent(ctx, decoratedEvent, sourceTime)

	case EventTypeAggregateAndProof:
		var eventData gossipsub.RawAggregateAndProof
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		aggregateAndProof := gossipsub.NewAggregateAndProof(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.GossipsubAggregateAndProof, clientMeta)

		ignore, err := aggregateAndProof.ShouldIgnore(ctx)
		if err != nil {
			return err
		}

		if ignore {
			return nil
		}

		decoratedEvent, err := aggregateAndProof.Decorate(ctx)
		if err != nil {
			return err
		}

		return h.handleSourceEvent(ctx, decoratedEvent, sourceTime)

	case EventTypeBlobSidecar:
		var eventData gossipsub.RawBlobSidecar
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		blobSidecar := gossipsub.NewBlobSidecar(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.GossipsubBlobSidecar, clientMeta)

		ignore, err := blobSidecar.ShouldIgnore(ctx)
		if err != nil {
			return err
		}

		if ignore {
			return nil
		}

		decoratedEvent, err := blobSidecar.Decorate(ctx)
		if err != nil {
			return err
		}

		return h.handleSourceEvent(ctx, decoratedEvent, sourceTime)

	case EventTypeDataColumnSidecar:
		var eventData gossipsub.RawDataColumnSidecar
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		h.blockSlots.Resolve(eventData.BlockRoot, eventData.Slot)

		dataColumnSidecar := gossipsub.NewDataColumnSidecar(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.GossipsubDataColumnSidecar, clientMeta)

		ignore, err := dataColumnSidecar.ShouldIgnore(ctx)
		if err != nil {
			return err
		}

		if ignore {
			return nil
		}

		decoratedEvent, err := dataColumnSidecar.Decorate(ctx)
		if err != nil {
			return err
		}

		return h.handleSourceEvent(ctx, decoratedEvent, sourceTime)

	case EventTypeDataColumnSidecarGloas:
		var eventData gossipsub.RawDataColumnSidecarGloas
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		h.blockSlots.Resolve(eventData.BlockRoot, eventData.Slot)

		dataColumnSidecarGloas := gossipsub.NewDataColumnSidecarGloas(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.GossipsubDataColumnSidecar, clientMeta)

		ignore, err := dataColumnSidecarGloas.ShouldIgnore(ctx)
		if err != nil {
			return err
		}

		if ignore {
			return nil
		}

		decoratedEvent, err := dataColumnSidecarGloas.Decorate(ctx)
		if err != nil {
			return err
		}

		return h.handleSourceEvent(ctx, decoratedEvent, sourceTime)

	case EventTypeExecutionPayloadEnvelope:
		var eventData gossipsub.RawExecutionPayloadEnvelope
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		envelope := gossipsub.NewExecutionPayloadEnvelope(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.GossipsubExecutionPayloadEnvelope, clientMeta)

		ignore, err := envelope.ShouldIgnore(ctx)
		if err != nil {
			return err
		}

		if ignore {
			return nil
		}

		decoratedEvent, err := envelope.Decorate(ctx)
		if err != nil {
			return err
		}

		return h.handleSourceEvent(ctx, decoratedEvent, sourceTime)

	case EventTypeExecutionPayloadBid:
		var eventData gossipsub.RawExecutionPayloadBid
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		bid := gossipsub.NewExecutionPayloadBid(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.GossipsubExecutionPayloadBid, clientMeta)

		ignore, err := bid.ShouldIgnore(ctx)
		if err != nil {
			return err
		}

		if ignore {
			return nil
		}

		decoratedEvent, err := bid.Decorate(ctx)
		if err != nil {
			return err
		}

		return h.handleSourceEvent(ctx, decoratedEvent, sourceTime)

	case EventTypePayloadAttestationMessage:
		var eventData gossipsub.RawPayloadAttestationMessage
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		payloadAttestation := gossipsub.NewPayloadAttestationMessage(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.GossipsubPayloadAttestationMessage, clientMeta)

		ignore, err := payloadAttestation.ShouldIgnore(ctx)
		if err != nil {
			return err
		}

		if ignore {
			return nil
		}

		decoratedEvent, err := payloadAttestation.Decorate(ctx)
		if err != nil {
			return err
		}

		return h.handleSourceEvent(ctx, decoratedEvent, sourceTime)

	case EventTypeProposerPreferences:
		var eventData gossipsub.RawProposerPreferences
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		preferences := gossipsub.NewProposerPreferences(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.GossipsubProposerPreferences, clientMeta)

		ignore, err := preferences.ShouldIgnore(ctx)
		if err != nil {
			return err
		}

		if ignore {
			return nil
		}

		decoratedEvent, err := preferences.Decorate(ctx)
		if err != nil {
			return err
		}

		return h.handleSourceEvent(ctx, decoratedEvent, sourceTime)

	case EventTypePartialDataColumn:
		var eventData gossipsub.RawPartialDataColumn
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		return h.exportEvent(ctx, sourceTime, gossipsub.NewPartialDataColumn(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.GossipsubPartialDataColumn, h.blockSlots, clientMeta))

	case EventTypeDataColumnCompleted:
		var eventData gossipsub.RawDataColumnCompleted
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		return h.exportEvent(ctx, sourceTime, gossipsub.NewDataColumnCompleted(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.DataColumnCompleted, h.blockSlots, clientMeta))

	case EventTypePartialDataColumnOutcome:
		var eventData gossipsub.RawPartialDataColumnOutcome
		if err := json.Unmarshal(rawEvent, &eventData); err != nil {
			return err
		}

		return h.exportEvent(ctx, sourceTime, gossipsub.NewPartialDataColumnOutcome(h.log, &eventData, clockDrift, h.wallclock, h.duplicateCache.GossipsubPartialDataColumnOutcome, h.blockSlots, clientMeta))

	default:
		return ErrUnsupportedEventType
	}
}

// exportEvent decorates event and sends it to the sinks unless it should be ignored.
func (h *Handler) exportEvent(ctx context.Context, sourceTime *xatu.SourceTime, event decoratedEventSource) error {
	ignore, err := event.ShouldIgnore(ctx)
	if err != nil {
		return err
	}

	if ignore {
		return nil
	}

	decoratedEvent, err := event.Decorate(ctx)
	if err != nil {
		return err
	}

	return h.handleSourceEvent(ctx, decoratedEvent, sourceTime)
}

// currentClockDrift returns the latest NTP clock offset.
func (h *Handler) currentClockDrift() time.Duration {
	return time.Duration(h.clockDrift.Load())
}

// clockDriftMillis returns |drift| in milliseconds, as ClientMeta.clock_drift is unsigned.
func clockDriftMillis(drift time.Duration) uint64 {
	ms := drift.Milliseconds()
	if ms < 0 {
		ms = -ms
	}

	return uint64(ms) //nolint:gosec // ms is non-negative
}

func (h *Handler) createNewClientMeta(_ context.Context, clockDrift time.Duration) *xatu.ClientMeta {
	return &xatu.ClientMeta{
		Name:           h.Config.Name,
		Version:        version.Short(),
		Id:             h.id.String(),
		Implementation: fmt.Sprintf("Xatu Sidecar (%s)", h.Config.Ethereum.Implementation),
		ModuleName:     xatu.ModuleName_SIDECAR,
		Os:             runtime.GOOS,
		ClockDrift:     clockDriftMillis(clockDrift),
		Ethereum: &xatu.ClientMeta_Ethereum{
			Network: &xatu.ClientMeta_Ethereum_Network{
				Name: h.Config.Ethereum.Network.Name,
				Id:   h.Config.Ethereum.Network.ID,
			},
			Execution: &xatu.ClientMeta_Ethereum_Execution{},
			Consensus: &xatu.ClientMeta_Ethereum_Consensus{
				Implementation: h.Config.Client.Name,
				Version:        h.Config.Client.Version,
			},
		},
		Labels: map[string]string{},
	}
}

func (h *Handler) startCrons(ctx context.Context) error {
	if _, err := h.scheduler.NewJob(
		gocron.DurationJob(5*time.Minute),
		gocron.NewTask(
			func(ctx context.Context) {
				if err := h.syncClockDrift(ctx); err != nil {
					h.log.WithError(err).Error("Failed to sync clock drift")
				}
			},
			ctx,
		),
		gocron.WithStartAt(gocron.WithStartImmediately()),
	); err != nil {
		return err
	}

	h.scheduler.Start()

	return nil
}

func (h *Handler) syncClockDrift(_ context.Context) error {
	response, err := ntp.Query(h.Config.NTPServer)
	if err != nil {
		return err
	}

	err = response.Validate()
	if err != nil {
		return err
	}

	drift := response.ClockOffset
	h.clockDrift.Store(int64(drift))

	h.log.WithField("drift", drift).Debug("Updated clock drift")

	if drift > 2*time.Second || drift < -2*time.Second {
		h.log.WithField("drift", drift).Warn("Large clock drift detected, consider configuring an NTP server on your instance")
	}

	return err
}

func (h *Handler) handleNewDecoratedEvent(ctx context.Context, event *xatu.DecoratedEvent) error {
	eventType := event.GetEvent().GetName().String()
	if eventType == "" {
		eventType = unknown
	}

	h.summary.AddEventsExported(1)
	h.summary.AddEventStreamEvents(eventType, 1)

	for _, sink := range h.sinks {
		if err := sink.HandleNewDecoratedEvent(ctx, event); err != nil {
			h.log.
				WithError(err).
				WithField("sink", sink.Type()).
				WithField("event_type", event.GetEvent().GetName()).
				Error("Failed to send event to sink")
		}
	}

	return nil
}

// Stop gracefully shuts down the handler.
func (h *Handler) Stop(ctx context.Context) error {
	for _, sink := range h.sinks {
		if err := sink.Stop(ctx); err != nil {
			return err
		}
	}

	if h.scheduler != nil {
		if err := h.scheduler.Shutdown(); err != nil {
			return err
		}
	}

	if h.wallclock != nil {
		h.wallclock.Stop()
	}

	if h.blockSlots != nil {
		h.blockSlots.Stop()
	}

	return nil
}
