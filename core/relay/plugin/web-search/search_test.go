package websearch_test

import (
	"testing"

	"github.com/labring/aiproxy/core/relay/plugin/web-search"
	"github.com/stretchr/testify/require"
)

func TestRewriteSearchBodyKeepsClientOrder(t *testing.T) {
	// Key orders differ from sorted order on purpose: a body rebuilt from Go
	// maps would reshuffle them on every request, and the large integer would
	// not survive a trip through float64.
	const body = `{"model":"m","stream":true,"web_search_options":{"enable":true,"count":5},"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{"zone":{"type":"string"},"area":{"type":"object","properties":{"west":{"type":"number"},"east":{"type":"number"}}}}}}}],"messages":[{"role":"system","content":"sys"},{"role":"user","content":"weather?"},{"role":"user","content":[{"type":"text","text":"latest?"}]}],"metadata":{"b":1,"a":2},"max_tokens":9007199254740993}`

	const want = `{"model":"m","stream":true,"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object","properties":{"zone":{"type":"string"},"area":{"type":"object","properties":{"west":{"type":"number"},"east":{"type":"number"}}}}}}}],"messages":[{"role":"system","content":"sys"},{"role":"user","content":"weather?"},{"role":"user","content":"RESULTS"}],"metadata":{"b":1,"a":2},"max_tokens":9007199254740993}`

	var first []byte

	for i := range 30 {
		output, err := websearch.RewriteSearchBody([]byte(body), 2, "RESULTS")
		require.NoError(t, err)

		if i == 0 {
			first = output
		}

		require.Equal(t, first, output, "rewrite %d", i+1)
	}

	require.Equal(t, want, string(first))
}

func TestRewriteSearchBodyRejectsMissingMessage(t *testing.T) {
	testcases := []struct {
		name string
		body string
	}{
		{"not json", `{"messages":[`},
		{"no messages", `{"model":"m"}`},
		{"messages is an object", `{"messages":{"role":"user","content":"hi"}}`},
		{"index out of range", `{"messages":[{"role":"user","content":"hi"}]}`},
		{"message is a string", `{"messages":["hi"]}`},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := websearch.RewriteSearchBody([]byte(tc.body), 1, "RESULTS")
			require.Error(t, err)
		})
	}
}
