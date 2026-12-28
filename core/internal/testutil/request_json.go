package testutil

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Request bodies whose tool schemas, tool arguments and tool responses hold
// several keys, so a conversion that re-encodes them as Go maps shows up as
// output that differs between identical requests.
const (
	OpenAIToolRequestJSON = `{
	"model":"example-model",
	"messages":[
		{"role":"system","content":"You are helpful."},
		{"role":"user","content":"Look up a place."},
		{"role":"assistant","content":null,"tool_calls":[{"id":"call_example","type":"function","function":{"name":"lookup",
			"arguments":"{\"zone\":\"north\",\"area\":{\"west\":2,\"east\":1}}"}}]},
		{"role":"tool","tool_call_id":"call_example","content":"Found it."}
	],
	"tools":[{"type":"function","function":{"name":"lookup","description":"Find a place","parameters":{
		"type":"object","properties":{
			"zone":{"type":"string","description":"zone name"},
			"area":{"type":"object","properties":{"west":{"type":"number"},"east":{"type":"number"},"north":{"type":"number"},"south":{"type":"number"}}},
			"limit":{"type":"integer"},"offset":{"type":"integer"},"mode":{"type":"string"}
		},"required":["zone"]}}}],
	"tool_choice":{"type":"function","function":{"name":"lookup"}},
	"metadata":{"user_id":"u1","tags":{"x":1,"y":2}}
}`

	GeminiToolRequestJSON = `{
	"systemInstruction":{"parts":[{"text":"You are helpful."}]},
	"contents":[
		{"role":"user","parts":[{"text":"Look up a place."}]},
		{"role":"model","parts":[{"functionCall":{"name":"lookup","args":{"zone":"north","area":{"west":2,"east":1}}}}]},
		{"role":"user","parts":[{"functionResponse":{"name":"lookup","response":{"zone":"north","found":true,"rank":3}}}]}
	],
	"tools":[{"functionDeclarations":[{"name":"lookup","description":"Find a place","parameters":{
		"type":"OBJECT","properties":{
			"zone":{"type":"STRING","description":"zone name"},
			"area":{"type":"OBJECT","properties":{"west":{"type":"NUMBER"},"east":{"type":"NUMBER"},"north":{"type":"NUMBER"},"south":{"type":"NUMBER"}}},
			"limit":{"type":"INTEGER"},"offset":{"type":"INTEGER"},"mode":{"type":"STRING"}
		}}}]}],
	"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["lookup"]}}
}`

	// Sorted encodings of the fixtures above, as the Claude format carries them.
	StableToolInput    = `"input":{"area":{"east":1,"west":2},"zone":"north"}`
	StableToolResponse = `"content":"{\"found\":true,\"rank\":3,\"zone\":\"north\"}"`
	StableToolSchema   = `"properties":{"area":{"properties":{"east":{"type":"number"},"north":{"type":"number"},"south":{"type":"number"},"west":{"type":"number"}},"type":"object"},"limit":{"type":"integer"},"mode":{"type":"string"},"offset":{"type":"integer"},"zone":{"description":"zone name","type":"string"}}`
)

// NewJSONRequest returns a POST request carrying the given JSON body.
func NewJSONRequest(t *testing.T, path, body string) *http.Request {
	t.Helper()

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		path,
		strings.NewReader(body),
	)
	req.Header.Set("Content-Type", "application/json")

	return req
}

// RequireStableRequestJSON runs convert 30 times and requires every run to
// return the same bytes: a body that changes between identical requests
// defeats the upstream prompt cache. It returns the stable body.
func RequireStableRequestJSON(
	t *testing.T,
	convert func() ([]byte, error),
) string {
	t.Helper()

	var first string

	for i := range 30 {
		body, err := convert()
		require.NoError(t, err)

		if i == 0 {
			first = string(body)
		}

		require.Equal(t, first, string(body), "conversion %d", i+1)
	}

	return first
}
