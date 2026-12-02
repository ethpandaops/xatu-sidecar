package gossipsub

import (
	"github.com/ethpandaops/xatu/pkg/proto/xatu"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// MessageSizeProvenance describes payload lengths, not wire/RPC framing.
// Pointers preserve measured zero versus unknown. Never infer from MessageSize.
type MessageSizeProvenance struct {
	CompressedBytes   *uint32 `json:"compressed_bytes,omitempty"`
	UncompressedBytes *uint32 `json:"uncompressed_bytes,omitempty"`
	Source            string  `json:"source"`
}

// Proto preserves source claims without inventing lengths for legacy producers.
func (s *MessageSizeProvenance) Proto() *xatu.GossipMessageSize {
	if s == nil {
		return nil
	}
	out := &xatu.GossipMessageSize{Source: s.Source}
	if s.CompressedBytes != nil {
		out.CompressedBytes = wrapperspb.UInt32(*s.CompressedBytes)
	}
	if s.UncompressedBytes != nil {
		out.UncompressedBytes = wrapperspb.UInt32(*s.UncompressedBytes)
	}
	return out
}
