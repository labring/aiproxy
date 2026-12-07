package common

import (
	"encoding/hex"

	"github.com/google/uuid"
	"github.com/labring/aiproxy/core/common/conv"
)

func ShortUUID() string {
	var buf [32]byte

	bytes := uuid.New()
	hex.Encode(buf[:], bytes[:])

	return conv.BytesToString(buf[:])
}

// NonNil returns the elements of a slice that are not nil. A slice without a
// nil element is returned as is.
func NonNil[T any](items []*T) []*T {
	for _, item := range items {
		if item == nil {
			kept := make([]*T, 0, len(items))
			for _, item := range items {
				if item != nil {
					kept = append(kept, item)
				}
			}

			return kept
		}
	}

	return items
}
