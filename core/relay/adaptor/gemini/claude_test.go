package gemini_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/smartystreets/goconvey/convey"
	"github.com/stretchr/testify/require"
)

func TestClaudeHandler(t *testing.T) {
	convey.Convey("ClaudeHandler", t, func() {
		convey.Convey("should handle thinking with signature", func() {
			meta := &meta.Meta{
				OriginModel: "claude-3-5-sonnet-20240620",
			}

			response := &relaymodel.GeminiChatResponse{
				Candidates: []*relaymodel.GeminiChatCandidate{
					{
						Content: relaymodel.GeminiChatContent{
							Parts: []*relaymodel.GeminiPart{
								{
									Text:             "Thinking process...",
									Thought:          true,
									ThoughtSignature: "signature_123",
								},
								{
									Text: "Final answer",
								},
							},
						},
						FinishReason: "STOP",
					},
				},
			}

			respBody, err := json.Marshal(response)
			convey.So(err, convey.ShouldBeNil)

			httpResp := &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(respBody)),
			}

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request, _ = http.NewRequestWithContext(
				context.Background(),
				http.MethodPost,
				"/",
				nil,
			)

			usage, handlerErr := gemini.ClaudeHandler(meta, c, httpResp)
			convey.So(handlerErr, convey.ShouldBeNil)
			convey.So(usage, convey.ShouldNotBeNil)

			var claudeResponse relaymodel.ClaudeResponse

			err = json.Unmarshal(w.Body.Bytes(), &claudeResponse)
			convey.So(err, convey.ShouldBeNil)

			convey.So(len(claudeResponse.Content), convey.ShouldEqual, 2)

			// Check thinking block
			convey.So(claudeResponse.Content[0].Type, convey.ShouldEqual, "thinking")
			convey.So(claudeResponse.Content[0].Thinking, convey.ShouldEqual, "Thinking process...")
			convey.So(claudeResponse.Content[0].Signature, convey.ShouldEqual, "signature_123")

			// Check text block
			convey.So(claudeResponse.Content[1].Type, convey.ShouldEqual, "text")
			convey.So(claudeResponse.Content[1].Text, convey.ShouldEqual, "Final answer")
		})

		convey.Convey("should handle tool call with signature", func() {
			meta := &meta.Meta{
				OriginModel: "claude-3-5-sonnet-20240620",
			}

			response := &relaymodel.GeminiChatResponse{
				Candidates: []*relaymodel.GeminiChatCandidate{
					{
						Content: relaymodel.GeminiChatContent{
							Parts: []*relaymodel.GeminiPart{
								{
									FunctionCall: &relaymodel.GeminiFunctionCall{
										Name: "get_weather",
										Args: map[string]any{"location": "London"},
									},
									ThoughtSignature: "tool_signature_456",
								},
							},
						},
						FinishReason: "TOOL_CALLS",
					},
				},
			}

			respBody, err := json.Marshal(response)
			convey.So(err, convey.ShouldBeNil)

			httpResp := &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(respBody)),
			}

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request, _ = http.NewRequestWithContext(
				context.Background(),
				http.MethodPost,
				"/",
				nil,
			)

			usage, handlerErr := gemini.ClaudeHandler(meta, c, httpResp)
			convey.So(handlerErr, convey.ShouldBeNil)
			convey.So(usage, convey.ShouldNotBeNil)

			var claudeResponse relaymodel.ClaudeResponse

			err = json.Unmarshal(w.Body.Bytes(), &claudeResponse)
			convey.So(err, convey.ShouldBeNil)

			convey.So(len(claudeResponse.Content), convey.ShouldEqual, 1)

			// Check tool use block
			convey.So(
				claudeResponse.Content[0].Type,
				convey.ShouldEqual,
				relaymodel.ClaudeContentTypeToolUse,
			)
			convey.So(claudeResponse.Content[0].Name, convey.ShouldEqual, "get_weather")
			convey.So(claudeResponse.Content[0].Signature, convey.ShouldEqual, "tool_signature_456")
		})
	})
}

// runClaudeStreamHandler converts a Gemini stream of parts to the Anthropic
// format and returns its content block delta and stop events.
func runClaudeStreamHandler(
	t *testing.T,
	parts []*relaymodel.GeminiPart,
) []relaymodel.ClaudeStreamResponse {
	t.Helper()

	response := &relaymodel.GeminiChatResponse{
		Candidates: []*relaymodel.GeminiChatCandidate{
			{
				Content: relaymodel.GeminiChatContent{Parts: parts},
			},
		},
	}

	respData, err := json.Marshal(response)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request, _ = http.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	_, relayErr := gemini.ClaudeStreamHandler(
		&meta.Meta{OriginModel: "claude-3-5-sonnet-20240620"},
		c,
		&http.Response{
			StatusCode: http.StatusOK,
			Body: io.NopCloser(bytes.NewReader(
				[]byte("data: " + string(respData) + "\n\ndata: [DONE]\n\n"),
			)),
		},
	)
	require.Nil(t, relayErr)

	var events []relaymodel.ClaudeStreamResponse

	for line := range strings.SplitSeq(w.Body.String(), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}

		var event relaymodel.ClaudeStreamResponse

		require.NoError(t, json.Unmarshal([]byte(data), &event))

		if event.Type == relaymodel.ClaudeStreamTypeContentBlockDelta ||
			event.Type == relaymodel.ClaudeStreamTypeContentBlockStop {
			events = append(events, event)
		}
	}

	return events
}

func TestClaudeStreamHandler(t *testing.T) {
	thinkingDelta := relaymodel.ClaudeStreamResponse{
		Type:  relaymodel.ClaudeStreamTypeContentBlockDelta,
		Index: 0,
		Delta: &relaymodel.ClaudeDelta{
			Type:     relaymodel.ClaudeDeltaTypeThinkingDelta,
			Thinking: "Thinking process...",
		},
	}
	thinkingSignature := relaymodel.ClaudeStreamResponse{
		Type:  relaymodel.ClaudeStreamTypeContentBlockDelta,
		Index: 0,
		Delta: &relaymodel.ClaudeDelta{
			Type:      "signature_delta",
			Signature: "signature_stream_123",
		},
	}
	thinkingStop := relaymodel.ClaudeStreamResponse{
		Type:  relaymodel.ClaudeStreamTypeContentBlockStop,
		Index: 0,
	}

	convey.Convey("ClaudeStreamHandler", t, func() {
		convey.Convey("should handle thinking with signature in stream", func() {
			events := runClaudeStreamHandler(t, []*relaymodel.GeminiPart{
				{
					Text:             "Thinking process...",
					Thought:          true,
					ThoughtSignature: "signature_stream_123",
				},
			})

			convey.So(events, convey.ShouldResemble, []relaymodel.ClaudeStreamResponse{
				thinkingDelta, thinkingSignature, thinkingStop,
			})
		})

		convey.Convey("should close the thinking block with its signature first", func() {
			events := runClaudeStreamHandler(t, []*relaymodel.GeminiPart{
				{
					Text:             "Thinking process...",
					Thought:          true,
					ThoughtSignature: "signature_stream_123",
				},
				{Text: "Final answer"},
			})

			convey.So(events, convey.ShouldResemble, []relaymodel.ClaudeStreamResponse{
				thinkingDelta, thinkingSignature, thinkingStop,
				{
					Type:  relaymodel.ClaudeStreamTypeContentBlockDelta,
					Index: 1,
					Delta: &relaymodel.ClaudeDelta{
						Type: relaymodel.ClaudeDeltaTypeTextDelta,
						Text: "Final answer",
					},
				},
				{Type: relaymodel.ClaudeStreamTypeContentBlockStop, Index: 1},
			})
		})
	})
}

func TestConvertClaudeRequest_DisableAutoImageURLToBase64(t *testing.T) {
	channel := &model.Channel{
		Configs: model.ChannelConfigs{
			"disable_auto_image_url_to_base64": true,
		},
	}
	meta := meta.NewMeta(channel, 0, "gemini-1.5-pro", model.ModelConfig{})

	reqBody := relaymodel.ClaudeAnyContentRequest{
		Model: "gemini-1.5-pro",
		Messages: []relaymodel.ClaudeAnyContentMessage{
			{
				Role: relaymodel.RoleUser,
				Content: []relaymodel.ClaudeContent{
					{
						Type: relaymodel.ClaudeContentTypeImage,
						Source: &relaymodel.ClaudeImageSource{
							Type: relaymodel.ClaudeImageSourceTypeURL,
							URL:  "https://example.com/test.png",
						},
					},
				},
			},
		},
	}

	data, err := json.Marshal(reqBody)
	require.NoError(t, err)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		bytes.NewReader(data),
	)

	result, err := gemini.ConvertClaudeRequest(meta, req)
	require.NoError(t, err)

	body, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest
	require.NoError(t, json.Unmarshal(body, &geminiReq))
	require.Len(t, geminiReq.Contents, 1)
	require.Len(t, geminiReq.Contents[0].Parts, 1)
	require.Nil(t, geminiReq.Contents[0].Parts[0].InlineData)
	require.NotNil(t, geminiReq.Contents[0].Parts[0].FileData)
	require.Equal(
		t,
		"https://example.com/test.png",
		geminiReq.Contents[0].Parts[0].FileData.FileURI,
	)
	require.Equal(t, "", geminiReq.Contents[0].Parts[0].FileData.MimeType)
}

func TestConvertClaudeRequest_TemperatureAndTopPAreForwarded(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(channel, 0, "gemini-1.5-pro", model.ModelConfig{})

	temperature := 0.3
	topP := 0.8
	reqBody := relaymodel.ClaudeAnyContentRequest{
		Model:       "gemini-1.5-pro",
		Temperature: &temperature,
		TopP:        &topP,
		TopK:        40,
		Messages: []relaymodel.ClaudeAnyContentMessage{
			{
				Role:    relaymodel.RoleUser,
				Content: "Hello",
			},
		},
	}

	data, err := json.Marshal(reqBody)
	require.NoError(t, err)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		bytes.NewReader(data),
	)

	result, err := gemini.ConvertClaudeRequest(meta, req)
	require.NoError(t, err)

	body, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest
	require.NoError(t, json.Unmarshal(body, &geminiReq))
	require.NotNil(t, geminiReq.GenerationConfig)
	require.NotNil(t, geminiReq.GenerationConfig.Temperature)
	require.NotNil(t, geminiReq.GenerationConfig.TopP)
	require.InDelta(t, 0.3, *geminiReq.GenerationConfig.Temperature, 1e-9)
	require.InDelta(t, 0.8, *geminiReq.GenerationConfig.TopP, 1e-9)
	require.InDelta(t, 40, geminiReq.GenerationConfig.TopK, 1e-9)
}

func TestClaudeHandlerUsageFromGeminiMetadata(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := `{"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"STOP"}],
"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":80,"candidatesTokenCount":10,"thoughtsTokenCount":7,"totalTokenCount":117}}`
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader([]byte(body))),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1/messages",
		nil,
	)

	result, handlerErr := gemini.ClaudeHandler(
		&meta.Meta{OriginModel: "gemini-2.5-pro"},
		c,
		resp,
	)
	require.Nil(t, handlerErr)

	require.EqualValues(t, 100, result.Usage.InputTokens)
	require.EqualValues(t, 80, result.Usage.CachedTokens)
	require.EqualValues(t, 17, result.Usage.OutputTokens)
	require.EqualValues(t, 7, result.Usage.ReasoningTokens)
	require.EqualValues(t, 117, result.Usage.TotalTokens)

	// promptTokenCount includes the cached tokens, which Claude reports apart
	var claudeResp relaymodel.ClaudeResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &claudeResp))
	require.EqualValues(t, 20, claudeResp.Usage.InputTokens)
	require.EqualValues(t, 80, claudeResp.Usage.CacheReadInputTokens)
	// output_tokens covers the answer and the thoughts
	require.EqualValues(t, 17, claudeResp.Usage.OutputTokens)
}

func TestClaudeStreamHandlerCachedUsageNotDoubleCounted(t *testing.T) {
	gin.SetMode(gin.TestMode)

	stream := strings.Join([]string{
		`data: {"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"index":0}]}`,
		`data: {"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"STOP","index":0}],` +
			`"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":80,` +
			`"candidatesTokenCount":10,"totalTokenCount":110}}`,
		"",
	}, "\n\n")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader([]byte(stream))),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		nil,
	)

	_, handlerErr := gemini.ClaudeStreamHandler(&meta.Meta{OriginModel: "gemini-2.5-pro"}, c, resp)
	require.Nil(t, handlerErr)

	var delta relaymodel.ClaudeStreamResponse
	for line := range strings.SplitSeq(w.Body.String(), "\n") {
		if strings.Contains(line, `"type":"message_delta"`) {
			require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &delta))
		}
	}

	require.NotNil(t, delta.Usage)
	require.EqualValues(t, 20, *delta.Usage.InputTokens)
	require.EqualValues(t, 80, *delta.Usage.CacheReadInputTokens)
	require.EqualValues(t, 10, *delta.Usage.OutputTokens)
}

func TestConvertClaudeRequest_ToolChoiceNone(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(channel, 0, "gemini-2.5-pro", model.ModelConfig{})
	reqBody := map[string]any{
		"model": "gemini-2.5-pro",
		"tools": []map[string]any{
			{"name": "get_weather", "input_schema": map[string]any{"type": "object"}},
		},
		"tool_choice": map[string]any{"type": "none"},
		"messages":    []map[string]any{{"role": "user", "content": "Hello"}},
	}

	data, err := json.Marshal(reqBody)
	require.NoError(t, err)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		bytes.NewReader(data),
	)

	result, err := gemini.ConvertClaudeRequest(meta, req)
	require.NoError(t, err)

	body, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest
	require.NoError(t, json.Unmarshal(body, &geminiReq))
	require.NotNil(t, geminiReq.ToolConfig)
	require.Equal(
		t,
		relaymodel.GeminiFunctionCallingModeNone,
		geminiReq.ToolConfig.FunctionCallingConfig.Mode,
	)
}

func TestConvertClaudeRequestJSONStability(t *testing.T) {
	const request = `{
		"max_tokens":256,
		"messages":[
			{"role":"user","content":"Look up a place."},
			{"role":"assistant","content":[{"type":"tool_use","id":"tool_example","name":"lookup",
				"input":{"zone":"<north>&","area":{"west":2,"east":1}}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool_example","content":"Found it."}]}
		],
		"tools":[{"name":"lookup","input_schema":{"type":"object","properties":{
			"zone":{"type":"string","description":"<north>&"},
			"area":{"type":"object","properties":{"west":{"type":"number"},"east":{"type":"number"}}}
		}}}],
		"tool_choice":{"type":"tool","name":"lookup"}
	}`

	var first string

	for i := range 30 {
		req := httptest.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"/v1/messages",
			strings.NewReader(request),
		)
		req.Header.Set("Content-Type", "application/json")
		result, err := gemini.ConvertClaudeRequest(&meta.Meta{ActualModel: "example"}, req)
		require.NoError(t, err)

		body, err := io.ReadAll(result.Body)
		require.NoError(t, err)

		if i == 0 {
			first = string(body)
		}

		require.Equal(t, first, string(body), "conversion %d", i+1)
	}

	require.Contains(
		t,
		first,
		`"properties":{"area":{"properties":{"east":{"type":"number"},"west":{"type":"number"}},"type":"object"},"zone":{"description":"<north>&","type":"string"}}`,
	)
	require.Contains(
		t,
		first,
		`"functionCall":{"args":{"area":{"east":1,"west":2},"zone":"<north>&"},"name":"lookup"}`,
	)
	require.Contains(
		t,
		first,
		`"functionCallingConfig":{"mode":"ANY","allowedFunctionNames":["lookup"]}`,
	)
}
