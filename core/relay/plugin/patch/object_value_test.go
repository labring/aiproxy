package patch_test

import (
	"testing"

	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/plugin/patch"
	"github.com/stretchr/testify/require"
)

func TestSetOperationWithObjectValueKeepsBodyStable(t *testing.T) {
	plugin := patch.NewPatchPlugin()
	config := &patch.Config{
		UserPatches: []patch.PatchRule{
			{
				Operations: []patch.PatchOperation{
					{
						Op:  patch.OpSet,
						Key: "response_format",
						Value: map[string]any{
							"type": "json_schema",
							"json_schema": map[string]any{
								"name":   "out",
								"strict": true,
								"schema": map[string]any{
									"type": "object",
									"properties": map[string]any{
										"a": map[string]any{"type": "string"},
										"b": map[string]any{"type": "string"},
									},
								},
							},
						},
					},
				},
			},
		},
	}
	input := []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`)

	var first []byte

	for i := range 30 {
		output, _, err := plugin.ApplyPatches(input, &meta.Meta{ActualModel: "m"}, config)
		require.NoError(t, err)

		if i == 0 {
			first = output
		}

		require.Equal(t, first, output, "patch %d", i+1)
	}

	require.Contains(
		t,
		string(first),
		`"response_format":{"json_schema":{"name":"out","schema":{"properties":{"a":{"type":"string"},"b":{"type":"string"}},"type":"object"},"strict":true},"type":"json_schema"}`,
	)
}
