package patch_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/labring/aiproxy/core/relay/plugin/patch"
	"github.com/stretchr/testify/require"
)

func TestArrayOperationsEditTheStoredArray(t *testing.T) {
	t.Parallel()

	for _, op := range []patch.OperationType{patch.OpAppend, patch.OpPrepend} {
		t.Run(string(op), func(t *testing.T) {
			t.Parallel()

			for _, tc := range []struct {
				name      string
				key       string
				value     any
				body      string
				appended  string
				prepended string
			}{
				{
					name:      "existing array",
					key:       "stop",
					value:     "STOP",
					body:      `{"model":"m","stop":["END"]}`,
					appended:  `{"model":"m","stop":["END","STOP"]}`,
					prepended: `{"model":"m","stop":["STOP","END"]}`,
				},
				{
					name:      "nested key",
					key:       "metadata.labels",
					value:     "b",
					body:      `{"metadata":{"labels":["a"]}}`,
					appended:  `{"metadata":{"labels":["a","b"]}}`,
					prepended: `{"metadata":{"labels":["b","a"]}}`,
				},
				{
					name:      "missing key",
					key:       "stop_sequences",
					value:     "END",
					body:      `{"model":"m"}`,
					appended:  `{"model":"m","stop_sequences":["END"]}`,
					prepended: `{"model":"m","stop_sequences":["END"]}`,
				},
				{
					name:      "object value",
					key:       "messages",
					value:     map[string]any{"role": "system", "content": "x"},
					body:      `{"messages":[{"role":"user","content":"hi"}]}`,
					appended:  `{"messages":[{"role":"user","content":"hi"},{"role":"system","content":"x"}]}`,
					prepended: `{"messages":[{"role":"system","content":"x"},{"role":"user","content":"hi"}]}`,
				},
				{
					name:      "array value",
					key:       "nested",
					value:     []any{"a", 1, true},
					body:      `{"nested":[]}`,
					appended:  `{"nested":[["a",1,true]]}`,
					prepended: `{"nested":[["a",1,true]]}`,
				},
				{
					name:  "keeps existing elements",
					key:   "a",
					value: "first",
					body:  `{"a":[{"k":"v\"\n\u00e9","n":-1.5e3,"arr":[1,{"x":null}]},"s \u0142\ud83d\ude00",null,true],"z":1}`,
					appended: `{"a":[{"k":"v\"\n\u00e9","n":-1.5e3,"arr":[1,{"x":null}]},"s \u0142\ud83d\ude00",` +
						`null,true,"first"],"z":1}`,
					prepended: `{"a":["first",{"k":"v\"\n\u00e9","n":-1.5e3,"arr":[1,{"x":null}]},"s \u0142\ud83d\ude00",` +
						`null,true],"z":1}`,
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()

					config := &patch.Config{
						UserPatches: []patch.PatchRule{{Operations: []patch.PatchOperation{{
							Op:    op,
							Key:   tc.key,
							Value: tc.value,
						}}}},
					}

					out, modified, err := patch.NewPatchPlugin().ApplyPatches(
						[]byte(tc.body),
						&meta.Meta{ActualModel: "m"},
						config,
					)
					require.NoError(t, err)
					require.True(t, modified)

					want := tc.appended
					if op == patch.OpPrepend {
						want = tc.prepended
					}

					require.JSONEq(t, want, string(out))
				})
			}
		})
	}
}

func TestArrayOperationsLeaveBodyUntouched(t *testing.T) {
	t.Parallel()

	for _, op := range []patch.OperationType{patch.OpAppend, patch.OpPrepend} {
		for _, tc := range []struct {
			name  string
			key   string
			value any
			body  string
		}{
			{
				name:  "key holds no array",
				key:   "stop",
				value: "END",
				body:  `{"model":"m","stop":"END"}`,
			},
			{
				name:  "value cannot be encoded",
				key:   "stop",
				value: make(chan int),
				body:  `{"model":"m","stop":["END"]}`,
			},
		} {
			t.Run(string(op)+"/"+tc.name, func(t *testing.T) {
				t.Parallel()

				config := &patch.Config{
					UserPatches: []patch.PatchRule{{Operations: []patch.PatchOperation{{
						Op:    op,
						Key:   tc.key,
						Value: tc.value,
					}}}},
				}

				body := []byte(tc.body)

				out, modified, err := patch.NewPatchPlugin().ApplyPatches(
					body,
					&meta.Meta{ActualModel: "m"},
					config,
				)
				require.NoError(t, err)
				require.False(t, modified)
				require.Equal(t, body, out)
			})
		}
	}
}

func TestLazyArrayOperationEditsTheStoredArray(t *testing.T) {
	t.Parallel()

	m := meta.NewMeta(nil, mode.ChatCompletions, "m", coremodel.ModelConfig{})
	patch.AddLazyPatch(m, patch.PatchOperation{Op: patch.OpAppend, Key: "stop", Value: "STOP"})

	out, modified, err := patch.NewPatchPlugin().ApplyPatches(
		[]byte(`{"model":"m","stop":["END"]}`),
		m,
		&patch.Config{},
	)
	require.NoError(t, err)
	require.True(t, modified)
	require.JSONEq(t, `{"model":"m","stop":["END","STOP"]}`, string(out))
}

// The array of a large body is stored in several chunks, and every element
// has to survive the edit.
func TestArrayOperationsOnLargeArray(t *testing.T) {
	t.Parallel()

	const count = 300

	var body strings.Builder

	body.WriteString(`{"stop":[`)

	for i := range count {
		if i > 0 {
			body.WriteString(",")
		}

		fmt.Fprintf(&body, `{"i":%d,"s":"x %d"}`, i, i)
	}

	body.WriteString(`]}`)

	for _, op := range []patch.OperationType{patch.OpAppend, patch.OpPrepend} {
		t.Run(string(op), func(t *testing.T) {
			t.Parallel()

			config := &patch.Config{
				UserPatches: []patch.PatchRule{{Operations: []patch.PatchOperation{{
					Op:    op,
					Key:   "stop",
					Value: "STOP",
				}}}},
			}

			out, modified, err := patch.NewPatchPlugin().ApplyPatches(
				[]byte(body.String()),
				&meta.Meta{ActualModel: "m"},
				config,
			)
			require.NoError(t, err)
			require.True(t, modified)

			var got struct {
				Stop []json.RawMessage `json:"stop"`
			}

			require.NoError(t, json.Unmarshal(out, &got))
			require.Len(t, got.Stop, count+1)

			if op == patch.OpPrepend {
				require.JSONEq(t, `"STOP"`, string(got.Stop[0]))

				got.Stop = got.Stop[1:]
			} else {
				require.JSONEq(t, `"STOP"`, string(got.Stop[count]))
			}

			var element struct {
				I int `json:"i"`
			}

			require.NoError(t, json.Unmarshal(got.Stop[0], &element))
			require.Equal(t, 0, element.I)

			require.NoError(t, json.Unmarshal(got.Stop[count-1], &element))
			require.Equal(t, count-1, element.I)
		})
	}
}
