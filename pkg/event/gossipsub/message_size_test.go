package gossipsub

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/ethpandaops/xatu/pkg/proto/xatu"
	"google.golang.org/protobuf/proto"
)

func TestMessageSizeProvenance(t *testing.T) {
	cases := []struct {
		name, field              string
		compressed, uncompressed *uint32
		source                   string
	}{
		{name: "legacy"},
		{"cache_hit", `,"message_size_provenance":{"compressed_bytes":20,"uncompressed_bytes":100,"source":"snappy_cache"}`, ptrSize(20), ptrSize(100), "snappy_cache"},
		{"cache_miss", `,"message_size_provenance":{"uncompressed_bytes":100,"source":"decompressed_fallback"}`, nil, ptrSize(100), "decompressed_fallback"},
		{"known_zero", `,"message_size_provenance":{"compressed_bytes":0,"uncompressed_bytes":0,"source":"snappy_cache"}`, ptrSize(0), ptrSize(0), "snappy_cache"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPartialFixture(t)
			input := []byte(fmt.Sprintf(`{"timestamp_ms":%d,"slot":1000,"message_size":123%s}`, f.now.UnixMilli(), tc.field))
			t.Run("beacon_block", func(t *testing.T) {
				var raw RawBeaconBlock
				if err := json.Unmarshal(input, &raw); err != nil {
					t.Fatal(err)
				}
				event := NewBeaconBlock(f.log, &raw, 0, f.wallclock, nil, &xatu.ClientMeta{})
				extra, err := event.getAdditionalData(context.Background(), time.UnixMilli(raw.TimestampMs))
				if err != nil {
					t.Fatal(err)
				}
				wire, err := proto.Marshal(extra)
				if err != nil {
					t.Fatal(err)
				}
				decoded := new(xatu.ClientMeta_AdditionalLibP2PTraceGossipSubBeaconBlockData)
				if err = proto.Unmarshal(wire, decoded); err != nil {
					t.Fatal(err)
				}
				if decoded.MessageSize.GetValue() != 123 {
					t.Fatal("legacy size changed")
				}
				sizes := decoded.MessageSizeProvenance
				if (sizes != nil) != (tc.field != "") {
					t.Fatal("provenance presence changed")
				}
				if (sizes.GetCompressedBytes() != nil) != (tc.compressed != nil) {
					t.Fatal("compressed presence changed")
				}
				if tc.compressed != nil && sizes.GetCompressedBytes().Value != *tc.compressed {
					t.Fatal("compressed value changed")
				}
				if (sizes.GetUncompressedBytes() != nil) != (tc.uncompressed != nil) {
					t.Fatal("uncompressed presence changed")
				}
				if tc.uncompressed != nil && sizes.GetUncompressedBytes().Value != *tc.uncompressed {
					t.Fatal("uncompressed value changed")
				}
				if sizes.GetSource() != tc.source {
					t.Fatal("source changed")
				}
			})
			t.Run("aggregate_and_proof", func(t *testing.T) {
				var raw RawAggregateAndProof
				if err := json.Unmarshal(input, &raw); err != nil {
					t.Fatal(err)
				}
				event := NewAggregateAndProof(f.log, &raw, 0, f.wallclock, nil, &xatu.ClientMeta{})
				extra, err := event.getAdditionalData(context.Background(), time.UnixMilli(raw.TimestampMs))
				if err != nil {
					t.Fatal(err)
				}
				wire, err := proto.Marshal(extra)
				if err != nil {
					t.Fatal(err)
				}
				decoded := new(xatu.ClientMeta_AdditionalLibP2PTraceGossipSubAggregateAndProofData)
				if err = proto.Unmarshal(wire, decoded); err != nil {
					t.Fatal(err)
				}
				if decoded.MessageSize.GetValue() != 123 {
					t.Fatal("legacy size changed")
				}
				sizes := decoded.MessageSizeProvenance
				if (sizes != nil) != (tc.field != "") {
					t.Fatal("provenance presence changed")
				}
				if (sizes.GetCompressedBytes() != nil) != (tc.compressed != nil) {
					t.Fatal("compressed presence changed")
				}
				if tc.compressed != nil && sizes.GetCompressedBytes().Value != *tc.compressed {
					t.Fatal("compressed value changed")
				}
				if (sizes.GetUncompressedBytes() != nil) != (tc.uncompressed != nil) {
					t.Fatal("uncompressed presence changed")
				}
				if tc.uncompressed != nil && sizes.GetUncompressedBytes().Value != *tc.uncompressed {
					t.Fatal("uncompressed value changed")
				}
				if sizes.GetSource() != tc.source {
					t.Fatal("source changed")
				}
			})
			t.Run("execution_payload_envelope", func(t *testing.T) {
				var raw RawExecutionPayloadEnvelope
				if err := json.Unmarshal(input, &raw); err != nil {
					t.Fatal(err)
				}
				event := NewExecutionPayloadEnvelope(f.log, &raw, 0, f.wallclock, nil, &xatu.ClientMeta{})
				extra, err := event.getAdditionalData(context.Background(), time.UnixMilli(raw.TimestampMs))
				if err != nil {
					t.Fatal(err)
				}
				wire, err := proto.Marshal(extra)
				if err != nil {
					t.Fatal(err)
				}
				decoded := new(xatu.ClientMeta_AdditionalLibP2PTraceGossipSubExecutionPayloadEnvelopeData)
				if err = proto.Unmarshal(wire, decoded); err != nil {
					t.Fatal(err)
				}
				if decoded.MessageSize.GetValue() != 123 {
					t.Fatal("legacy size changed")
				}
				sizes := decoded.MessageSizeProvenance
				if (sizes != nil) != (tc.field != "") {
					t.Fatal("provenance presence changed")
				}
				if (sizes.GetCompressedBytes() != nil) != (tc.compressed != nil) {
					t.Fatal("compressed presence changed")
				}
				if tc.compressed != nil && sizes.GetCompressedBytes().Value != *tc.compressed {
					t.Fatal("compressed value changed")
				}
				if (sizes.GetUncompressedBytes() != nil) != (tc.uncompressed != nil) {
					t.Fatal("uncompressed presence changed")
				}
				if tc.uncompressed != nil && sizes.GetUncompressedBytes().Value != *tc.uncompressed {
					t.Fatal("uncompressed value changed")
				}
				if sizes.GetSource() != tc.source {
					t.Fatal("source changed")
				}
			})
		})
	}
}
func ptrSize(v uint32) *uint32 { return &v }
