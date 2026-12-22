package openai_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertClaudeToResponsesRequest(t *testing.T) {
	tests := []struct {
		name             string
		inputRequest     string
		expectedModel    string
		expectedMessages int
		validateContent  bool
	}{
		{
			name: "basic claude request",
			inputRequest: `{
				"model": "gpt-5-codex",
				"messages": [
					{"role": "user", "content": "Hello"}
				],
				"max_tokens": 1024
			}`,
			expectedModel:    "gpt-5-codex",
			expectedMessages: 1,
			validateContent:  true,
		},
		{
			name: "claude request with multiple content blocks",
			inputRequest: `{
				"model": "gpt-5-codex",
				"messages": [
					{
						"role": "user",
						"content": [
							{"type": "text", "text": "First part of message"},
							{"type": "text", "text": "Second part of message"},
							{"type": "text", "text": "Third part of message"}
						]
					}
				],
				"max_tokens": 1024
			}`,
			expectedModel:    "gpt-5-codex",
			expectedMessages: 1,
			validateContent:  true,
		},
		{
			name: "claude request with string system prompt",
			inputRequest: `{
				"model": "gpt-5-codex",
				"system": "You are a helpful assistant.",
				"messages": [{"role": "user", "content": "Hello"}],
				"max_tokens": 1024
			}`,
			expectedModel:    "gpt-5-codex",
			expectedMessages: 2,
			validateContent:  true,
		},
		{
			name: "claude request with system and user messages",
			inputRequest: `{
				"model": "gpt-5-codex",
				"system": [
					{"type": "text", "text": "You are a helpful assistant."}
				],
				"messages": [
					{
						"role": "user",
						"content": [
							{"type": "text", "text": "Hello, how are you?"}
						]
					}
				],
				"max_tokens": 1024
			}`,
			expectedModel:    "gpt-5-codex",
			expectedMessages: 2,
			validateContent:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			httpReq, _ := http.NewRequestWithContext(context.Background(),
				http.MethodPost,
				"/v1/messages",
				bytes.NewReader([]byte(tt.inputRequest)),
			)
			httpReq.Header.Set("Content-Type", "application/json")

			m := &meta.Meta{
				ActualModel: tt.expectedModel,
			}

			result, err := openai.ConvertClaudeToResponsesRequest(m, httpReq)
			require.NoError(t, err)

			var responsesReq relaymodel.CreateResponseRequest

			err = json.NewDecoder(result.Body).Decode(&responsesReq)
			require.NoError(t, err)

			assert.Equal(t, tt.expectedModel, responsesReq.Model)
			assert.NotNil(t, responsesReq.Store)
			assert.False(t, *responsesReq.Store)

			// Verify input structure
			if inputArray, ok := responsesReq.Input.([]any); ok {
				assert.Equal(
					t,
					tt.expectedMessages,
					len(inputArray),
					"Should have expected number of messages",
				)

				// Validate that all messages have content
				if tt.validateContent {
					for i, item := range inputArray {
						inputItem, ok := item.(map[string]any)
						require.True(t, ok, "Input item %d should be a map", i)

						// Every message should have a content field
						content, hasContent := inputItem["content"]
						assert.True(t, hasContent, "Message %d should have content field", i)

						// Content should be a non-empty array
						if contentArray, ok := content.([]any); ok {
							assert.NotEmpty(
								t,
								contentArray,
								"Message %d content should not be empty",
								i,
							)

							// Each content item should have text
							for j, contentItem := range contentArray {
								if contentMap, ok := contentItem.(map[string]any); ok {
									text, hasText := contentMap["text"]
									assert.True(
										t,
										hasText,
										"Message %d content item %d should have text",
										i,
										j,
									)
									assert.NotEmpty(
										t,
										text,
										"Message %d content item %d text should not be empty",
										i,
										j,
									)
								}
							}
						} else {
							t.Errorf(
								"Message %d content is not an array, got type %T",
								i,
								content,
							)
						}
					}
				}
			} else {
				t.Errorf("Input is not an array, got type %T", responsesReq.Input)
			}
		})
	}
}

func TestConvertClaudeRequestSystemPrompt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		system string
		want   string
	}{
		{
			name:   "string",
			system: `"You are a helpful assistant."`,
			want:   "You are a helpful assistant.",
		},
		{
			name: "content blocks",
			system: `[
				{"type":"text","text":"First instruction"},
				{"type":"text","text":"Second instruction"}
			]`,
			want: "First instruction\nSecond instruction",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages",
				strings.NewReader(`{
					"model":"claude",
					"system":`+tt.system+`,
					"messages":[{"role":"user","content":"Hello"}],
					"max_tokens":128,
					"stream":true
				}`),
			)
			req.Header.Set("Content-Type", "application/json")

			result, err := openai.ConvertClaudeRequest(
				&meta.Meta{ActualModel: "upstream-model"},
				req,
			)
			require.NoError(t, err)

			var request relaymodel.GeneralOpenAIRequest

			require.NoError(t, json.NewDecoder(result.Body).Decode(&request))
			require.Len(t, request.Messages, 2)
			assert.Equal(t, relaymodel.RoleSystem, request.Messages[0].Role)
			assert.Equal(t, tt.want, request.Messages[0].Content)
			assert.Equal(t, relaymodel.RoleUser, request.Messages[1].Role)
			assert.Equal(t, "Hello", request.Messages[1].Content)
			assert.Equal(t, "upstream-model", request.Model)
			assert.Equal(t, 128, request.MaxTokens)
			assert.True(t, request.Stream)
		})
	}
}

func TestConvertClaudeToResponsesRequestPreservesImages(t *testing.T) {
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		strings.NewReader(`{
			"model":"gpt-5.6",
			"max_tokens":128,
			"messages":[{
				"role":"user",
				"content":[
					{"type":"text","text":"Describe this image"},
					{"type":"image","source":{"type":"url","url":"https://example.com/image.png"}}
				]
			}]
		}`),
	)
	req.Header.Set("Content-Type", "application/json")

	result, err := openai.ConvertClaudeToResponsesRequest(&meta.Meta{
		ActualModel: "gpt-5.6",
	}, req)
	require.NoError(t, err)

	var responsesReq relaymodel.CreateResponseRequest
	require.NoError(t, json.NewDecoder(result.Body).Decode(&responsesReq))

	items, ok := responsesReq.Input.([]any)
	require.True(t, ok)
	require.Len(t, items, 1)
	item, ok := items[0].(map[string]any)
	require.True(t, ok)
	content, ok := item["content"].([]any)
	require.True(t, ok)
	require.Len(t, content, 2)
	image, ok := content[1].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "input_image", image["type"])
	assert.Equal(t, "https://example.com/image.png", image["image_url"])
}

func TestConvertClaudeRequest_ReasoningEffortCompatibility(t *testing.T) {
	t.Parallel()

	requestJSON := `{
		"model": "claude",
		"messages": [{"role": "user", "content": "Hello"}],
		"max_tokens": 1024,
		"thinking": {"type": "enabled", "budget_tokens": 512}
	}`
	httpReq := httptest.NewRequestWithContext(t.Context(),
		http.MethodPost,
		"/v1/messages",
		bytes.NewReader([]byte(requestJSON)),
	)
	httpReq.Header.Set("Content-Type", "application/json")

	m := &meta.Meta{
		ActualModel: "gpt-5.5",
	}

	result, err := openai.ConvertClaudeRequest(m, httpReq)
	require.NoError(t, err)

	var openAIReq relaymodel.GeneralOpenAIRequest
	require.NoError(t, json.NewDecoder(result.Body).Decode(&openAIReq))
	require.NotNil(t, openAIReq.ReasoningEffort)
	assert.Equal(t, "low", *openAIReq.ReasoningEffort)
}

// top_k is not part of the OpenAI API, so the conversion leaves it out unless
// an upstream that documents it asks for it.
func TestConvertClaudeRequest_TopK(t *testing.T) {
	t.Parallel()

	const requestWithTopK = `{
		"model": "claude",
		"messages": [{"role": "user", "content": "Hello"}],
		"max_tokens": 64,
		"top_k": 40
	}`

	tests := []struct {
		name     string
		body     string
		forward  bool
		wantTopK any
	}{
		{
			name:     "left out by default",
			body:     requestWithTopK,
			wantTopK: nil,
		},
		{
			name:     "forwarded for an upstream that documents it",
			body:     requestWithTopK,
			forward:  true,
			wantTopK: float64(40),
		},
		{
			name: "absent in the Claude request",
			body: `{
				"model": "claude",
				"messages": [{"role": "user", "content": "Hello"}],
				"max_tokens": 64
			}`,
			forward:  true,
			wantTopK: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			httpReq := httptest.NewRequestWithContext(t.Context(),
				http.MethodPost,
				"/v1/messages",
				bytes.NewReader([]byte(tt.body)),
			)
			httpReq.Header.Set("Content-Type", "application/json")

			var hooks []openai.OpenAIRequestHook
			if tt.forward {
				hooks = append(hooks, openai.ForwardClaudeTopK(httpReq))
			}

			m := &meta.Meta{
				ActualModel: "gpt-4o",
			}

			result, err := openai.ConvertClaudeRequest(m, httpReq, hooks...)
			require.NoError(t, err)

			var openAIReq map[string]any
			require.NoError(t, json.NewDecoder(result.Body).Decode(&openAIReq))
			assert.Equal(t, tt.wantTopK, openAIReq["top_k"])
		})
	}
}

func TestConvertClaudeToResponsesRequest_ReasoningEffortCompatibility(t *testing.T) {
	t.Parallel()

	requestJSON := `{
		"model": "claude",
		"messages": [{"role": "user", "content": "Hello"}],
		"max_tokens": 1024,
		"thinking": {"type": "enabled"},
		"output_config": {"effort": "max"}
	}`
	httpReq := httptest.NewRequestWithContext(t.Context(),
		http.MethodPost,
		"/v1/messages",
		bytes.NewReader([]byte(requestJSON)),
	)
	httpReq.Header.Set("Content-Type", "application/json")

	m := &meta.Meta{
		ActualModel: "gpt-5.1",
	}

	result, err := openai.ConvertClaudeToResponsesRequest(m, httpReq)
	require.NoError(t, err)

	var responsesReq relaymodel.CreateResponseRequest
	require.NoError(t, json.NewDecoder(result.Body).Decode(&responsesReq))
	require.NotNil(t, responsesReq.Reasoning)
	require.NotNil(t, responsesReq.Reasoning.Effort)
	assert.Equal(t, "high", *responsesReq.Reasoning.Effort)
}

func TestConvertClaudeToResponsesRequest_WithToolsRequiredField(t *testing.T) {
	tests := []struct {
		name      string
		request   string
		checkFunc func(*testing.T, relaymodel.CreateResponseRequest)
	}{
		{
			name: "claude request with null required field should be removed",
			request: `{
				"model": "gpt-5-codex",
				"messages": [{"role": "user", "content": "Test"}],
				"max_tokens": 1024,
				"tools": [
					{
						"name": "get_weather",
						"description": "Get weather info",
						"input_schema": {
							"type": "object",
							"properties": {
								"location": {"type": "string"}
							},
							"required": null
						}
					}
				]
			}`,
			checkFunc: func(t *testing.T, responsesReq relaymodel.CreateResponseRequest) {
				t.Helper()
				require.Len(t, responsesReq.Tools, 1)
				assert.Equal(t, "get_weather", responsesReq.Tools[0].Name)

				// Check that required field is removed
				if params, ok := responsesReq.Tools[0].Parameters.(map[string]any); ok {
					_, hasRequired := params["required"]
					assert.False(t, hasRequired, "required field should be removed when it's null")
				} else {
					t.Errorf("Parameters should be a map, got %T", responsesReq.Tools[0].Parameters)
				}
			},
		},
		{
			name: "claude request with empty required array should be removed",
			request: `{
				"model": "gpt-5-codex",
				"messages": [{"role": "user", "content": "Test"}],
				"max_tokens": 1024,
				"tools": [
					{
						"name": "get_weather",
						"description": "Get weather info",
						"input_schema": {
							"type": "object",
							"properties": {
								"location": {"type": "string"}
							},
							"required": []
						}
					}
				]
			}`,
			checkFunc: func(t *testing.T, responsesReq relaymodel.CreateResponseRequest) {
				t.Helper()
				require.Len(t, responsesReq.Tools, 1)

				// Check that required field is removed
				if params, ok := responsesReq.Tools[0].Parameters.(map[string]any); ok {
					_, hasRequired := params["required"]
					assert.False(
						t,
						hasRequired,
						"required field should be removed when it's empty array",
					)
				}
			},
		},
		{
			name: "claude request with valid required array should be kept",
			request: `{
				"model": "gpt-5-codex",
				"messages": [{"role": "user", "content": "Test"}],
				"max_tokens": 1024,
				"tools": [
					{
						"name": "get_weather",
						"description": "Get weather info",
						"input_schema": {
							"type": "object",
							"properties": {
								"location": {"type": "string"}
							},
							"required": ["location"]
						}
					}
				]
			}`,
			checkFunc: func(t *testing.T, responsesReq relaymodel.CreateResponseRequest) {
				t.Helper()
				require.Len(t, responsesReq.Tools, 1)

				// Check that required field is kept
				if params, ok := responsesReq.Tools[0].Parameters.(map[string]any); ok {
					required, hasRequired := params["required"]
					assert.True(t, hasRequired, "required field should be kept when it has values")

					if reqArray, ok := required.([]any); ok {
						assert.Equal(t, 1, len(reqArray))
						assert.Equal(t, "location", reqArray[0])
					}
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			httpReq, _ := http.NewRequestWithContext(context.Background(),
				http.MethodPost,
				"/v1/messages",
				bytes.NewReader([]byte(tt.request)),
			)
			httpReq.Header.Set("Content-Type", "application/json")

			m := &meta.Meta{
				ActualModel: "gpt-5-codex",
			}

			result, err := openai.ConvertClaudeToResponsesRequest(m, httpReq)
			require.NoError(t, err)

			var responsesReq relaymodel.CreateResponseRequest

			err = json.NewDecoder(result.Body).Decode(&responsesReq)
			require.NoError(t, err)

			tt.checkFunc(t, responsesReq)
		})
	}
}

func TestConvertResponsesToClaudeResponse(t *testing.T) {
	tests := []struct {
		name             string
		responsesResp    relaymodel.Response
		expectedType     string
		expectedRole     string
		expectedContent  string
		hasReasoning     bool
		expectedThinking string
	}{
		{
			name: "basic claude response",
			responsesResp: relaymodel.Response{
				ID:        "resp_789",
				Model:     "gpt-5-codex",
				CreatedAt: 1234567890,
				Status:    relaymodel.ResponseStatusCompleted,
				Output: []relaymodel.OutputItem{
					{
						Role: "assistant",
						Content: []relaymodel.OutputContent{
							{Type: "text", Text: "I'm Claude, how can I help?"},
						},
					},
				},
				Usage: &relaymodel.ResponseUsage{
					InputTokens:  15,
					OutputTokens: 25,
					TotalTokens:  40,
				},
			},
			expectedType:    "message",
			expectedRole:    "assistant",
			expectedContent: "I'm Claude, how can I help?",
			hasReasoning:    false,
		},
		{
			name: "claude response with reasoning",
			responsesResp: relaymodel.Response{
				ID:        "resp_reasoning_123",
				Model:     "gpt-5-codex",
				CreatedAt: 1234567890,
				Status:    relaymodel.ResponseStatusCompleted,
				Output: []relaymodel.OutputItem{
					{
						Type: "reasoning",
						Content: []relaymodel.OutputContent{
							{Type: "output_text", Text: "Let me think about this carefully..."},
						},
					},
					{
						Role: "assistant",
						Content: []relaymodel.OutputContent{
							{Type: "text", Text: "Here's my answer!"},
						},
					},
				},
				Usage: &relaymodel.ResponseUsage{
					InputTokens:  20,
					OutputTokens: 35,
					TotalTokens:  55,
				},
			},
			expectedType:     "message",
			expectedRole:     "assistant",
			expectedContent:  "Here's my answer!",
			hasReasoning:     true,
			expectedThinking: "Let me think about this carefully...",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create mock response
			respBody, err := json.Marshal(tt.responsesResp)
			require.NoError(t, err)

			httpResp := &http.Response{
				StatusCode: http.StatusOK,
				Body:       http.NoBody,
				Header:     make(http.Header),
			}
			httpResp.Body = &mockReadCloser{Reader: bytes.NewReader(respBody)}

			// Create gin context
			gin.SetMode(gin.TestMode)

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)

			m := &meta.Meta{
				OriginModel: "client-claude",
				ActualModel: tt.responsesResp.Model,
			}

			// Convert
			usage, err := openai.ConvertResponsesToClaudeResponse(m, c, httpResp)
			require.Nil(t, err)

			// Parse response
			var claudeResp relaymodel.ClaudeResponse

			err = json.Unmarshal(w.Body.Bytes(), &claudeResp)
			require.NoError(t, err)

			// Verify
			assert.Equal(t, tt.expectedType, claudeResp.Type)
			assert.Equal(t, tt.expectedRole, claudeResp.Role)
			assert.Equal(t, "client-claude", claudeResp.Model)
			assert.NotEmpty(t, claudeResp.Content)

			if tt.hasReasoning {
				// Should have at least 2 content blocks (thinking + text)
				assert.GreaterOrEqual(t, len(claudeResp.Content), 2)

				// First block should be thinking
				thinkingBlock := claudeResp.Content[0]
				assert.Equal(t, "thinking", thinkingBlock.Type)
				assert.Equal(t, tt.expectedThinking, thinkingBlock.Thinking)

				// Second block should be text
				textBlock := claudeResp.Content[1]
				assert.Equal(t, "text", textBlock.Type)
				assert.Equal(t, tt.expectedContent, textBlock.Text)
			} else {
				assert.Equal(t, "text", claudeResp.Content[0].Type)
				assert.Equal(t, tt.expectedContent, claudeResp.Content[0].Text)
			}

			assert.NotNil(t, usage)
			assert.Equal(t, tt.responsesResp.Usage.InputTokens, int64(usage.Usage.InputTokens))
		})
	}
}

func TestConvertClaudeToolsToOpenAI_WithRequiredField(t *testing.T) {
	tests := []struct {
		name      string
		tools     []relaymodel.ClaudeTool
		checkFunc func(*testing.T, []relaymodel.Tool)
	}{
		{
			name: "null required field should be removed",
			tools: []relaymodel.ClaudeTool{
				{
					Name:        "get_weather",
					Description: "Get weather info",
					InputSchema: &relaymodel.ClaudeInputSchema{
						Type: "object",
						Properties: map[string]any{
							"location": map[string]any{"type": "string"},
						},
						Required: nil,
					},
				},
			},
			checkFunc: func(t *testing.T, tools []relaymodel.Tool) {
				t.Helper()
				require.Len(t, tools, 1)
				assert.Equal(t, "get_weather", tools[0].Function.Name)

				// Check that required field is removed
				if params, ok := tools[0].Function.Parameters.(map[string]any); ok {
					_, hasRequired := params["required"]
					assert.False(t, hasRequired, "required field should be removed when it's null")
				} else {
					t.Errorf("Parameters should be a map, got %T", tools[0].Function.Parameters)
				}
			},
		},
		{
			name: "empty required array should be removed",
			tools: []relaymodel.ClaudeTool{
				{
					Name:        "get_weather",
					Description: "Get weather info",
					InputSchema: &relaymodel.ClaudeInputSchema{
						Type: "object",
						Properties: map[string]any{
							"location": map[string]any{"type": "string"},
						},
						Required: []string{},
					},
				},
			},
			checkFunc: func(t *testing.T, tools []relaymodel.Tool) {
				t.Helper()
				require.Len(t, tools, 1)

				// Check that required field is removed
				if params, ok := tools[0].Function.Parameters.(map[string]any); ok {
					_, hasRequired := params["required"]
					assert.False(
						t,
						hasRequired,
						"required field should be removed when it's empty array",
					)
				}
			},
		},
		{
			name: "valid required array should be kept",
			tools: []relaymodel.ClaudeTool{
				{
					Name:        "get_weather",
					Description: "Get weather info",
					InputSchema: &relaymodel.ClaudeInputSchema{
						Type: "object",
						Properties: map[string]any{
							"location": map[string]any{"type": "string"},
						},
						Required: []string{"location"},
					},
				},
			},
			checkFunc: func(t *testing.T, tools []relaymodel.Tool) {
				t.Helper()
				require.Len(t, tools, 1)

				// Check that required field is kept
				if params, ok := tools[0].Function.Parameters.(map[string]any); ok {
					required, hasRequired := params["required"]
					assert.True(t, hasRequired, "required field should be kept when it has values")

					if reqArray, ok := required.([]string); ok {
						assert.Equal(t, 1, len(reqArray))
						assert.Equal(t, "location", reqArray[0])
					}
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := openai.ConvertClaudeToolsToOpenAI(tt.tools)
			tt.checkFunc(t, result)
		})
	}
}

func TestConvertResponsesToClaudeStreamResponseReturnsErrorBeforeRealOutputAfterLifecycleEvents(
	t *testing.T,
) {
	gin.SetMode(gin.TestMode)

	stream := strings.Join([]string{
		`event: response.created`,
		`data: {"type":"response.created","response":{"id":"resp_123","object":"response","created_at":1,"status":"in_progress","model":"gpt-5","output":[],"parallel_tool_calls":true,"store":false}}`,
		"",
		`event: response.in_progress`,
		`data: {"type":"response.in_progress","response":{"id":"resp_123","object":"response","created_at":1,"status":"in_progress","model":"gpt-5","output":[],"parallel_tool_calls":true,"store":false}}`,
		"",
		`event: error`,
		`data: {"type":"error","error":{"type":"server_error","code":"server_error","message":"stream failed"}}`,
		"",
	}, "\n")

	httpResp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader([]byte(stream))),
		Header:     make(http.Header),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		nil,
	)

	m := &meta.Meta{
		ActualModel: "gpt-5",
	}

	result, err := openai.ConvertResponsesToClaudeStreamResponse(m, c, httpResp)
	require.NotNil(t, err)
	assert.Equal(t, http.StatusBadGateway, err.StatusCode())
	assert.Equal(t, "resp_123", result.UpstreamID)
	assert.Empty(t, w.Body.String())
}

func TestConvertResponsesToClaudeStreamResponseForwardsErrorAfterDownstreamWrite(
	t *testing.T,
) {
	gin.SetMode(gin.TestMode)

	stream := strings.Join([]string{
		`event: response.created`,
		`data: {"type":"response.created","response":{"id":"resp_123","object":"response","created_at":1,"status":"in_progress","model":"gpt-5","output":[],"parallel_tool_calls":true,"store":false}}`,
		"",
		`event: response.content_part.added`,
		`data: {"type":"response.content_part.added","item_id":"msg_1","output_index":0,"content_index":0,"part":{"type":"output_text","text":""}}`,
		"",
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"partial"}`,
		"",
		`event: error`,
		`data: {"type":"error","error":{"type":"server_error","code":"server_error","message":"stream failed"}}`,
		"",
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"late"}`,
		"",
	}, "\n")

	httpResp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader([]byte(stream))),
		Header:     make(http.Header),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		nil,
	)

	m := &meta.Meta{
		ActualModel: "gpt-5",
		Mode:        mode.Anthropic,
	}

	result, err := openai.ConvertResponsesToClaudeStreamResponse(m, c, httpResp)
	require.Nil(t, err)
	assert.Equal(t, "resp_123", result.UpstreamID)

	body := w.Body.String()
	assert.Contains(t, body, "partial")
	assert.NotContains(t, body, "late")
	// The failure ends the stream in place of message_stop.
	assert.NotContains(t, body, relaymodel.ClaudeStreamTypeMessageStop)
	assert.Equal(t, 1, strings.Count(body, "event: error"))

	var streamErr relaymodel.AnthropicErrorResponse
	require.NoError(t, json.Unmarshal([]byte(lastStreamDataFrame(t, body)), &streamErr))
	assert.Equal(t, "error", streamErr.Type)
	assert.Equal(t, "api_error", streamErr.Error.Type)
	assert.Equal(t, "stream failed", streamErr.Error.Message)
}

func runResponsesToClaude(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)

	httpResp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", nil)

	_, err := openai.ConvertResponsesToClaudeResponse(&meta.Meta{
		OriginModel: "client-claude",
		ActualModel: "gpt-5-codex",
	}, c, httpResp)
	require.Nil(t, err)

	return w
}

func TestConvertResponsesToClaudeResponseFunctionCall(t *testing.T) {
	w := runResponsesToClaude(
		t,
		`{"id":"resp_1","object":"response","status":"completed","model":"gpt-5-codex",
"output":[{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"get_weather","arguments":"{\"city\":\"Paris\"}"}],
"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`,
	)

	var resp relaymodel.ClaudeResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Len(t, resp.Content, 1)
	assert.Equal(t, "tool_use", resp.Content[0].Type)
	assert.Equal(t, "call_1", resp.Content[0].ID)
	assert.Equal(t, "get_weather", resp.Content[0].Name)
	assert.Equal(t, map[string]any{"city": "Paris"}, resp.Content[0].Input)
	assert.Equal(t, "tool_use", resp.StopReason)
}

func TestConvertResponsesToClaudeResponseReasoning(t *testing.T) {
	tests := []struct {
		name     string
		item     string
		thinking []string
	}{
		{
			// the way the API reports the reasoning of most of its models
			name:     "summary",
			item:     `{"id":"rs_1","type":"reasoning","summary":[{"type":"summary_text","text":"The user greets."}]}`,
			thinking: []string{"The user greets."},
		},
		{
			name:     "reasoning text",
			item:     `{"id":"rs_1","type":"reasoning","content":[{"type":"reasoning_text","text":"Raw reasoning."}]}`,
			thinking: []string{"Raw reasoning."},
		},
		{
			// the reasoning text is the reasoning itself, the summary only tells of it
			name:     "reasoning text before the summary",
			item:     `{"id":"rs_1","type":"reasoning","content":[{"type":"reasoning_text","text":"Raw reasoning."}],"summary":[{"type":"summary_text","text":"Summary."}]}`,
			thinking: []string{"Raw reasoning."},
		},
		{
			name:     "no summary and no reasoning text",
			item:     `{"id":"rs_1","type":"reasoning","summary":[]}`,
			thinking: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := runResponsesToClaude(
				t,
				`{"id":"resp_1","object":"response","status":"completed","model":"gpt-5","output":[`+tt.item+`]}`,
			)

			var resp relaymodel.ClaudeResponse

			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))

			var thinking []string

			for _, content := range resp.Content {
				if content.Type == relaymodel.ClaudeContentTypeThinking {
					thinking = append(thinking, content.Thinking)
				}
			}

			assert.Equal(t, tt.thinking, thinking)
		})
	}
}

func TestConvertResponsesToClaudeResponseIncompleteStopReason(t *testing.T) {
	// A truncated response containing a function_call still reports max_tokens:
	// a cut-off tool call must not look like a complete, executable invocation.
	w := runResponsesToClaude(
		t,
		`{"id":"resp_2","object":"response","status":"incomplete","model":"gpt-5-codex",
"output":[{"id":"fc_1","type":"function_call","status":"incomplete","call_id":"call_1","name":"get_weather","arguments":"{\"ci"}],
"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`,
	)

	var resp relaymodel.ClaudeResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, "max_tokens", resp.StopReason)
}

func TestConvertResponsesToClaudeStreamResponseToolUseStopReason(t *testing.T) {
	gin.SetMode(gin.TestMode)

	stream := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_3","object":"response","status":"in_progress","model":"gpt-5","output":[]}}`,
		"",
		`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"get_weather","arguments":""}}`,
		"",
		`data: {"type":"response.function_call_arguments.delta","output_index":0,"delta":"{\"city\":\"Paris\"}"}`,
		"",
		`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"get_weather","arguments":"{\"city\":\"Paris\"}"}}`,
		"",
		`data: {"type":"response.completed","response":{"id":"resp_3","object":"response","status":"completed","model":"gpt-5","output":[{"id":"fc_1","type":"function_call","call_id":"call_1","name":"get_weather","arguments":"{\"city\":\"Paris\"}"}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
		"",
	}, "\n")

	httpResp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(stream)),
		Header:     make(http.Header),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", nil)

	_, err := openai.ConvertResponsesToClaudeStreamResponse(
		&meta.Meta{ActualModel: "gpt-5"},
		c,
		httpResp,
	)
	require.Nil(t, err)
	assert.Contains(t, w.Body.String(), `"stop_reason":"tool_use"`)
	assert.NotContains(t, w.Body.String(), `"stop_reason":"end_turn"`)
}

func TestClaudeHandlerCachedUsageNotDoubleCounted(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := `{"id":"chatcmpl-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],
"usage":{"prompt_tokens":100,"completion_tokens":10,"total_tokens":110,"prompt_tokens_details":{"cached_tokens":80,"cache_write_tokens":5}}}`
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1/messages",
		nil,
	)

	result, err := openai.ClaudeHandler(&meta.Meta{OriginModel: "gpt-4o"}, c, resp)
	require.Nil(t, err)

	assert.EqualValues(t, 100, result.Usage.InputTokens)
	assert.EqualValues(t, 80, result.Usage.CachedTokens)
	assert.EqualValues(t, 5, result.Usage.CacheCreationTokens)
	assert.EqualValues(t, 10, result.Usage.OutputTokens)
	assert.EqualValues(t, 110, result.Usage.TotalTokens)

	// Claude reports the cache in fields of its own: input_tokens is the
	// remaining prompt, so the three add up to the billed 100 input tokens.
	var claudeResp relaymodel.ClaudeResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &claudeResp))
	assert.EqualValues(t, 15, claudeResp.Usage.InputTokens)
	assert.EqualValues(t, 80, claudeResp.Usage.CacheReadInputTokens)
	assert.EqualValues(t, 5, claudeResp.Usage.CacheCreationInputTokens)
	assert.EqualValues(t, 10, claudeResp.Usage.OutputTokens)
}

func TestClaudeStreamHandlerCachedUsageNotDoubleCounted(t *testing.T) {
	gin.SetMode(gin.TestMode)

	stream := strings.Join([]string{
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":null}]}`,
		"",
		`data: {"id":"chatcmpl-1","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":10,"total_tokens":110,"prompt_tokens_details":{"cached_tokens":80,"cache_write_tokens":5}}}`,
		"",
		`data: [DONE]`,
		"",
	}, "\n")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(stream)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		nil,
	)

	result, err := openai.ClaudeStreamHandler(&meta.Meta{
		OriginModel: "gpt-4o",
		ActualModel: "gpt-4o",
	}, c, resp)
	require.Nil(t, err)

	assert.EqualValues(t, 100, result.Usage.InputTokens)
	assert.EqualValues(t, 80, result.Usage.CachedTokens)
	assert.EqualValues(t, 5, result.Usage.CacheCreationTokens)
	assert.EqualValues(t, 110, result.Usage.TotalTokens)

	delta := claudeMessageDelta(t, w.Body.String())
	assert.EqualValues(t, 15, *delta.Usage.InputTokens)
	assert.EqualValues(t, 80, *delta.Usage.CacheReadInputTokens)
	assert.EqualValues(t, 5, *delta.Usage.CacheCreationInputTokens)
	assert.EqualValues(t, 10, *delta.Usage.OutputTokens)
}

func TestConvertResponsesToClaudeResponseCachedUsage(t *testing.T) {
	w := runResponsesToClaude(
		t,
		`{"id":"resp_6","object":"response","status":"completed","model":"gpt-5-codex",
"output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],
"usage":{"input_tokens":100,"output_tokens":10,"total_tokens":110,"input_tokens_details":{"cached_tokens":80,"cache_write_tokens":5}}}`,
	)

	var resp relaymodel.ClaudeResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.EqualValues(t, 15, resp.Usage.InputTokens)
	assert.EqualValues(t, 80, resp.Usage.CacheReadInputTokens)
	assert.EqualValues(t, 5, resp.Usage.CacheCreationInputTokens)
}

// claudeMessageDelta returns the message_delta event of a Claude stream.
func claudeMessageDelta(t *testing.T, body string) relaymodel.ClaudeStreamResponse {
	t.Helper()

	for line := range strings.SplitSeq(body, "\n") {
		if strings.Contains(line, `"type":"message_delta"`) {
			var event relaymodel.ClaudeStreamResponse
			require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event))
			require.NotNil(t, event.Usage)

			return event
		}
	}

	require.FailNow(t, "message_delta event not found")

	return relaymodel.ClaudeStreamResponse{}
}

func TestConvertResponsesStreamIncompleteStopReason(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const (
		requestInputTokens = 7
		upstreamUsage      = `{"input_tokens":1,"output_tokens":2,"total_tokens":3}`
	)

	// "Once upon" is the only output of the stream below
	outputTokens := openai.CountTokenText("Once upon", "gpt-5")
	require.Positive(t, outputTokens)

	for _, tt := range []struct {
		name, reason, usage, claudeStop, geminiFinish, chatFinish string
	}{
		{"max_tokens_with_usage", "max_output_tokens", upstreamUsage, "max_tokens", "MAX_TOKENS", "length"},
		{"max_tokens_without_usage", "max_output_tokens", "null", "max_tokens", "MAX_TOKENS", "length"},
		{"content_filter_with_usage", "content_filter", upstreamUsage, "refusal", "SAFETY", "content_filter"},
		{"content_filter_without_usage", "content_filter", "null", "refusal", "SAFETY", "content_filter"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stream := strings.Join([]string{
				`data: {"type":"response.created","response":{"id":"resp_4","object":"response","status":"in_progress","model":"gpt-5","output":[]}}`,
				"",
				`data: {"type":"response.content_part.added","output_index":0,"content_index":0,"part":{"type":"output_text","text":""}}`,
				"",
				`data: {"type":"response.output_text.delta","output_index":0,"delta":"Once upon"}`,
				"",
				`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","status":"incomplete"}}`,
				"",
				`data: {"type":"response.incomplete","response":{"id":"resp_4","object":"response","status":"incomplete","incomplete_details":{"reason":"` + tt.reason + `"},"model":"gpt-5","output":[],"usage":` + tt.usage + `}}`,
				"",
			}, "\n")

			// The usage every format ends with and the request is billed for is
			// the upstream one, or an estimate when the upstream reported none.
			var wantInput, wantOutput int64 = 1, 2
			if tt.usage == "null" {
				wantInput, wantOutput = requestInputTokens, outputTokens
			}

			run := func(
				path string,
				convert func(*meta.Meta, *gin.Context, *http.Response) (adaptor.DoResponseResult, adaptor.Error),
			) *httptest.ResponseRecorder {
				t.Helper()

				m := &meta.Meta{ActualModel: "gpt-5"}
				m.RequestUsage.InputTokens = model.ZeroNullInt64(requestInputTokens)
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, nil)

				result, err := convert(m, c, &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(stream)),
					Header:     make(http.Header),
				})
				require.Nil(t, err)
				assert.EqualValues(t, wantInput, result.Usage.InputTokens)
				assert.EqualValues(t, wantOutput, result.Usage.OutputTokens)

				return w
			}

			w := run("/v1/messages", openai.ConvertResponsesToClaudeStreamResponse)
			assert.Contains(t, w.Body.String(), `"type":"message_stop"`)

			delta := claudeMessageDelta(t, w.Body.String())
			require.Equal(t, tt.claudeStop, *delta.Delta.StopReason)
			// Claude clients read the usage of message_delta without a nil check
			assert.EqualValues(t, wantInput, *delta.Usage.InputTokens)
			assert.EqualValues(t, wantOutput, *delta.Usage.OutputTokens)

			w = run(
				"/v1beta/models/gemini-pro:streamGenerateContent",
				openai.ConvertResponsesToGeminiStreamResponse,
			)
			geminiBody := w.Body.String()
			assert.Contains(t, geminiBody, `"finishReason":"`+tt.geminiFinish+`"`)
			assert.Contains(t, geminiBody, `"promptTokenCount":`+strconv.FormatInt(wantInput, 10))
			assert.Contains(
				t, geminiBody, `"candidatesTokenCount":`+strconv.FormatInt(wantOutput, 10),
			)

			w = run("/v1/chat/completions", openai.ConvertResponsesToChatCompletionStreamResponse)
			chunks := collectChatCompletionStreamChunks(t, w.Body.String())
			require.NotEmpty(t, chunks)
			last := chunks[len(chunks)-1]
			require.Len(t, last.Choices, 1)
			assert.Equal(t, tt.chatFinish, last.Choices[0].FinishReason)
			require.NotNil(t, last.Usage)
			assert.EqualValues(t, wantInput, last.Usage.PromptTokens)
			assert.EqualValues(t, wantOutput, last.Usage.CompletionTokens)
			assert.Equal(t, 1, strings.Count(w.Body.String(), "data: [DONE]"))

			// The Responses format is forwarded as is, so only billing is estimated.
			w = run("/v1/responses", func(
				m *meta.Meta,
				c *gin.Context,
				resp *http.Response,
			) (adaptor.DoResponseResult, adaptor.Error) {
				return openai.ResponseStreamHandler(m, nil, c, resp)
			})
			assert.Contains(t, w.Body.String(), `"type":"response.incomplete"`)
			assert.Contains(t, w.Body.String(), `"usage":`+tt.usage)
		})
	}
}

func TestConvertResponsesToClaudeResponseContentFilterStopReason(t *testing.T) {
	// A filtered response may still carry a complete function call: the
	// filter wins so the tool call is not presented as executable.
	w := runResponsesToClaude(
		t,
		`{"id":"resp_5","object":"response","status":"incomplete","incomplete_details":{"reason":"content_filter"},"model":"gpt-5-codex",
"output":[{"id":"fc_1","type":"function_call","status":"incomplete","call_id":"call_1","name":"get_weather","arguments":"{\"city\":\"Paris\"}"}],
"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`,
	)

	var resp relaymodel.ClaudeResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Len(t, resp.Content, 1)
	assert.Equal(t, relaymodel.ClaudeStopReasonRefusal, resp.StopReason)
}

func TestConvertClaudeRequest_ToolChoice(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		toolChoice   string
		wantChat     any
		wantResponse any
	}{
		{
			name:         "none",
			toolChoice:   `{"type":"none"}`,
			wantChat:     "none",
			wantResponse: "none",
		},
		{
			name:         "auto",
			toolChoice:   `{"type":"auto"}`,
			wantChat:     "auto",
			wantResponse: "auto",
		},
		{
			name:         "any",
			toolChoice:   `{"type":"any"}`,
			wantChat:     "required",
			wantResponse: "required",
		},
		{
			name:       "tool",
			toolChoice: `{"type":"tool","name":"get_weather"}`,
			wantChat: map[string]any{
				"type":     "function",
				"function": map[string]any{"name": "get_weather"},
			},
			wantResponse: map[string]any{"type": "function", "name": "get_weather"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			requestJSON := `{
				"model": "claude",
				"messages": [{"role": "user", "content": "Hello"}],
				"max_tokens": 1024,
				"tools": [{"name": "get_weather", "input_schema": {"type": "object"}}],
				"tool_choice": ` + tt.toolChoice + `
			}`
			newRequest := func() *http.Request {
				req := httptest.NewRequestWithContext(t.Context(),
					http.MethodPost,
					"/v1/messages",
					bytes.NewReader([]byte(requestJSON)),
				)
				req.Header.Set("Content-Type", "application/json")

				return req
			}
			m := &meta.Meta{ActualModel: "gpt-5-codex"}

			chatReq, err := openai.ConvertClaudeRequestModel(m, newRequest())
			require.NoError(t, err)
			assert.Equal(t, tt.wantChat, chatReq.ToolChoice)

			result, err := openai.ConvertClaudeToResponsesRequest(m, newRequest())
			require.NoError(t, err)

			var responsesReq relaymodel.CreateResponseRequest
			require.NoError(t, json.NewDecoder(result.Body).Decode(&responsesReq))
			assert.Equal(t, tt.wantResponse, responsesReq.ToolChoice)
		})
	}
}

func TestConvertClaudeRequest_OutputFormat(t *testing.T) {
	t.Parallel()

	const requestJSON = `{
		"model": "claude",
		"messages": [{"role": "user", "content": "Hello"}],
		"max_tokens": 64,
		"output_config": {"format": {"type": "json_schema", "schema": {
			"type": "object",
			"properties": {"name": {"type": "string"}},
			"required": ["name"],
			"additionalProperties": false
		}}}
	}`

	wantSchema := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"name": map[string]any{"type": "string"}},
		"required":             []any{"name"},
		"additionalProperties": false,
	}

	newRequest := func(t *testing.T) *http.Request {
		t.Helper()

		httpReq := httptest.NewRequestWithContext(t.Context(),
			http.MethodPost,
			"/v1/messages",
			strings.NewReader(requestJSON),
		)
		httpReq.Header.Set("Content-Type", "application/json")

		return httpReq
	}

	t.Run("chat completions", func(t *testing.T) {
		t.Parallel()

		result, err := openai.ConvertClaudeRequest(
			&meta.Meta{ActualModel: "gpt-4o"},
			newRequest(t),
		)
		require.NoError(t, err)

		var openAIReq relaymodel.GeneralOpenAIRequest
		require.NoError(t, json.NewDecoder(result.Body).Decode(&openAIReq))
		require.NotNil(t, openAIReq.ResponseFormat)
		assert.Equal(t, "json_schema", openAIReq.ResponseFormat.Type)
		require.NotNil(t, openAIReq.ResponseFormat.JSONSchema)
		assert.Equal(t, "response", openAIReq.ResponseFormat.JSONSchema.Name)
		assert.Equal(t, wantSchema, openAIReq.ResponseFormat.JSONSchema.Schema)
	})

	t.Run("responses", func(t *testing.T) {
		t.Parallel()

		result, err := openai.ConvertClaudeToResponsesRequest(
			&meta.Meta{ActualModel: "gpt-5.1"},
			newRequest(t),
		)
		require.NoError(t, err)

		var responsesReq relaymodel.CreateResponseRequest
		require.NoError(t, json.NewDecoder(result.Body).Decode(&responsesReq))
		require.NotNil(t, responsesReq.Text)
		assert.Equal(t, "json_schema", responsesReq.Text.Format.Type)
		assert.Equal(t, "response", responsesReq.Text.Format.Name)
		assert.Equal(t, wantSchema, responsesReq.Text.Format.Schema)
	})
}

func TestClaudeHandlerPreservesRefusal(t *testing.T) {
	gin.SetMode(gin.TestMode)

	body := `{"id":"chatcmpl-refusal","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":null,"refusal":"I cannot assist with that."},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":6,"total_tokens":16}}`
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		nil,
	)

	_, err := openai.ClaudeHandler(&meta.Meta{OriginModel: "gpt-4o"}, c, resp)
	require.Nil(t, err)

	var claudeResp relaymodel.ClaudeResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &claudeResp))
	require.Len(t, claudeResp.Content, 1)
	assert.Equal(t, relaymodel.ClaudeContentTypeText, claudeResp.Content[0].Type)
	assert.Equal(t, "I cannot assist with that.", claudeResp.Content[0].Text)
}

func TestClaudeStreamHandlerPreservesRefusal(t *testing.T) {
	gin.SetMode(gin.TestMode)

	stream := strings.Join([]string{
		`data: {"id":"chatcmpl-refusal","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","refusal":"I cannot "},"finish_reason":null}]}`,
		"",
		`data: {"id":"chatcmpl-refusal","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{"refusal":"assist with that."},"finish_reason":null}]}`,
		"",
		`data: {"id":"chatcmpl-refusal","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":6,"total_tokens":16}}`,
		"",
		`data: [DONE]`,
		"",
	}, "\n")
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(stream)),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/messages",
		nil,
	)

	_, err := openai.ClaudeStreamHandler(&meta.Meta{
		OriginModel: "gpt-4o",
		ActualModel: "gpt-4o",
	}, c, resp)
	require.Nil(t, err)

	var text strings.Builder
	for line := range strings.SplitSeq(w.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}

		var evt relaymodel.ClaudeStreamResponse
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &evt) == nil &&
			evt.Type == relaymodel.ClaudeStreamTypeContentBlockDelta &&
			evt.Delta != nil &&
			evt.Delta.Type == relaymodel.ClaudeDeltaTypeTextDelta {
			text.WriteString(evt.Delta.Text)
		}
	}

	assert.Equal(t, "I cannot assist with that.", text.String())
}

func TestConvertResponsesToClaudeResponsePreservesRefusal(t *testing.T) {
	w := runResponsesToClaude(
		t,
		`{"id":"resp_6","object":"response","status":"completed","model":"gpt-5",
"output":[{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"refusal","refusal":"I can't help with that."}]}],
"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`,
	)

	var resp relaymodel.ClaudeResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.Len(t, resp.Content, 1)
	assert.Equal(t, relaymodel.ClaudeContentTypeText, resp.Content[0].Type)
	assert.Equal(t, "I can't help with that.", resp.Content[0].Text)
}

func TestConvertResponsesToClaudeStreamResponsePreservesRefusal(t *testing.T) {
	gin.SetMode(gin.TestMode)

	stream := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_7","object":"response","status":"in_progress","model":"gpt-5","output":[]}}`,
		"",
		`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}`,
		"",
		`data: {"type":"response.content_part.added","output_index":0,"content_index":0,"part":{"type":"refusal","refusal":""}}`,
		"",
		`data: {"type":"response.refusal.delta","output_index":0,"content_index":0,"delta":"I can't "}`,
		"",
		`data: {"type":"response.refusal.delta","output_index":0,"content_index":0,"delta":"help with that."}`,
		"",
		`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"refusal","refusal":"I can't help with that."}]}}`,
		"",
		`data: {"type":"response.completed","response":{"id":"resp_7","object":"response","status":"completed","model":"gpt-5","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"refusal","refusal":"I can't help with that."}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
		"",
	}, "\n")

	httpResp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(stream)),
		Header:     make(http.Header),
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages", nil)

	_, err := openai.ConvertResponsesToClaudeStreamResponse(
		&meta.Meta{ActualModel: "gpt-5"},
		c,
		httpResp,
	)
	require.Nil(t, err)

	body := w.Body.String()
	assert.Contains(
		t,
		body,
		`"content_block":{"type":"text","text":""}`,
	)
	assert.Contains(t, body, `"delta":{"type":"text_delta","text":"I can't "}`)
	assert.Contains(t, body, `"delta":{"type":"text_delta","text":"help with that."}`)
}

func TestConvertClaudeRequestModelPreservesLargeToolIntegers(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/messages",
		strings.NewReader(`{"model":"claude","messages":[{"role":"assistant","content":[`+
			`{"type":"tool_use","id":"toolu_1","name":"get","input":{"id":1234567890123456789}}]}]}`))

	converted, err := openai.ConvertClaudeRequestModel(&meta.Meta{ActualModel: "gpt"}, req)
	require.NoError(t, err)
	require.Len(t, converted.Messages, 1)
	require.Len(t, converted.Messages[0].ToolCalls, 1)
	assert.Equal(
		t,
		`{"id":1234567890123456789}`,
		converted.Messages[0].ToolCalls[0].Function.Arguments,
	)
}
