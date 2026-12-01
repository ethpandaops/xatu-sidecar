package processor

import (
	"context"
	"fmt"
	"time"

	"github.com/ethpandaops/xatu/pkg/proto/xatu"
	"github.com/ethpandaops/xatu/pkg/timestamp"
)

// SourceClockConfig describes the producer's clock, never a remote collector's
// clock. SameProcess is an explicit assertion by an embedding producer such as
// Dimhouse; only then may this handler's process lifetime ID identify the source.
// Configuration is immutable after NewHandler.
type SourceClockConfig struct {
	Basis       string `yaml:"basis"`
	SameProcess bool   `yaml:"sameProcess"`
	ClockID     string `yaml:"clockId"`
	ProcessID   string `yaml:"processId"`
	HostID      string `yaml:"hostId"`
	Capture     string `yaml:"capture"`
}

func (c *SourceClockConfig) Validate() error {
	if c == nil {
		return nil
	}
	switch c.Basis {
	case "", "external_unknown", "system_wall", "derived":
	default:
		return fmt.Errorf("invalid sourceClock basis %q", c.Basis)
	}
	return nil
}

func (h *Handler) sourceTime(ms *int64) *xatu.SourceTime {
	if ms == nil {
		return nil
	}
	identity := timestamp.Identity{Basis: xatu.SourceTime_EXTERNAL_UNKNOWN, PrecisionNs: uint64(time.Millisecond), Capture: "sidecar.timestamp_ms"}
	if c := h.Config.SourceClock; c != nil {
		identity.ClockID, identity.ProcessID, identity.HostID = c.ClockID, c.ProcessID, c.HostID
		if c.Capture != "" {
			identity.Capture = c.Capture
		}
		switch c.Basis {
		case "system_wall":
			identity.Basis = xatu.SourceTime_SYSTEM_WALL
		case "derived":
			identity.Basis = xatu.SourceTime_DERIVED
		}
		if c.SameProcess {
			if identity.ProcessID == "" {
				identity.ProcessID = h.id.String()
			}
			if identity.ClockID == "" {
				identity.ClockID = "process:" + identity.ProcessID
			}
		}
	}
	return timestamp.Source(time.UnixMilli(*ms), identity)
}

func (h *Handler) handleSourceEvent(ctx context.Context, event *xatu.DecoratedEvent, source *xatu.SourceTime) error {
	if event == nil || event.Event == nil {
		return fmt.Errorf("missing decorated event")
	}
	event.Event.SourceTime = source
	if err := timestamp.Validate(event.Event); err != nil {
		return err
	}
	return h.handleNewDecoratedEvent(ctx, event)
}
