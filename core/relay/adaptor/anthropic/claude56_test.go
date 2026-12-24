package anthropic_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaude56OpenAIConversion(t *testing.T) {
	for _, model := range []string{"claude-opus-5-6", "claude-sonnet-5-6"} {
		t.Run(model, func(t *testing.T) {
			for _, effort := range []string{"low", "medium", "high", "xhigh", ""} {
				t.Run(effort, func(t *testing.T) {
					for _, origin := range []string{model, "claude-custom-alias"} {
						t.Run(origin, func(t *testing.T) {
							input := map[string]any{
								"model": origin,
								"messages": []map[string]string{
									{"role": "user", "content": "hello"},
								},
								"max_tokens":  1024,
								"temperature": 0.7,
								"top_p":       0.98,
								"top_k":       40,
								"tools": []map[string]any{
									{"type": "function", "function": map[string]any{
										"name": "example",
										"parameters": map[string]any{
											"type":       "object",
											"properties": map[string]any{},
										},
									}},
								},
								"tool_choice": "auto",
							}
							if effort != "" {
								input["reasoning_effort"] = effort
							}

							data, err := json.Marshal(input)
							require.NoError(t, err)

							req, err := http.NewRequestWithContext(
								t.Context(),
								http.MethodPost,
								"/v1/chat/completions",
								bytes.NewReader(data),
							)
							require.NoError(t, err)

							m := &meta.Meta{
								ActualModel: model,
								OriginModel: origin,
								Mode:        mode.ChatCompletions,
							}
							result, err := (&anthropic.Adaptor{}).ConvertRequest(m, nil, req)
							require.NoError(t, err)

							var out map[string]any
							require.NoError(t, json.NewDecoder(result.Body).Decode(&out))
							assert.Equal(t, model, out["model"])
							assert.Equal(t, float64(1024), out["max_tokens"])
							assert.NotContains(t, out, "temperature")
							assert.NotContains(t, out, "top_p")
							assert.NotContains(t, out, "top_k")
							assert.Equal(t, map[string]any{"type": "auto"}, out["tool_choice"])
							require.Len(t, out["tools"], 1)

							if effort == "" {
								assert.NotContains(t, out, "thinking")
								assert.NotContains(t, out, "output_config")
							} else {
								assert.Equal(t, map[string]any{"type": "adaptive"}, out["thinking"])

								// xhigh maps to max, as on the other adaptive Claude models.
								want := effort
								if want == "xhigh" {
									want = "max"
								}

								assert.Equal(
									t,
									map[string]any{"effort": want},
									out["output_config"],
								)
							}
						})
					}
				})
			}
		})
	}
}

func TestClaude56RejectsForcedToolChoice(t *testing.T) {
	for _, model := range []string{"claude-opus-5-6", "claude-sonnet-5-6"} {
		t.Run(model, func(t *testing.T) {
			for _, choice := range []string{`"required"`, `{"type":"function","function":{"name":"example"}}`} {
				t.Run(choice, func(t *testing.T) {
					input := `{"model":"alias","messages":[{"role":"user","content":"hello"}],"tools":[{"type":"function","function":{"name":"example","parameters":{"type":"object","properties":{}}}}],"tool_choice":` + choice + `}`
					req, err := http.NewRequestWithContext(
						t.Context(),
						http.MethodPost,
						"/v1/chat/completions",
						bytes.NewBufferString(input),
					)
					require.NoError(t, err)

					m := &meta.Meta{
						ActualModel: model,
						OriginModel: "alias",
						Mode:        mode.ChatCompletions,
					}
					_, err = (&anthropic.Adaptor{}).ConvertRequest(m, nil, req)
					require.ErrorContains(t, err, "forced tool")
				})
			}
		})
	}
}

func TestClaude56GeminiConversion(t *testing.T) {
	for _, model := range []string{"claude-opus-5-6", "claude-sonnet-5-6"} {
		t.Run(model, func(t *testing.T) {
			for _, effort := range []string{"LOW", "MEDIUM", "HIGH", "XHIGH", ""} {
				t.Run(effort, func(t *testing.T) {
					config := map[string]any{
						"maxOutputTokens": 1024,
						"temperature":     0.7,
						"topP":            0.98,
					}
					if effort != "" {
						config["thinkingConfig"] = map[string]any{"thinkingLevel": effort}
					}

					input := map[string]any{
						"contents": []map[string]any{
							{"role": "user", "parts": []map[string]string{{"text": "hello"}}},
						},
						"generationConfig": config,
					}
					data, err := json.Marshal(input)
					require.NoError(t, err)

					req, err := http.NewRequestWithContext(
						t.Context(),
						http.MethodPost,
						"/v1beta/models/alias:generateContent",
						bytes.NewReader(data),
					)
					require.NoError(t, err)

					m := &meta.Meta{
						ActualModel: model,
						OriginModel: "claude-custom-alias",
						Mode:        mode.Gemini,
					}
					result, err := (&anthropic.Adaptor{}).ConvertRequest(m, nil, req)
					require.NoError(t, err)

					var out map[string]any
					require.NoError(t, json.NewDecoder(result.Body).Decode(&out))
					assert.Equal(t, model, out["model"])
					assert.Equal(t, float64(1024), out["max_tokens"])
					assert.NotContains(t, out, "temperature")
					assert.NotContains(t, out, "top_p")
					assert.NotContains(t, out, "top_k")

					if effort == "" {
						assert.NotContains(t, out, "thinking")
						assert.NotContains(t, out, "output_config")
					} else {
						assert.Equal(t, map[string]any{"type": "adaptive"}, out["thinking"])

						want := strings.ToLower(effort)
						if want == "xhigh" {
							want = "max"
						}

						assert.Equal(t, map[string]any{"effort": want}, out["output_config"])
					}
				})
			}
		})
	}
}

func TestClaude56GeminiRejectsForcedToolChoice(t *testing.T) {
	for _, model := range []string{"claude-opus-5-6", "claude-sonnet-5-6"} {
		t.Run(model, func(t *testing.T) {
			for _, allowed := range []string{`[]`, `["example"]`} {
				t.Run(allowed, func(t *testing.T) {
					body := `{"contents":[{"role":"user","parts":[{"text":"hello"}]}],"tools":[{"functionDeclarations":[{"name":"example","parameters":{"type":"object","properties":{}}}]}],"toolConfig":{"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":` + allowed + `}}}`
					req, err := http.NewRequestWithContext(
						t.Context(),
						http.MethodPost,
						"/v1beta/models/alias:generateContent",
						bytes.NewBufferString(body),
					)
					require.NoError(t, err)

					m := &meta.Meta{ActualModel: model, OriginModel: "alias", Mode: mode.Gemini}
					_, err = (&anthropic.Adaptor{}).ConvertRequest(m, nil, req)
					require.ErrorContains(t, err, "forced tool")
				})
			}
		})
	}
}

func TestClaude56NativeEffortPreserved(t *testing.T) {
	for _, model := range []string{"claude-opus-5-6", "claude-sonnet-5-6"} {
		t.Run(model, func(t *testing.T) {
			const body = `{"model":"alias","max_tokens":1024,"thinking":{"type":"adaptive"},"output_config":{"effort":"max"},"messages":[{"role":"user","content":"hi"}]}`

			req, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/messages",
				bytes.NewBufferString(body),
			)
			require.NoError(t, err)

			m := &meta.Meta{ActualModel: model, OriginModel: "alias", Mode: mode.Anthropic}
			result, err := (&anthropic.Adaptor{}).ConvertRequest(m, nil, req)
			require.NoError(t, err)

			var out map[string]any
			require.NoError(t, json.NewDecoder(result.Body).Decode(&out))
			assert.Equal(t, model, out["model"])
			assert.Equal(t, map[string]any{"type": "adaptive"}, out["thinking"])
			assert.Equal(t, map[string]any{"effort": "max"}, out["output_config"])
		})
	}
}

func TestClaude56LegacyModelControl(t *testing.T) {
	const body = `{"model":"claude-opus-4-6","max_tokens":1024,"reasoning_effort":"xhigh","messages":[{"role":"user","content":"hi"}]}`

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		bytes.NewBufferString(body),
	)
	require.NoError(t, err)

	m := &meta.Meta{
		ActualModel: "claude-opus-4-6",
		OriginModel: "claude-opus-4-6",
		Mode:        mode.ChatCompletions,
	}
	result, err := (&anthropic.Adaptor{}).ConvertRequest(m, nil, req)
	require.NoError(t, err)

	var out map[string]any
	require.NoError(t, json.NewDecoder(result.Body).Decode(&out))
	assert.Equal(t, float64(1024), out["max_tokens"])
	assert.Equal(t, map[string]any{"type": "adaptive"}, out["thinking"])
	assert.Equal(t, map[string]any{"effort": "max"}, out["output_config"])
}
