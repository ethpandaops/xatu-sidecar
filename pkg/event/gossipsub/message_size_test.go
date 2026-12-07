package gossipsub

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/ethpandaops/xatu/v2/pkg/proto/xatu"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

type messageSizes interface {
	proto.Message
	GetMessageSize() *wrapperspb.UInt32Value
	GetMessageSizeCompressed() *wrapperspb.UInt32Value
	GetMessageSizeUncompressed() *wrapperspb.UInt32Value
	GetMessageSizeSource() *wrapperspb.StringValue
}

func TestMessageSizeFields(t *testing.T) {
	cases := []struct {
		name         string
		fields       string
		compressed   *wrapperspb.UInt32Value
		uncompressed *wrapperspb.UInt32Value
		source       *wrapperspb.StringValue
	}{
		{name: "older producer"},
		{
			name:         "snappy cache",
			fields:       `,"message_size_compressed":20,"message_size_uncompressed":100,"message_size_source":"snappy_cache"`,
			compressed:   wrapperspb.UInt32(20),
			uncompressed: wrapperspb.UInt32(100),
			source:       wrapperspb.String("snappy_cache"),
		},
		{
			name:         "decompressed fallback",
			fields:       `,"message_size_uncompressed":100,"message_size_source":"decompressed_fallback"`,
			uncompressed: wrapperspb.UInt32(100),
			source:       wrapperspb.String("decompressed_fallback"),
		},
		{
			name:         "measured zero",
			fields:       `,"message_size_compressed":0,"message_size_uncompressed":0,"message_size_source":"snappy_cache"`,
			compressed:   wrapperspb.UInt32(0),
			uncompressed: wrapperspb.UInt32(0),
			source:       wrapperspb.String("snappy_cache"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPartialFixture(t)
			input := []byte(fmt.Sprintf(`{"timestamp_ms":%d,"slot":1000,"message_size":123%s}`, f.now.UnixMilli(), tc.fields))
			timestamp := f.now

			events := map[string]func() (messageSizes, error){
				"beacon_block": func() (messageSizes, error) {
					var raw RawBeaconBlock
					if err := json.Unmarshal(input, &raw); err != nil {
						return nil, err
					}

					return NewBeaconBlock(f.log, &raw, 0, f.wallclock, nil, &xatu.ClientMeta{}).getAdditionalData(context.Background(), timestamp)
				},
				"aggregate_and_proof": func() (messageSizes, error) {
					var raw RawAggregateAndProof
					if err := json.Unmarshal(input, &raw); err != nil {
						return nil, err
					}

					return NewAggregateAndProof(f.log, &raw, 0, f.wallclock, nil, &xatu.ClientMeta{}).getAdditionalData(context.Background(), timestamp)
				},
				"execution_payload_envelope": func() (messageSizes, error) {
					var raw RawExecutionPayloadEnvelope
					if err := json.Unmarshal(input, &raw); err != nil {
						return nil, err
					}

					return NewExecutionPayloadEnvelope(f.log, &raw, 0, f.wallclock, nil, &xatu.ClientMeta{}).getAdditionalData(context.Background(), timestamp)
				},
			}

			for name, build := range events {
				t.Run(name, func(t *testing.T) {
					extra, err := build()
					if err != nil {
						t.Fatal(err)
					}

					wire, err := proto.Marshal(extra)
					if err != nil {
						t.Fatal(err)
					}

					decoded, ok := extra.ProtoReflect().New().Interface().(messageSizes)
					if !ok {
						t.Fatal("decoded message lacks size getters")
					}

					if err = proto.Unmarshal(wire, decoded); err != nil {
						t.Fatal(err)
					}

					if got := decoded.GetMessageSize().GetValue(); got != 123 {
						t.Fatalf("message_size = %d, want 123", got)
					}

					for field, pair := range map[string][2]proto.Message{
						"message_size_compressed":   {tc.compressed, decoded.GetMessageSizeCompressed()},
						"message_size_uncompressed": {tc.uncompressed, decoded.GetMessageSizeUncompressed()},
						"message_size_source":       {tc.source, decoded.GetMessageSizeSource()},
					} {
						if !proto.Equal(pair[0], pair[1]) {
							t.Fatalf("%s = %v, want %v", field, pair[1], pair[0])
						}
					}
				})
			}
		})
	}
}
