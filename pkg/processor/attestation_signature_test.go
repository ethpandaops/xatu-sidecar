package processor

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAttestationSignatureIsSentWhenEnabled(t *testing.T) {
	signature := "0x" + strings.Repeat("ab", 96)

	for _, tc := range []struct {
		name    string
		enabled bool
		want    string
	}{
		{name: "off by default"},
		{name: "on", enabled: true, want: signature},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler, sink := newTestHandler(t)
			if tc.enabled {
				handler.Config.AttestationSignatures = true
			}

			slot, _, err := handler.wallclock.Now()
			if err != nil {
				t.Fatal(err)
			}

			raw, err := json.Marshal(map[string]any{
				"event_type": "ATTESTATION", "timestamp_ms": time.Now().UnixMilli(), "slot": slot.Number(),
				"committee_index": 51, "attester_index": 1596248, "peer_id": "16Uiu2HAmPeer", "message_id": "vote",
				"topic":     "/eth2/5ad30129/beacon_attestation_51/ssz_snappy",
				"signature": signature,
			})
			if err != nil {
				t.Fatal(err)
			}

			if err := handler.HandleRawEvent(context.Background(), raw, EventTypeAttestation); err != nil {
				t.Fatal(err)
			}

			if len(sink.events) != 1 {
				t.Fatalf("got %d events, want 1", len(sink.events))
			}

			if got := sink.events[0].GetLibp2PTraceGossipsubBeaconAttestation().GetSignature(); got != tc.want {
				t.Fatalf("signature=%q, want %q", got, tc.want)
			}
		})
	}
}
