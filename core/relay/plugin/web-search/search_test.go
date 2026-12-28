package websearch_test

import (
	"slices"
	"strconv"
	"testing"

	"github.com/bytedance/sonic"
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
		root, err := websearch.ParseSearchBody([]byte(body))
		require.NoError(t, err)

		output, err := websearch.RewriteSearchBody(&root, 2, "RESULTS")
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
		{"messages is an object", `{"messages":{"role":"user","content":"hi"}}`},
		{"index out of range", `{"messages":[{"role":"user","content":"hi"}]}`},
		{"message is a string", `{"messages":["hi"]}`},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			root, err := websearch.ParseSearchBody([]byte(tc.body))
			require.NoError(t, err)

			_, err = websearch.RewriteSearchBody(&root, 1, "RESULTS")
			require.Error(t, err)
		})
	}
}

// legacySearchTarget is the map-based decision the plugin made before it read
// the request from the AST. It must agree with searchTarget on every request.
func legacySearchTarget(body string, forceSearch bool) (int, string, string) {
	var chatRequest map[string]any
	if err := sonic.UnmarshalString(body, &chatRequest); err != nil {
		return 0, "", "unmarshal failed"
	}

	webSearchOptions, hasWebSearchOptions := chatRequest["web_search_options"].(map[string]any)
	if !forceSearch && !hasWebSearchOptions {
		return 0, "", "no web_search_options and forceSearch=false"
	}

	if webSearchEnable, ok := webSearchOptions["enable"].(bool); ok && !webSearchEnable {
		return 0, "", "web_search_options.enable=false"
	}

	messages, ok := chatRequest["messages"].([]any)
	if !ok || len(messages) == 0 {
		return 0, "", "no messages in request"
	}

	for i, v := range slices.Backward(messages) {
		msg, ok := v.(map[string]any)
		if !ok {
			continue
		}

		if role, ok := msg["role"].(string); ok && role == "user" {
			if content, ok := msg["content"].(string); ok {
				return i, content, ""
			}

			return i, "", "empty user query"
		}
	}

	return -1, "", "empty user query"
}

func TestSearchTargetMatchesMapBasedDecision(t *testing.T) {
	const messages = `[
		{"role":"system","content":"sys"},
		{"role":"user","content":"first question"},
		{"role":"assistant","content":"answer"},
		"not an object",
		{"role":123,"content":"numeric role"},
		{"role":null,"content":"null role"},
		{"role":"user","content":null},
		{"role":"user","content":42},
		{"role":"user","content":[{"type":"text","text":"parts"}]},
		{"role":"user","content":"last question"}
	]`

	testcases := []struct {
		name        string
		options     string
		messages    string
		forceSearch bool
	}{
		{name: "enable true", options: `,"web_search_options":{"enable":true}`, messages: messages},
		{
			name:     "enable false",
			options:  `,"web_search_options":{"enable":false}`,
			messages: messages,
		},
		{
			name:     "enable is a string",
			options:  `,"web_search_options":{"enable":"false"}`,
			messages: messages,
		},
		{
			name:     "enable is null",
			options:  `,"web_search_options":{"enable":null}`,
			messages: messages,
		},
		{
			name:     "enable is a number",
			options:  `,"web_search_options":{"enable":0}`,
			messages: messages,
		},
		{
			name:     "options without enable",
			options:  `,"web_search_options":{"search_context_size":"low"}`,
			messages: messages,
		},
		{
			name:     "options is not an object",
			options:  `,"web_search_options":true`,
			messages: messages,
		},
		{name: "no options", options: ``, messages: messages},
		{name: "no options forced", options: ``, messages: messages, forceSearch: true},
		{
			name:        "options not object forced",
			options:     `,"web_search_options":"x"`,
			messages:    messages,
			forceSearch: true,
		},
		{name: "no messages", options: `,"web_search_options":{}`, messages: ``},
		{name: "empty messages", options: `,"web_search_options":{}`, messages: `[]`},
		{
			name:     "messages is an object",
			options:  `,"web_search_options":{}`,
			messages: `{"role":"user","content":"hi"}`,
		},
		{
			name:     "only non-user messages",
			options:  `,"web_search_options":{}`,
			messages: `[{"role":"assistant","content":"a"}]`,
		},
		{
			name:     "no user string content",
			options:  `,"web_search_options":{}`,
			messages: `[{"role":"user","content":[{"type":"text","text":"p"}]}]`,
		},
		{
			name:     "only non-object messages",
			options:  `,"web_search_options":{}`,
			messages: `["x", 1, null]`,
		},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"m"` + tc.options
			if tc.messages != "" {
				body += `,"messages":` + tc.messages
			}

			body += `}`

			wantIndex, wantQuery, wantReason := legacySearchTarget(body, tc.forceSearch)

			root, err := websearch.ParseSearchBody([]byte(body))
			require.NoError(t, err)

			index, query, reason := websearch.SearchTarget(&root, tc.forceSearch)
			require.Equal(t, wantIndex, index, "index")
			require.Equal(t, wantQuery, query, "query")
			require.Equal(t, wantReason, reason, "reason")
		})
	}
}

func TestSearchTargetOnLargeBodies(t *testing.T) {
	// A body with many messages and deeply nested tools: the index must still
	// point at the last user message and the query must be exact.
	messages := `[{"role":"system","content":"sys"}`

	for i := range 300 {
		messages += `,{"role":"user","content":"question ` + itoa(
			i,
		) + `"},{"role":"assistant","content":"answer"}`
	}

	messages += `,{"role":"user","content":"final question"}]`
	body := `{"model":"m","web_search_options":{"enable":true},"messages":` + messages + `}`

	wantIndex, _, wantReason := legacySearchTarget(body, false)
	require.Equal(t, "", wantReason)

	root, err := websearch.ParseSearchBody([]byte(body))
	require.NoError(t, err)

	index, query, reason := websearch.SearchTarget(&root, false)
	require.Equal(t, wantIndex, index)
	require.Equal(t, "final question", query)
	require.Equal(t, "", reason)
}

func TestParseSearchBodyMatchesFullDecode(t *testing.T) {
	// The rewrite edits the parsed body, so the parse has to accept exactly
	// what decoding the body into an object accepts.
	testcases := []string{
		`{"a":1}`,
		` {"a":1} `,
		"\t{\"a\":1}\n\r",
		`{"a":1}x`, `{"a":1} {`, `{"a":1}\f`, `{"a":1}\v`, `{"a":1}\u00a0`, `{"a":1}\x00`,
		`\f{"a":1}`, `\v{"a":1}`,
		`{"messages":[`, `{"model":"m","messages":}`, `{"a":1,}`, `{"a":01}`, `{"a":1e}`,
		``, `   `, `[1,2]`, `"str"`, `1`,
	}

	// Decoding null into an object succeeds but leaves it empty, so the legacy
	// plugin fell back at its first lookup; the parse reports it directly.
	_, err := websearch.ParseSearchBody([]byte(`null`))
	require.Error(t, err)

	for _, body := range testcases {
		var decoded map[string]any

		want := sonic.UnmarshalString(body, &decoded) == nil
		_, err := websearch.ParseSearchBody([]byte(body))

		if want {
			require.NoError(t, err, body)
		} else {
			require.Error(t, err, body)
		}
	}
}

func TestSearchTargetRejectsUndecodableQuery(t *testing.T) {
	// An invalid escape in the query makes it unreadable, so the request falls
	// back without searching, as it did when the body was decoded first.
	root, err := websearch.ParseSearchBody([]byte(
		`{"web_search_options":{"enable":true},"messages":[{"role":"user","content":"bad \x escape"}]}`,
	))
	require.NoError(t, err)

	_, _, reason := websearch.SearchTarget(&root, false)
	require.Equal(t, "empty user query", reason)
}

func itoa(i int) string {
	return strconv.Itoa(i)
}
