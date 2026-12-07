package processor

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/ethpandaops/xatu/v2/pkg/proto/xatu"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestAggregateOriginalDataIndex(t *testing.T) {
	tests := []struct {
		name    string
		present bool
		value   any
		want    *uint64
	}{
		{name: "old producer or pre Gloas"},
		{name: "explicit null", present: true},
		{name: "zero vote", present: true, value: uint64(0), want: aggregateIndexPointer(0)},
		{name: "one vote", present: true, value: uint64(1), want: aggregateIndexPointer(1)},
		{name: "malformed vote preserved", present: true, value: uint64(2), want: aggregateIndexPointer(2)},
		{name: "full uint64 preserved", present: true, value: uint64(math.MaxUint64), want: aggregateIndexPointer(math.MaxUint64)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			handler, sink := newTestHandler(t)
			slot, _, err := handler.wallclock.Now()
			if err != nil {
				t.Fatal(err)
			}
			input := map[string]any{
				"event_type":   "AGGREGATE_AND_PROOF",
				"timestamp_ms": time.Now().UnixMilli(), "slot": slot.Number(),
				"committee_index": uint64(11), "aggregator_index": uint64(88),
				"peer_id": "16Uiu2HAmAggregatePeer", "message_id": "aggregate-vote",
				"topic":                 "/eth2/aabbccdd/beacon_aggregate_and_proof/ssz_snappy",
				"attestation_data_root": "0x01", "source_epoch": uint64(1), "target_epoch": uint64(2),
				"source_root": "0x02", "target_root": "0x03", "aggregation_bits": "0x07",
			}
			if tc.present {
				input["original_data_index"] = tc.value
			}
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			if err := handler.HandleRawEvent(context.Background(), raw, EventTypeAggregateAndProof); err != nil {
				t.Fatal(err)
			}
			if len(sink.events) != 1 {
				t.Fatalf("got %d events, want 1", len(sink.events))
			}

			for _, format := range []string{"protobuf", "vt", "json"} {
				t.Run(format, func(t *testing.T) {
					decoded := new(xatu.DecoratedEvent)
					var encoded []byte
					var marshalErr, unmarshalErr error
					switch format {
					case "protobuf":
						encoded, marshalErr = proto.Marshal(sink.events[0])
						unmarshalErr = proto.Unmarshal(encoded, decoded)
					case "vt":
						encoded, marshalErr = sink.events[0].MarshalVT()
						unmarshalErr = decoded.UnmarshalVT(encoded)
					case "json":
						encoded, marshalErr = protojson.Marshal(sink.events[0])
						unmarshalErr = protojson.Unmarshal(encoded, decoded)
					}
					if marshalErr != nil || unmarshalErr != nil {
						t.Fatalf("roundtrip: marshal=%v unmarshal=%v", marshalErr, unmarshalErr)
					}
					data := decoded.GetLibp2PTraceGossipsubAggregateAndProof().GetMessage().GetAggregate().GetData()
					if got := data.GetIndex().GetValue(); got != 11 {
						t.Fatalf("committee index=%d, want 11", got)
					}
					got := data.GetOriginalDataIndex()
					if tc.want == nil {
						if got != nil {
							t.Fatalf("missing vote became %d", got.GetValue())
						}
					} else if got == nil || got.GetValue() != *tc.want {
						t.Fatalf("original index=%v, want %d", got, *tc.want)
					}
				})
			}
		})
	}
}

func aggregateIndexPointer(value uint64) *uint64 { return &value }
