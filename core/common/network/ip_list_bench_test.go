package network_test

import (
	"fmt"
	"testing"

	"github.com/labring/aiproxy/core/common/network"
)

func BenchmarkIPListContains(b *testing.B) {
	entries := make([]string, 0, 20)
	for i := range 10 {
		entries = append(entries, fmt.Sprintf("203.0.113.%d", i+1))
	}

	for i := range 10 {
		entries = append(entries, fmt.Sprintf("198.51.%d.0/24", i+1))
	}

	list := network.ParseIPList(entries)

	// The request path pays this while no list is configured.
	b.Run("empty list", func(b *testing.B) {
		empty := network.ParseIPList(nil)

		b.ReportAllocs()

		for b.Loop() {
			empty.Contains("192.0.2.1")
		}
	})

	// Every address and range is looked at before the answer.
	b.Run("20 entries, not listed", func(b *testing.B) {
		b.ReportAllocs()

		for b.Loop() {
			list.Contains("192.0.2.1")
		}
	})

	b.Run("20 entries, in a range", func(b *testing.B) {
		b.ReportAllocs()

		for b.Loop() {
			list.Contains("198.51.7.9")
		}
	})
}
