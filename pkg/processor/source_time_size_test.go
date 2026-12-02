package processor

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/ethpandaops/xatu/pkg/proto/xatu"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

type sizeMetadata interface {
	GetMessageSize() *wrapperspb.UInt32Value
	GetMessageSizeCompressed() *wrapperspb.UInt32Value
	GetMessageSizeUncompressed() *wrapperspb.UInt32Value
	GetMessageSizeSource() *wrapperspb.StringValue
}

// Exercise the merged timestamp and size changes through the real handler and
// exported wire record, not only either decorator in isolation.
func TestSourceTimeAndSizeProvenanceTogether(t *testing.T) {
	for _, eventType := range []EventType{EventTypeBeaconBlock, EventTypeAggregateAndProof, EventTypeExecutionPayloadEnvelope} {
		for _, measured := range []bool{false, true} {
			t.Run(string(eventType)+map[bool]string{false: "/unknown-size", true: "/zero-size"}[measured], func(t *testing.T) {
				h, sink := newTestHandler(t)
				h.Config.SourceClock = &SourceClockConfig{Basis: sourceSystemWall, SameProcess: true, HostID: "source-host"}
				const drift = -1234567 * time.Nanosecond
				h.clockDrift.Store(int64(drift))
				now := time.Now().Truncate(time.Millisecond)
				slot, _, err := h.wallclock.Now()
				require.NoError(t, err)
				input := map[string]any{
					"timestamp_ms": now.UnixMilli(), "slot": slot.Number(),
					"message_id": "merged-source-size", "block_root": "0x01", "message_size": 123,
					"committee_index": 11, "original_data_index": 0,
				}
				if measured {
					input["message_size_compressed"] = 0
					input["message_size_uncompressed"] = 456
					input["message_size_source"] = "snappy_cache"
				}
				raw, err := json.Marshal(input)
				require.NoError(t, err)
				require.NoError(t, h.HandleRawEvent(context.Background(), raw, eventType))
				require.Len(t, sink.events, 1)
				wire, err := proto.Marshal(sink.events[0])
				require.NoError(t, err)
				decoded := new(xatu.DecoratedEvent)
				require.NoError(t, decoded.UnmarshalVT(wire))
				require.Equal(t, now.UnixNano(), decoded.GetEvent().GetSourceTime().GetOriginalDateTime().AsTime().UnixNano())
				require.Equal(t, now.Add(drift).UnixNano(), decoded.GetEvent().GetDateTime().AsTime().UnixNano())
				require.Equal(t, "source-host", decoded.GetEvent().GetSourceTime().GetHostId())
				require.Equal(t, h.id.String(), decoded.GetEvent().GetSourceTime().GetProcessId())
				var sizes sizeMetadata
				switch eventType { //nolint:exhaustive // Only the three size-bearing families in the test table are exercised.
				case EventTypeBeaconBlock:
					sizes = decoded.GetMeta().GetClient().GetLibp2PTraceGossipsubBeaconBlock()
				case EventTypeAggregateAndProof:
					sizes = decoded.GetMeta().GetClient().GetLibp2PTraceGossipsubAggregateAndProof()
					data := decoded.GetLibp2PTraceGossipsubAggregateAndProof().GetMessage().GetAggregate().GetData()
					require.NotNil(t, data.GetOriginalDataIndex())
					require.Zero(t, data.GetOriginalDataIndex().GetValue())
					require.Equal(t, uint64(11), data.GetIndex().GetValue())
				case EventTypeExecutionPayloadEnvelope:
					sizes = decoded.GetMeta().GetClient().GetLibp2PTraceGossipsubExecutionPayloadEnvelope()
				}
				require.Equal(t, uint32(123), sizes.GetMessageSize().GetValue())
				if measured {
					require.NotNil(t, sizes.GetMessageSizeCompressed())
					require.Zero(t, sizes.GetMessageSizeCompressed().GetValue())
					require.Equal(t, uint32(456), sizes.GetMessageSizeUncompressed().GetValue())
					require.Equal(t, "snappy_cache", sizes.GetMessageSizeSource().GetValue())
				} else {
					require.Nil(t, sizes.GetMessageSizeCompressed())
					require.Nil(t, sizes.GetMessageSizeUncompressed())
					require.Nil(t, sizes.GetMessageSizeSource())
				}
			})
		}
	}
}
