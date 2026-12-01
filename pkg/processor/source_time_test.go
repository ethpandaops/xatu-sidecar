package processor

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/ethpandaops/xatu/pkg/proto/xatu"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	"testing"
	"time"
)

func TestSourceClockIdentityAndPresence(t *testing.T) {
	h, _ := newTestHandler(t)
	h.id = uuid.New()
	require.Nil(t, h.sourceTime(nil))
	zero := int64(0)
	source := h.sourceTime(&zero)
	require.Equal(t, xatu.SourceTime_EXTERNAL_UNKNOWN, source.Basis)
	require.Empty(t, source.ProcessId)
	require.Empty(t, source.HostId)
	require.Equal(t, int64(0), source.OriginalDateTime.AsTime().UnixNano())
	require.Equal(t, uint64(1000000), source.PrecisionNs.Value)
	h.Config.SourceClock = &SourceClockConfig{Basis: sourceSystemWall, SameProcess: true, HostID: "vm-host"}
	source = h.sourceTime(&zero)
	require.Equal(t, h.id.String(), source.ProcessId)
	require.Equal(t, "process:"+h.id.String(), source.ClockId)
	require.Equal(t, "vm-host", source.HostId)
	h.Config.SourceClock = &SourceClockConfig{Basis: sourceSystemWall, ClockID: "remote-clock", ProcessID: "remote-process", HostID: "remote-host"}
	source = h.sourceTime(&zero)
	require.Equal(t, "remote-process", source.ProcessId)
	require.NotEqual(t, h.id.String(), source.ProcessId)
	require.Equal(t, "remote-host", source.HostId)
	h.Config.SourceClock.HostID = "changed"
	require.Equal(t, "remote-host", source.HostId)
	require.Error(t, (&SourceClockConfig{Basis: "ntp_corrected_but_claimed_raw"}).Validate())
}

func TestSourceTimeExactCorrectionFromMillisecondInput(t *testing.T) {
	for _, delta := range []time.Duration{-1234567, 0, 1234567} {
		t.Run(delta.String(), func(t *testing.T) {
			h, sink := newTestHandler(t)
			h.Config.SourceClock = &SourceClockConfig{Basis: sourceSystemWall, SameProcess: true}
			h.clockDrift.Store(int64(delta))
			raw := time.Now().Truncate(time.Millisecond)
			slot, _, err := h.wallclock.Now()
			require.NoError(t, err)
			data, err := json.Marshal(map[string]any{"timestamp_ms": raw.UnixMilli(), "slot": slot.Number(), "block_root": "0x01", "message_id": "source-test"})
			require.NoError(t, err)
			require.NoError(t, h.HandleRawEvent(context.Background(), data, EventTypeBeaconBlock))
			require.Len(t, sink.events, 1)
			e := sink.events[0].Event
			require.Equal(t, raw.UnixNano(), e.SourceTime.OriginalDateTime.AsTime().UnixNano())
			require.Equal(t, delta, e.DateTime.AsTime().Sub(e.SourceTime.OriginalDateTime.AsTime()))
			h.clockDrift.Store(9876543)
			require.Equal(t, delta, e.DateTime.AsTime().Sub(e.SourceTime.OriginalDateTime.AsTime()))
			require.Equal(t, uint64(1000000), e.SourceTime.PrecisionNs.Value)
		})
	}
}

func TestSourceClockJSONConfigCompatibility(t *testing.T) {
	// Init receives JSON through YAML decoding; use the exact camel-case keys
	// emitted by the additive Dimhouse config and preserve old omission behavior.
	var old Config
	require.NoError(t, json.Unmarshal([]byte(`{"name":"old"}`), &old))
	require.Nil(t, old.SourceClock)
	var declared Config
	require.NoError(t, yaml.Unmarshal([]byte(`{"name":"new","sourceClock":{"basis":"system_wall","sameProcess":true,"hostId":"actual-host"}}`), &declared))
	require.NotNil(t, declared.SourceClock)
	require.Equal(t, sourceSystemWall, declared.SourceClock.Basis)
	require.True(t, declared.SourceClock.SameProcess)
	require.Equal(t, "actual-host", declared.SourceClock.HostID)
}

func TestSourceTimeConcurrentCorrectionSnapshot(t *testing.T) {
	h, sink := newTestHandler(t)
	h.Config.SourceClock = &SourceClockConfig{Basis: sourceSystemWall, SameProcess: true}
	const first = time.Duration(-1234567)
	const second = time.Duration(7654321)
	h.clockDrift.Store(int64(first))
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				h.clockDrift.Store(int64(first))
				h.clockDrift.Store(int64(second))
			}
		}
	}()
	defer func() { close(stop); <-done }()
	raw := time.Now().Truncate(time.Millisecond)
	slot, _, err := h.wallclock.Now()
	require.NoError(t, err)
	for i := 0; i < 50; i++ {
		data, err := json.Marshal(map[string]any{"timestamp_ms": raw.UnixMilli(), "slot": slot.Number(), "block_root": fmt.Sprintf("0x%064x", i), "message_id": fmt.Sprint(i)})
		require.NoError(t, err)
		require.NoError(t, h.HandleRawEvent(context.Background(), data, EventTypeBeaconBlock))
	}
	require.Len(t, sink.events, 50)
	for _, event := range sink.events {
		original := event.Event.SourceTime.OriginalDateTime.AsTime()
		require.Equal(t, raw.UnixNano(), original.UnixNano())
		delta := event.Event.DateTime.AsTime().Sub(original)
		require.True(t, delta == first || delta == second, "torn or doubled correction: %s", delta)
	}
}
