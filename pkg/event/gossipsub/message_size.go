package gossipsub

import "google.golang.org/protobuf/types/known/wrapperspb"

func optionalUInt32(value *uint32) *wrapperspb.UInt32Value {
	if value == nil {
		return nil
	}

	return wrapperspb.UInt32(*value)
}
