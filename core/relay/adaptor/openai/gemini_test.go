package openai_test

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
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/antling"
	"github.com/labring/aiproxy/core/relay/adaptor/doubao"
	"github.com/labring/aiproxy/core/relay/adaptor/minimax"
	"github.com/labring/aiproxy/core/relay/adaptor/moonshot"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertGeminiRequest_MapsThinkingConfigToReasoningEffort(t *testing.T) {
	tests := []struct {
		name           string
		actualModel    string
		requestJSON    string
		expectedEffort string
	}{
		{
			name:        "thinking level maps directly",
			actualModel: "gpt-5",
			requestJSON: `{
				"generationConfig": {
					"thinkingConfig": {
						"thinkingLevel": "high"
					}
				},
				"contents": [{"role":"user","parts":[{"text":"hello"}]}]
			}`,
			expectedEffort: "high",
		},
		{
			name:        "thinking budget maps to effort",
			actualModel: "gpt-5",
			requestJSON: `{
				"generationConfig": {
					"thinkingConfig": {
						"thinkingBudget": 2048,
						"includeThoughts": true
					}
				},
				"contents": [{"role":"user","parts":[{"text":"hello"}]}]
			}`,
			expectedEffort: "low",
		},
		{
			name:        "gpt-5.5 does not receive minimal",
			actualModel: "gpt-5.5",
			requestJSON: `{
				"generationConfig": {
					"thinkingConfig": {
						"thinkingBudget": 512,
						"includeThoughts": true
					}
				},
				"contents": [{"role":"user","parts":[{"text":"hello"}]}]
			}`,
			expectedEffort: "low",
		},
		{
			name:        "gpt-5.4 mini snapshot does not receive minimal",
			actualModel: "gpt-5.4-mini-2026-03-17",
			requestJSON: `{
				"generationConfig": {
					"thinkingConfig": {
						"thinkingBudget": 512,
						"includeThoughts": true
					}
				},
				"contents": [{"role":"user","parts":[{"text":"hello"}]}]
			}`,
			expectedEffort: "low",
		},
		{
			name:        "gpt-5 does not receive xhigh",
			actualModel: "gpt-5",
			requestJSON: `{
				"generationConfig": {
					"thinkingConfig": {
						"thinkingBudget": 32768,
						"includeThoughts": true
					}
				},
				"contents": [{"role":"user","parts":[{"text":"hello"}]}]
			}`,
			expectedEffort: "high",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(
				context.Background(),
				http.MethodPost,
				"/v1beta/models/gemini-pro:generateContent",
				strings.NewReader(tt.requestJSON),
			)
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}

			meta := &meta.Meta{ActualModel: tt.actualModel}

			result, err := openai.ConvertGeminiRequest(meta, req)
			if err != nil {
				t.Fatalf("ConvertGeminiRequest failed: %v", err)
			}

			bodyBytes, _ := io.ReadAll(result.Body)

			var openAIReq relaymodel.GeneralOpenAIRequest
			if err := json.Unmarshal(bodyBytes, &openAIReq); err != nil {
				t.Fatalf("failed to unmarshal result body: %v", err)
			}

			if openAIReq.ReasoningEffort == nil {
				t.Fatal("expected reasoning_effort to be set")
			}

			if *openAIReq.ReasoningEffort != tt.expectedEffort {
				t.Fatalf(
					"expected reasoning_effort %s, got %s",
					tt.expectedEffort,
					*openAIReq.ReasoningEffort,
				)
			}
		})
	}
}

func TestConvertResponsesToGeminiStreamResponseReturnsErrorAfterUnwrittenFunctionCall(
	t *testing.T,
) {
	gin.SetMode(gin.TestMode)

	stream := strings.Join([]string{
		`data: {"type":"response.function_call_arguments.done","item_id":"fc_missing","arguments":"{\"query\":\"hello\"}"}`,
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
		"/v1beta/models/gemini-pro:streamGenerateContent",
		nil,
	)

	m := &meta.Meta{
		ActualModel: "gpt-5",
	}

	result, err := openai.ConvertResponsesToGeminiStreamResponse(m, c, httpResp)
	require.NotNil(t, err)
	assert.Equal(t, http.StatusBadGateway, err.StatusCode())
	assert.Empty(t, result.UpstreamID)
	assert.Empty(t, w.Body.String())
}

func TestConvertResponsesToGeminiStreamResponseForwardsErrorAfterDownstreamWrite(
	t *testing.T,
) {
	gin.SetMode(gin.TestMode)

	stream := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_123","object":"response","created_at":1,"status":"in_progress","model":"gpt-5","output":[],"parallel_tool_calls":true,"store":false}}`,
		"",
		`data: {"type":"response.output_text.delta","delta":"partial"}`,
		"",
		`data: {"type":"error","error":{"type":"server_error","code":"server_error","message":"stream failed"}}`,
		"",
		`data: {"type":"response.output_text.delta","delta":"late"}`,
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
		"/v1beta/models/gemini-pro:streamGenerateContent",
		nil,
	)

	m := &meta.Meta{
		ActualModel: "gpt-5",
		Mode:        mode.Gemini,
	}

	result, err := openai.ConvertResponsesToGeminiStreamResponse(m, c, httpResp)
	require.Nil(t, err)
	assert.Equal(t, "resp_123", result.UpstreamID)

	body := w.Body.String()
	assert.Contains(t, body, "partial")
	assert.NotContains(t, body, "late")
	// The failure ends the stream with an error chunk.
	assert.Equal(t, 1, strings.Count(body, `"error"`))

	var streamErr relaymodel.GeminiErrorResponse
	require.NoError(t, json.Unmarshal([]byte(lastStreamDataFrame(t, body)), &streamErr))
	assert.Equal(t, "stream failed", streamErr.Error.Message)
	assert.Equal(t, "UNAVAILABLE", streamErr.Error.Status)
	assert.Equal(t, http.StatusBadGateway, streamErr.Error.Code)
}

func TestConvertResponsesToGeminiStreamResponsePreservesRefusal(t *testing.T) {
	gin.SetMode(gin.TestMode)

	stream := strings.Join([]string{
		`data: {"type":"response.created","response":{"id":"resp_8","object":"response","status":"in_progress","model":"gpt-5","output":[]}}`,
		"",
		`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}`,
		"",
		`data: {"type":"response.content_part.added","output_index":0,"content_index":0,"part":{"type":"refusal","refusal":""}}`,
		"",
		`data: {"type":"response.refusal.delta","output_index":0,"content_index":0,"delta":"I can't "}`,
		"",
		`data: {"type":"response.refusal.delta","output_index":0,"content_index":0,"delta":"help with that."}`,
		"",
		`data: {"type":"response.completed","response":{"id":"resp_8","object":"response","status":"completed","model":"gpt-5","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"refusal","refusal":"I can't help with that."}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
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
		"/v1beta/models/gemini-pro:streamGenerateContent",
		nil,
	)

	m := &meta.Meta{
		ActualModel: "gpt-5",
		Mode:        mode.Gemini,
	}

	result, err := openai.ConvertResponsesToGeminiStreamResponse(m, c, httpResp)
	require.Nil(t, err)
	assert.Equal(t, "resp_8", result.UpstreamID)

	body := w.Body.String()
	assert.Contains(t, body, `"text":"I can't "`)
	assert.Contains(t, body, `"text":"help with that."`)

	var lastChunk relaymodel.GeminiChatResponse
	require.NoError(t, json.Unmarshal([]byte(lastStreamDataFrame(t, body)), &lastChunk))
	require.Len(t, lastChunk.Candidates, 1)
	assert.Equal(t, relaymodel.GeminiFinishReasonStop, lastChunk.Candidates[0].FinishReason)
}

func TestConvertGeminiRequest_ToolResponse(t *testing.T) {
	// Reproduce the user's scenario:
	// 1. Setup message (User)
	// 2. Tool Call (Model)
	// 3. Tool Response (User/Function) - multiple parts
	requestJSON := `{
		"contents": [
            {
				"parts": [{"text": "List files in current directory"}],
				"role": "user"
			},
			{
				"parts": [
                    {
                        "functionCall": {
                            "name": "list_directory",
                            "args": {"dir_path": "."}
                        }
                    },
                    {
                        "functionCall": {
                            "name": "read_file",
                            "args": {"file_path": "README.md"}
                        }
                    }
                ],
				"role": "model"
			},
            {
                "parts": [
                    {
                        "functionResponse": {
                            "id": "client_provided_id_ignored",
                            "name": "list_directory",
                            "response": {"files": ["README.md", "main.go"]}
                        }
                    },
                    {
                        "functionResponse": {
                            "name": "read_file",
                            "response": {"content": "package main..."}
                        }
                    }
                ],
                "role": "user"
            }
		]
	}`

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1beta/models/gemini-pro:generateContent",
		strings.NewReader(requestJSON),
	)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")

	meta := &meta.Meta{
		ActualModel: "gpt-4o",
	}

	result, err := openai.ConvertGeminiRequest(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequest failed: %v", err)
	}

	// Parse result body to GeneralOpenAIRequest
	bodyBytes, _ := io.ReadAll(result.Body)

	var openAIReq relaymodel.GeneralOpenAIRequest
	if err := json.Unmarshal(bodyBytes, &openAIReq); err != nil {
		t.Fatalf("failed to unmarshal result body: %v", err)
	}

	// Verify Messages
	msgs := openAIReq.Messages
	if len(msgs) != 4 {
		// User, Assistant(2 calls), Tool(1), Tool(2)
		t.Errorf("Expected 4 messages, got %d", len(msgs))

		for i, m := range msgs {
			t.Logf(
				"Message %d: Role=%s, Content=%v, ToolCalls=%d",
				i,
				m.Role,
				m.Content,
				len(m.ToolCalls),
			)
		}
	}

	// Verify Assistant Message
	assistantMsg := msgs[1]
	if assistantMsg.Role != "assistant" {
		t.Errorf("Expected msg[1] role assistant, got %s", assistantMsg.Role)
	}

	if len(assistantMsg.ToolCalls) != 2 {
		t.Errorf("Expected 2 tool calls in assistant msg, got %d", len(assistantMsg.ToolCalls))
	}

	callID1 := assistantMsg.ToolCalls[0].ID
	callID2 := assistantMsg.ToolCalls[1].ID

	if callID1 == "" || callID2 == "" {
		t.Errorf("Expected non-empty tool call IDs")
	}

	// Verify Tool Messages
	toolMsg1 := msgs[2]
	if toolMsg1.Role != "tool" {
		t.Errorf("Expected msg[2] role tool, got %s", toolMsg1.Role)
	}
	// The ID should match the first call ID because we match by order/name
	// Call 1: list_directory. Call 2: read_file.
	// Response 1: list_directory. Response 2: read_file.

	if toolMsg1.ToolCallID != callID1 {
		t.Errorf(
			"Expected tool msg 1 ID to match call ID 1 (%s), got %s",
			callID1,
			toolMsg1.ToolCallID,
		)
	}

	// Verify that client provided ID was IGNORED in favor of consistency
	if toolMsg1.ToolCallID == "client_provided_id_ignored" {
		t.Errorf("Expected tool msg 1 ID to NOT be client provided ID, but it was")
	}

	toolMsg2 := msgs[3]
	if toolMsg2.Role != "tool" {
		t.Errorf("Expected msg[3] role tool, got %s", toolMsg2.Role)
	}

	if toolMsg2.ToolCallID != callID2 {
		t.Errorf(
			"Expected tool msg 2 ID to match call ID 2 (%s), got %s",
			callID2,
			toolMsg2.ToolCallID,
		)
	}
}

func TestConvertGeminiRequest_MissingModelCall(t *testing.T) {
	// Scenario: Client sends FunctionResponse but omits the preceding FunctionCall (Model) message.
	// We must synthesize a fake Assistant message to satisfy OpenAI protocol.
	requestJSON := `{
		"contents": [
            {
				"parts": [{"text": "Please read file"}],
				"role": "user"
			},
            {
                "parts": [
                    {
                        "functionResponse": {
                            "name": "read_file",
                            "response": {"content": "package main..."}
                        }
                    }
                ],
                "role": "user"
            }
		]
	}`

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1beta/models/gemini-pro:generateContent",
		strings.NewReader(requestJSON),
	)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")

	meta := &meta.Meta{
		ActualModel: "gpt-4o",
	}

	result, err := openai.ConvertGeminiRequest(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequest failed: %v", err)
	}

	bodyBytes, _ := io.ReadAll(result.Body)

	var openAIReq relaymodel.GeneralOpenAIRequest
	if err := json.Unmarshal(bodyBytes, &openAIReq); err != nil {
		t.Fatalf("failed to unmarshal result body: %v", err)
	}

	msgs := openAIReq.Messages
	// Expected: User, Synthetic Assistant, Tool
	if len(msgs) != 3 {
		t.Errorf("Expected 3 messages, got %d", len(msgs))

		for i, m := range msgs {
			t.Logf("Message %d: Role=%s", i, m.Role)
		}
	}

	if msgs[1].Role != "assistant" {
		t.Errorf("Expected msg[1] to be synthetic assistant, got %s", msgs[1].Role)
	}

	if len(msgs[1].ToolCalls) == 0 {
		t.Errorf("Expected synthetic assistant to have tool calls")
	}

	toolID := msgs[1].ToolCalls[0].ID
	if msgs[2].Role != "tool" {
		t.Errorf("Expected msg[2] to be tool, got %s", msgs[2].Role)
	}

	if msgs[2].ToolCallID != toolID {
		t.Errorf(
			"Expected tool msg ID %s to match assistant call ID %s",
			msgs[2].ToolCallID,
			toolID,
		)
	}
}

func TestConvertGeminiRequest_EmptyFunctionName(t *testing.T) {
	// Scenario: Request contains a function call with empty name (user report)
	requestJSON := `{
		"contents": [
			{
				"parts": [
					{"functionCall": {"args": null, "name": "codebase_investigator"}},
					{"functionCall": {"args": {}, "name": ""}}
				],
				"role": "model"
			}
		]
	}`

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1beta/models/gemini-pro:generateContent",
		strings.NewReader(requestJSON),
	)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")

	meta := &meta.Meta{
		ActualModel: "gpt-4o",
	}

	result, err := openai.ConvertGeminiRequest(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequest failed: %v", err)
	}

	bodyBytes, _ := io.ReadAll(result.Body)

	var openAIReq relaymodel.GeneralOpenAIRequest
	if err := json.Unmarshal(bodyBytes, &openAIReq); err != nil {
		t.Fatalf("failed to unmarshal result body: %v", err)
	}

	msgs := openAIReq.Messages
	if len(msgs) != 1 {
		t.Fatalf("Expected 1 message, got %d", len(msgs))
	}

	if msgs[0].Role != "assistant" {
		t.Errorf("Expected role assistant, got %s", msgs[0].Role)
	}

	// Should only have 1 tool call (codebase_investigator), the empty one should be filtered
	if len(msgs[0].ToolCalls) != 1 {
		t.Errorf("Expected 1 tool call, got %d", len(msgs[0].ToolCalls))
	}

	if msgs[0].ToolCalls[0].Function.Name != "codebase_investigator" {
		t.Errorf(
			"Expected tool name codebase_investigator, got %s",
			msgs[0].ToolCalls[0].Function.Name,
		)
	}
}

func TestConvertGeminiRequest_LongToolResponseID(t *testing.T) {
	// Scenario: Client sends FunctionResponse with an ID that is too long (>40 chars).
	// OpenAI requires tool_call_id to be <= 40 chars.
	// If we are synthesizing the call (because original call not found), we must ensure the ID is valid.
	longID := "this_is_a_very_long_id_that_exceeds_the_limit_of_40_characters_created_by_gemini_client"
	requestJSON := `{
		"contents": [
            {
                "parts": [
                    {
                        "functionResponse": {
                            "id": "` + longID + `",
                            "name": "read_file",
                            "response": {"content": "package main..."}
                        }
                    }
                ],
                "role": "user"
            }
		]
	}`

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1beta/models/gemini-pro:generateContent",
		strings.NewReader(requestJSON),
	)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")

	meta := &meta.Meta{
		ActualModel: "gpt-4o",
	}

	result, err := openai.ConvertGeminiRequest(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequest failed: %v", err)
	}

	bodyBytes, _ := io.ReadAll(result.Body)

	var openAIReq relaymodel.GeneralOpenAIRequest
	if err := json.Unmarshal(bodyBytes, &openAIReq); err != nil {
		t.Fatalf("failed to unmarshal result body: %v", err)
	}

	msgs := openAIReq.Messages
	// Expected: Synthetic Assistant, Tool
	if len(msgs) != 2 {
		t.Fatalf("Expected 2 messages, got %d", len(msgs))
	}

	// Check Synthetic Assistant ToolCall ID
	syntheticToolCallID := msgs[0].ToolCalls[0].ID
	if len(syntheticToolCallID) > 40 {
		t.Errorf(
			"Synthetic ToolCall ID is too long: %d chars. ID: %s",
			len(syntheticToolCallID),
			syntheticToolCallID,
		)
	}

	// Check Tool Message ToolCallID
	toolMsgID := msgs[1].ToolCallID
	if len(toolMsgID) > 40 {
		t.Errorf("Tool Message ID is too long: %d chars. ID: %s", len(toolMsgID), toolMsgID)
	}

	if syntheticToolCallID != toolMsgID {
		t.Errorf(
			"Mismatch between synthetic call ID (%s) and tool msg ID (%s)",
			syntheticToolCallID,
			toolMsgID,
		)
	}
}

func TestConvertGeminiRequest_ParametersJsonSchema(t *testing.T) {
	// Scenario: Request uses parametersJsonSchema instead of parameters (new Gemini API format)
	requestJSON := `
	{
		"tools": [
			{
				"functionDeclarations": [
					{
						"name": "list_directory",
						"description": "List files",
						"parametersJsonSchema": {
							"type": "object",
							"properties": {
								"dir_path": {"type": "string"}
							},
							"required": ["dir_path"]
						}
					}
				]
			}
		],
		"contents": [{"parts": [{"text": "Hello"}], "role": "user"}]
	}`

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1beta/models/gemini-pro:generateContent",
		strings.NewReader(requestJSON),
	)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")

	meta := &meta.Meta{
		ActualModel: "gpt-4o",
	}

	result, err := openai.ConvertGeminiRequest(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequest failed: %v", err)
	}

	bodyBytes, _ := io.ReadAll(result.Body)

	var openAIReq relaymodel.GeneralOpenAIRequest
	if err := json.Unmarshal(bodyBytes, &openAIReq); err != nil {
		t.Fatalf("failed to unmarshal result body: %v", err)
	}

	if len(openAIReq.Tools) != 1 {
		t.Fatalf("Expected 1 tool, got %d", len(openAIReq.Tools))
	}

	tool := openAIReq.Tools[0]
	if tool.Function.Parameters == nil {
		t.Errorf("Expected tool parameters to be populated from parametersJsonSchema, but was nil")
	}
}

func TestConvertOpenAIStreamToGemini_PartialToolCalls(t *testing.T) {
	// This test reproduces the issue where split tool calls result in empty name function calls.
	meta := &meta.Meta{
		ActualModel: "gpt-4o",
	}

	// Buffer state
	streamState := openai.NewGeminiStreamState()

	// Chunk 1: Name and partial args
	chunk1 := &relaymodel.ChatCompletionsStreamResponse{
		Choices: []*relaymodel.ChatCompletionsStreamResponseChoice{
			{
				Index: 0,
				Delta: relaymodel.Message{
					ToolCalls: []relaymodel.ToolCall{
						{
							Index: 0,
							Function: relaymodel.Function{
								Name:      "list_directory",
								Arguments: `{"dir_path":`,
							},
						},
					},
				},
			},
		},
	}

	// Chunk 2: Remaining args
	chunk2 := &relaymodel.ChatCompletionsStreamResponse{
		Choices: []*relaymodel.ChatCompletionsStreamResponseChoice{
			{
				Index: 0,
				Delta: relaymodel.Message{
					ToolCalls: []relaymodel.ToolCall{
						{
							Index: 0,
							Function: relaymodel.Function{
								Arguments: ` "."}`,
							},
						},
					},
				},
			},
		},
	}

	// Chunk 3: Finish reason (trigger flush)
	chunk3 := &relaymodel.ChatCompletionsStreamResponse{
		Choices: []*relaymodel.ChatCompletionsStreamResponseChoice{
			{
				Index:        0,
				FinishReason: relaymodel.FinishReasonToolCalls,
				Delta:        relaymodel.Message{},
			},
		},
	}

	// Process chunk 1
	resp1 := streamState.ConvertOpenAIStreamToGemini(meta, chunk1)
	if resp1 != nil {
		// Should be nil or empty because we are buffering
		if len(resp1.Candidates) > 0 {
			t.Errorf(
				"Chunk 1 should not produce candidates yet (buffering). Got candidates: %d",
				len(resp1.Candidates),
			)
		}
	}

	// Verify buffer state
	if len(streamState.ToolCallBuffer) != 1 {
		t.Errorf("Buffer should have 1 entry, got %d", len(streamState.ToolCallBuffer))
	}

	if state, ok := streamState.ToolCallBuffer["0-0"]; !ok {
		t.Errorf("Buffer missing key 0-0")
	} else {
		if state.Name != "list_directory" {
			t.Errorf("Buffer state name mismatch. Got %s", state.Name)
		}

		if state.Arguments != `{"dir_path":` {
			t.Errorf("Buffer state args mismatch")
		}
	}

	// Process chunk 2
	resp2 := streamState.ConvertOpenAIStreamToGemini(meta, chunk2)
	if resp2 != nil {
		if len(resp2.Candidates) > 0 {
			t.Errorf("Chunk 2 should not produce candidates yet")
		}
	}

	// Verify buffer state update
	if state, ok := streamState.ToolCallBuffer["0-0"]; ok {
		expectedArgs := `{"dir_path": "."}`
		if state.Arguments != expectedArgs {
			t.Errorf(
				"Buffer state args mismatch after chunk 2. Got %s, want %s",
				state.Arguments,
				expectedArgs,
			)
		}
	}

	// Process chunk 3 (Flush)
	resp3 := streamState.ConvertOpenAIStreamToGemini(meta, chunk3)
	if resp3 == nil || len(resp3.Candidates) == 0 {
		t.Fatalf("Chunk 3 should produce candidates (flush)")
	}

	part := resp3.Candidates[0].Content.Parts[0]
	if part.FunctionCall == nil {
		t.Fatalf("Flushed part should have function call")
	}

	if part.FunctionCall.Name != "list_directory" {
		t.Errorf("Flushed function call name mismatch. Got: %s", part.FunctionCall.Name)
	}

	if part.FunctionCall.Args == nil {
		t.Errorf("Flushed function call args should not be nil")
	}
}

func TestConvertOpenAIStreamToGemini_MultipleToolCalls_Order(t *testing.T) {
	// Scenario: Multiple tool calls in the same choice.
	// We must ensure they are flushed in the correct order (by index).
	meta := &meta.Meta{
		ActualModel: "gpt-4o",
	}
	streamState := openai.NewGeminiStreamState()

	// Chunk 1: Two tool calls start
	chunk1 := &relaymodel.ChatCompletionsStreamResponse{
		Choices: []*relaymodel.ChatCompletionsStreamResponseChoice{
			{
				Index: 0,
				Delta: relaymodel.Message{
					ToolCalls: []relaymodel.ToolCall{
						{
							Index: 0,
							Function: relaymodel.Function{
								Name:      "func_zero",
								Arguments: `{}`,
							},
						},
						{
							Index: 1,
							Function: relaymodel.Function{
								Name:      "func_one",
								Arguments: `{}`,
							},
						},
					},
				},
			},
		},
	}

	// Chunk 2: Finish (Flush)
	chunk2 := &relaymodel.ChatCompletionsStreamResponse{
		Choices: []*relaymodel.ChatCompletionsStreamResponseChoice{
			{
				Index:        0,
				FinishReason: relaymodel.FinishReasonToolCalls,
				Delta:        relaymodel.Message{},
			},
		},
	}

	// Process
	streamState.ConvertOpenAIStreamToGemini(meta, chunk1)
	resp := streamState.ConvertOpenAIStreamToGemini(meta, chunk2)

	if resp == nil || len(resp.Candidates) == 0 {
		t.Fatalf("Expected candidates")
	}

	parts := resp.Candidates[0].Content.Parts
	if len(parts) != 2 {
		t.Fatalf("Expected 2 parts, got %d", len(parts))
	}

	// Check order
	// We expect func_zero then func_one because index 0 comes before index 1
	name0 := parts[0].FunctionCall.Name
	name1 := parts[1].FunctionCall.Name

	// Note: With current map iteration, this MIGHT fail randomly if we don't sort.
	// To verify the bug, we might need to run this multiple times or check implementation.
	// But we want to FIX it.
	if name0 != "func_zero" || name1 != "func_one" {
		t.Errorf("Expected order [func_zero, func_one], got [%s, %s]", name0, name1)
	}
}

func TestConvertGeminiRequest_ToolsWithRequiredField(t *testing.T) {
	tests := []struct {
		name      string
		request   string
		checkFunc func(*testing.T, relaymodel.GeneralOpenAIRequest)
	}{
		{
			name: "null required field should be removed",
			request: `{
				"tools": [{
					"functionDeclarations": [{
						"name": "get_weather",
						"description": "Get weather info",
						"parameters": {
							"type": "object",
							"properties": {
								"location": {"type": "string"}
							},
							"required": null
						}
					}]
				}],
				"contents": [{"parts": [{"text": "Hello"}], "role": "user"}]
			}`,
			checkFunc: func(t *testing.T, openAIReq relaymodel.GeneralOpenAIRequest) {
				t.Helper()

				if len(openAIReq.Tools) != 1 {
					t.Fatalf("Expected 1 tool, got %d", len(openAIReq.Tools))
				}

				// Check that required field is removed
				if params, ok := openAIReq.Tools[0].Function.Parameters.(map[string]any); ok {
					_, hasRequired := params["required"]
					if hasRequired {
						t.Errorf("required field should be removed when it's null")
					}
				} else {
					t.Errorf(
						"Parameters should be a map, got %T",
						openAIReq.Tools[0].Function.Parameters,
					)
				}
			},
		},
		{
			name: "empty required array should be removed",
			request: `{
				"tools": [{
					"functionDeclarations": [{
						"name": "get_weather",
						"description": "Get weather info",
						"parameters": {
							"type": "object",
							"properties": {
								"location": {"type": "string"}
							},
							"required": []
						}
					}]
				}],
				"contents": [{"parts": [{"text": "Hello"}], "role": "user"}]
			}`,
			checkFunc: func(t *testing.T, openAIReq relaymodel.GeneralOpenAIRequest) {
				t.Helper()

				if len(openAIReq.Tools) != 1 {
					t.Fatalf("Expected 1 tool, got %d", len(openAIReq.Tools))
				}

				// Check that required field is removed
				if params, ok := openAIReq.Tools[0].Function.Parameters.(map[string]any); ok {
					_, hasRequired := params["required"]
					if hasRequired {
						t.Errorf("required field should be removed when it's empty array")
					}
				}
			},
		},
		{
			name: "valid required array should be kept",
			request: `{
				"tools": [{
					"functionDeclarations": [{
						"name": "get_weather",
						"description": "Get weather info",
						"parameters": {
							"type": "object",
							"properties": {
								"location": {"type": "string"}
							},
							"required": ["location"]
						}
					}]
				}],
				"contents": [{"parts": [{"text": "Hello"}], "role": "user"}]
			}`,
			checkFunc: func(t *testing.T, openAIReq relaymodel.GeneralOpenAIRequest) {
				t.Helper()

				if len(openAIReq.Tools) != 1 {
					t.Fatalf("Expected 1 tool, got %d", len(openAIReq.Tools))
				}

				// Check that required field is kept
				if params, ok := openAIReq.Tools[0].Function.Parameters.(map[string]any); ok {
					required, hasRequired := params["required"]
					if !hasRequired {
						t.Errorf("required field should be kept when it has values")
					}

					if reqArray, ok := required.([]any); ok {
						if len(reqArray) != 1 {
							t.Errorf("Expected 1 required field, got %d", len(reqArray))
						}

						if reqArray[0] != "location" {
							t.Errorf("Expected required field 'location', got %v", reqArray[0])
						}
					}
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(
				context.Background(),
				http.MethodPost,
				"/v1beta/models/gemini-pro:generateContent",
				strings.NewReader(tt.request),
			)
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}

			req.Header.Set("Content-Type", "application/json")

			meta := &meta.Meta{
				ActualModel: "gpt-4o",
			}

			result, err := openai.ConvertGeminiRequest(meta, req)
			if err != nil {
				t.Fatalf("ConvertGeminiRequest failed: %v", err)
			}

			bodyBytes, _ := io.ReadAll(result.Body)

			var openAIReq relaymodel.GeneralOpenAIRequest
			if err := json.Unmarshal(bodyBytes, &openAIReq); err != nil {
				t.Fatalf("failed to unmarshal result body: %v", err)
			}

			tt.checkFunc(t, openAIReq)
		})
	}
}

func TestConvertOpenAIToGeminiResponse_ContentFilterMapsToSafety(t *testing.T) {
	resp := openai.ConvertOpenAIToGeminiResponse(
		&meta.Meta{ActualModel: "gpt-4o"},
		&relaymodel.TextResponse{
			Choices: []*relaymodel.TextResponseChoice{
				{Index: 0, FinishReason: relaymodel.FinishReasonContentFilter},
			},
		},
	)

	require.Len(t, resp.Candidates, 1)
	assert.Equal(t, relaymodel.GeminiFinishReasonSafety, resp.Candidates[0].FinishReason)
}

func TestConvertOpenAIStreamToGemini_ContentFilterMapsToSafety(t *testing.T) {
	state := openai.NewGeminiStreamState()
	chunk := &relaymodel.ChatCompletionsStreamResponse{
		Choices: []*relaymodel.ChatCompletionsStreamResponseChoice{
			{Index: 0, FinishReason: relaymodel.FinishReasonContentFilter},
		},
	}

	resp := state.ConvertOpenAIStreamToGemini(&meta.Meta{ActualModel: "gpt-4o"}, chunk)

	require.NotNil(t, resp)
	require.Len(t, resp.Candidates, 1)
	assert.Equal(t, relaymodel.GeminiFinishReasonSafety, resp.Candidates[0].FinishReason)
}

func TestConvertOpenAIToGeminiResponse_PreservesRefusal(t *testing.T) {
	resp := openai.ConvertOpenAIToGeminiResponse(
		&meta.Meta{ActualModel: "gpt-4o"},
		&relaymodel.TextResponse{
			Choices: []*relaymodel.TextResponseChoice{
				{
					Index:        0,
					FinishReason: relaymodel.FinishReasonStop,
					Message: relaymodel.Message{
						Role:    "assistant",
						Refusal: "I can't help with that.",
					},
				},
			},
		},
	)

	require.Len(t, resp.Candidates, 1)
	require.Len(t, resp.Candidates[0].Content.Parts, 1)
	assert.Equal(t, "I can't help with that.", resp.Candidates[0].Content.Parts[0].Text)
}

func TestConvertOpenAIStreamToGemini_PreservesRefusalDelta(t *testing.T) {
	state := openai.NewGeminiStreamState()
	chunk := &relaymodel.ChatCompletionsStreamResponse{
		Choices: []*relaymodel.ChatCompletionsStreamResponseChoice{
			{
				Index: 0,
				Delta: relaymodel.Message{Refusal: "I can't help with that."},
			},
		},
	}

	resp := state.ConvertOpenAIStreamToGemini(&meta.Meta{ActualModel: "gpt-4o"}, chunk)

	require.NotNil(t, resp)
	require.Len(t, resp.Candidates, 1)
	require.Len(t, resp.Candidates[0].Content.Parts, 1)
	assert.Equal(t, "I can't help with that.", resp.Candidates[0].Content.Parts[0].Text)
}

func TestConvertGeminiRequest_StopSequences(t *testing.T) {
	requestJSON := `{
		"contents": [{"role":"user","parts":[{"text":"hello"}]}],
		"generationConfig": {
			"stopSequences": ["END", "STOP"]
		}
	}`

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1beta/models/gemini-pro:generateContent",
		strings.NewReader(requestJSON),
	)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	meta := &meta.Meta{ActualModel: "gpt-4o"}

	result, err := openai.ConvertGeminiRequest(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequest failed: %v", err)
	}

	bodyBytes, _ := io.ReadAll(result.Body)

	var openAIReq relaymodel.GeneralOpenAIRequest
	if err := json.Unmarshal(bodyBytes, &openAIReq); err != nil {
		t.Fatalf("failed to unmarshal result body: %v", err)
	}

	stop, ok := openAIReq.Stop.([]any)
	if !ok || len(stop) != 2 || stop[0] != "END" || stop[1] != "STOP" {
		t.Fatalf("expected stop [END STOP], got %#v", openAIReq.Stop)
	}
}

func TestConvertGeminiRequest_TopK(t *testing.T) {
	t.Parallel()

	const requestWithTopK = `{
		"contents": [{"role":"user","parts":[{"text":"hello"}]}],
		"generationConfig": {"topK": 40}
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
			name: "absent in the Gemini request",
			body: `{
				"contents": [{"role":"user","parts":[{"text":"hello"}]}],
				"generationConfig": {"temperature": 0.5}
			}`,
			forward:  true,
			wantTopK: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			httpReq := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1beta/models/gemini-pro:generateContent",
				strings.NewReader(tt.body),
			)
			httpReq.Header.Set("Content-Type", "application/json")

			var hooks []openai.OpenAIRequestHook
			if tt.forward {
				hooks = append(hooks, openai.ForwardGeminiTopK(httpReq))
			}

			m := &meta.Meta{
				ActualModel: "gpt-4o",
			}

			result, err := openai.ConvertGeminiRequest(m, httpReq, hooks...)
			require.NoError(t, err)

			var openAIReq map[string]any
			require.NoError(t, json.NewDecoder(result.Body).Decode(&openAIReq))
			assert.Equal(t, tt.wantTopK, openAIReq["top_k"])
		})
	}
}

func TestForwardTopK(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		hook     func(*http.Request) openai.OpenAIRequestHook
		body     string
		wantTopK int
	}{
		{
			name: "claude top_k is not a number",
			hook: openai.ForwardClaudeTopK,
			body: `{"top_k":"40"}`,
		},
		{
			name: "claude top_k is too large for an int",
			hook: openai.ForwardClaudeTopK,
			body: `{"top_k":1e300}`,
		},
		{
			name: "gemini without generation config",
			hook: openai.ForwardGeminiTopK,
			body: `{"contents":[]}`,
		},
		{
			name: "gemini topK is null",
			hook: openai.ForwardGeminiTopK,
			body: `{"generationConfig":{"topK":null}}`,
		},
		{
			name:     "gemini topK written as a float",
			hook:     openai.ForwardGeminiTopK,
			body:     `{"generationConfig":{"topK":40.0}}`,
			wantTopK: 40,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			httpReq := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/messages",
				strings.NewReader(tt.body),
			)
			httpReq.Header.Set("Content-Type", "application/json")

			openAIRequest := &relaymodel.GeneralOpenAIRequest{}
			require.NoError(t, tt.hook(httpReq)(openAIRequest))
			assert.Equal(t, tt.wantTopK, openAIRequest.TopK)
		})
	}
}

func TestConvertGeminiRequest_ForwardsSeedAndPenalties(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		requestJSON   string
		wantSeed      any
		wantPresence  any
		wantFrequency any
	}{
		{
			name: "forwards seed, presencePenalty and frequencyPenalty",
			requestJSON: `{
				"generationConfig": {
					"seed": 42,
					"presencePenalty": 0.5,
					"frequencyPenalty": -0.25
				},
				"contents": [{"role":"user","parts":[{"text":"hello"}]}]
			}`,
			wantSeed:      float64(42),
			wantPresence:  0.5,
			wantFrequency: -0.25,
		},
		{
			name: "forwards explicit zero penalties",
			requestJSON: `{
				"generationConfig": {
					"presencePenalty": 0,
					"frequencyPenalty": 0
				},
				"contents": [{"role":"user","parts":[{"text":"hello"}]}]
			}`,
			wantPresence:  float64(0),
			wantFrequency: float64(0),
		},
		{
			name: "omits fields when unset",
			requestJSON: `{
				"generationConfig": {
					"temperature": 0.7
				},
				"contents": [{"role":"user","parts":[{"text":"hello"}]}]
			}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			httpReq := httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1beta/models/gemini-2.5-pro:generateContent",
				strings.NewReader(tt.requestJSON),
			)
			httpReq.Header.Set("Content-Type", "application/json")

			m := &meta.Meta{
				ActualModel: "gpt-4o",
			}

			result, err := openai.ConvertGeminiRequest(m, httpReq)
			require.NoError(t, err)

			var openAIReq map[string]any
			require.NoError(t, json.NewDecoder(result.Body).Decode(&openAIReq))
			assert.Equal(t, tt.wantSeed, openAIReq["seed"])
			assert.Equal(t, tt.wantPresence, openAIReq["presence_penalty"])
			assert.Equal(t, tt.wantFrequency, openAIReq["frequency_penalty"])
		})
	}
}

func TestConvertGeminiRequest_NormalizesGeminiSchemaTypes(t *testing.T) {
	// Gemini Schema uses upper-case OpenAPI types (OBJECT, STRING, ...) and
	// int64 fields encoded as strings; OpenAI-compatible upstreams expect
	// lower-case JSON Schema types and numeric constraints.
	requestJSON := `{
		"contents": [{"parts": [{"text": "Hello"}], "role": "user"}],
		"tools": [{
			"functionDeclarations": [{
				"name": "get_weather",
				"parameters": {
					"type": "OBJECT",
					"properties": {
						"city": {"type": "STRING", "maxLength": "64"},
						"type": {"type": "STRING"},
						"days": {
							"type": "ARRAY",
							"minItems": "1",
							"items": {"type": "INTEGER"}
						},
						"unit": {"anyOf": [{"type": "STRING"}, {"type": "NULL"}]}
					},
					"required": ["city"]
				}
			}]
		}]
	}`

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1beta/models/gemini-pro:generateContent",
		strings.NewReader(requestJSON),
	)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")

	result, err := openai.ConvertGeminiRequest(&meta.Meta{ActualModel: "gpt-4o"}, req)
	require.NoError(t, err)

	bodyBytes, err := io.ReadAll(result.Body)
	require.NoError(t, err)

	var body struct {
		Tools []struct {
			Function struct {
				Parameters map[string]any `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	require.NoError(t, json.Unmarshal(bodyBytes, &body))
	require.Len(t, body.Tools, 1)

	params := body.Tools[0].Function.Parameters
	assert.Equal(t, "object", params["type"])

	props, ok := params["properties"].(map[string]any)
	require.True(t, ok)

	city, ok := props["city"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "string", city["type"])
	assert.InDelta(t, float64(64), city["maxLength"], 0)

	// A property literally named "type" must stay a property.
	typeProp, ok := props["type"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "string", typeProp["type"])

	days, ok := props["days"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "array", days["type"])
	assert.InDelta(t, float64(1), days["minItems"], 0)
	items, ok := days["items"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "integer", items["type"])

	unit, ok := props["unit"].(map[string]any)
	require.True(t, ok)
	anyOf, ok := unit["anyOf"].([]any)
	require.True(t, ok)
	require.Len(t, anyOf, 2)
	first, ok := anyOf[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "string", first["type"])

	second, ok := anyOf[1].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "null", second["type"])
}

func TestConvertGeminiRequest_NormalizesResponseSchema(t *testing.T) {
	t.Parallel()

	requestJSON := `{
		"contents": [{"role":"user","parts":[{"text":"Reply in JSON"}]}],
		"generationConfig": {
			"responseMimeType": "application/json",
			"responseSchema": {
				"type": "OBJECT",
				"properties": {
					"city": {"type": "STRING", "maxLength": "64"},
					"tags": {
						"type": "ARRAY",
						"minItems": "1",
						"items": {"type": "STRING"}
					}
				},
				"required": ["city"]
			}
		}
	}`

	assertNormalized := func(t *testing.T, schema map[string]any) {
		t.Helper()

		assert.Equal(t, "object", schema["type"])

		props, ok := schema["properties"].(map[string]any)
		require.True(t, ok)

		city, ok := props["city"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "string", city["type"])
		assert.InDelta(t, float64(64), city["maxLength"], 0)

		tags, ok := props["tags"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "array", tags["type"])
		assert.InDelta(t, float64(1), tags["minItems"], 0)

		items, ok := tags["items"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "string", items["type"])
	}

	t.Run("chat completions response_format", func(t *testing.T) {
		t.Parallel()

		req, err := http.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			"/v1beta/models/gpt-4o:generateContent",
			strings.NewReader(requestJSON),
		)
		require.NoError(t, err)

		result, err := openai.ConvertGeminiRequest(&meta.Meta{ActualModel: "gpt-4o"}, req)
		require.NoError(t, err)

		var got struct {
			ResponseFormat struct {
				Type       string `json:"type"`
				JSONSchema struct {
					Name   string         `json:"name"`
					Schema map[string]any `json:"schema"`
				} `json:"json_schema"`
			} `json:"response_format"`
		}
		require.NoError(t, json.NewDecoder(result.Body).Decode(&got))

		assert.Equal(t, "json_schema", got.ResponseFormat.Type)
		assertNormalized(t, got.ResponseFormat.JSONSchema.Schema)
	})

	t.Run("responses api text.format", func(t *testing.T) {
		t.Parallel()

		req, err := http.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			"/v1beta/models/gpt-5-codex:generateContent",
			strings.NewReader(requestJSON),
		)
		require.NoError(t, err)

		result, err := openai.ConvertGeminiToResponsesRequest(
			&meta.Meta{ActualModel: "gpt-5-codex"},
			req,
		)
		require.NoError(t, err)

		var got struct {
			Text struct {
				Format struct {
					Type   string         `json:"type"`
					Name   string         `json:"name"`
					Schema map[string]any `json:"schema"`
				} `json:"format"`
			} `json:"text"`
		}
		require.NoError(t, json.NewDecoder(result.Body).Decode(&got))

		assert.Equal(t, "json_schema", got.Text.Format.Type)
		assertNormalized(t, got.Text.Format.Schema)
	})
}

func TestConvertGeminiRequest_AllowedFunctionNamesMultiple(t *testing.T) {
	requestJSON := `{
		"contents": [{"role": "user", "parts": [{"text": "check weather or time"}]}],
		"tools": [{
			"functionDeclarations": [
				{"name": "get_weather", "description": "weather"},
				{"name": "get_time", "description": "time"},
				{"name": "delete_all", "description": "danger"}
			]
		}],
		"toolConfig": {
			"functionCallingConfig": {
				"mode": "ANY",
				"allowedFunctionNames": ["get_weather", "get_time"]
			}
		}
	}`

	t.Run("chat completions filters tools and sets tool_choice required", func(t *testing.T) {
		req, err := http.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			"/v1beta/models/gemini-pro:generateContent",
			strings.NewReader(requestJSON),
		)
		require.NoError(t, err)

		res, err := openai.ConvertGeminiRequest(&meta.Meta{ActualModel: "gpt-4o"}, req)
		require.NoError(t, err)

		var body struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
			ToolChoice any `json:"tool_choice"`
		}

		require.NoError(t, json.NewDecoder(res.Body).Decode(&body))

		assert.Equal(t, relaymodel.ToolChoiceRequired, body.ToolChoice)
		require.Len(t, body.Tools, 2)
		assert.Equal(t, "get_weather", body.Tools[0].Function.Name)
		assert.Equal(t, "get_time", body.Tools[1].Function.Name)
	})

	t.Run("responses api filters tools and sets tool_choice required", func(t *testing.T) {
		req, err := http.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			"/v1beta/models/gemini-pro:generateContent",
			strings.NewReader(requestJSON),
		)
		require.NoError(t, err)

		res, err := openai.ConvertGeminiToResponsesRequest(&meta.Meta{ActualModel: "gpt-5"}, req)
		require.NoError(t, err)

		var body struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
			ToolChoice any `json:"tool_choice"`
		}

		require.NoError(t, json.NewDecoder(res.Body).Decode(&body))

		assert.Equal(t, relaymodel.ToolChoiceRequired, body.ToolChoice)
		require.Len(t, body.Tools, 2)
		assert.Equal(t, "get_weather", body.Tools[0].Name)
		assert.Equal(t, "get_time", body.Tools[1].Name)
	})

	t.Run("single allowedFunctionName still forces that function", func(t *testing.T) {
		singleJSON := `{
			"contents": [{"role": "user", "parts": [{"text": "check weather"}]}],
			"tools": [{
				"functionDeclarations": [
					{"name": "get_weather", "description": "weather"},
					{"name": "get_time", "description": "time"}
				]
			}],
			"toolConfig": {
				"functionCallingConfig": {
					"mode": "ANY",
					"allowedFunctionNames": ["get_weather"]
				}
			}
		}`

		req, err := http.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			"/v1beta/models/gemini-pro:generateContent",
			strings.NewReader(singleJSON),
		)
		require.NoError(t, err)

		res, err := openai.ConvertGeminiRequest(&meta.Meta{ActualModel: "gpt-4o"}, req)
		require.NoError(t, err)

		var body struct {
			Tools      []any `json:"tools"`
			ToolChoice any   `json:"tool_choice"`
		}

		require.NoError(t, json.NewDecoder(res.Body).Decode(&body))

		assert.Len(t, body.Tools, 2)
		assert.Equal(t, map[string]any{
			"type":     relaymodel.ToolChoiceTypeFunction,
			"function": map[string]any{"name": "get_weather"},
		}, body.ToolChoice)
	})
}

func TestGeminiThinkingRoundTrip(t *testing.T) {
	const (
		call   = `"tool_calls":[{"id":"a","type":"function","function":{"name":"lookup","arguments":"{}"}}]`
		reply  = `{"choices":[{"message":{"role":"assistant","reasoning_content":"plan now","content":"ok",` + call + `},"finish_reason":"tool_calls"}]}`
		stream = `data: {"choices":[{"delta":{"reasoning_content":"plan "}}]}

data: {"choices":[{"delta":{"reasoning_content":"now","content":"ok",` + call + `},"finish_reason":"tool_calls"}]}

data: [DONE]

`
	)
	for name, a := range map[string]adaptor.Adaptor{
		"kimi-k3.2-flash":                    &moonshot.Adaptor{},
		"MiniMax-M4":                         &minimax.Adaptor{},
		"Ling-3.3-flash":                     &antling.Adaptor{},
		"kimi-k3-2-flash-261221":             &doubao.Adaptor{},
		"deepseek-v4-1-flash-261214":         &doubao.Adaptor{},
		"deepseek-v4-1-flash-economy-261214": &doubao.Adaptor{},
		"kimi-k2.5":                          &moonshot.Adaptor{},
	} {
		for mime, body := range map[string]string{"application/json": reply, "text/event-stream": stream} {
			t.Run(name+"/"+mime, func(t *testing.T) {
				mt := &meta.Meta{
					Mode:        mode.Gemini,
					ActualModel: name,
					OriginModel: name,
					Channel:     meta.ChannelMeta{BaseURL: a.DefaultBaseURL()},
				}
				w := httptest.NewRecorder()
				ctx, _ := gin.CreateTestContext(w)
				ctx.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
				_, respErr := a.DoResponse(mt, nil, ctx, &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {mime}},
					Body:       io.NopCloser(strings.NewReader(body)),
				})
				require.Nil(t, respErr)

				history := relaymodel.GeminiChatContent{Role: "model"}
				for line := range strings.Lines(w.Body.String()) {
					data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
					if data == "" || data == "[DONE]" {
						continue
					}

					var chunk relaymodel.GeminiChatResponse
					require.NoError(t, json.Unmarshal([]byte(data), &chunk))

					for _, candidate := range chunk.Candidates {
						history.Parts = append(history.Parts, candidate.Content.Parts...)
					}
				}

				require.NotEmpty(t, history.Parts)
				assert.Equal(t, name != "kimi-k2.5", history.Parts[0].Thought)

				raw, err := json.Marshal(history)
				require.NoError(t, err)

				const toolResult = `{"role":"user","parts":[{"functionResponse":{"name":"lookup","response":{"value":1}}}]}`

				request := `{"contents":[` + string(raw) + `,` + toolResult + `]}`
				req := httptest.NewRequestWithContext(
					t.Context(),
					http.MethodPost,
					"/",
					strings.NewReader(request),
				)
				res, err := a.ConvertRequest(mt, nil, req)
				require.NoError(t, err)

				var chat relaymodel.GeneralOpenAIRequest
				require.NoError(t, json.NewDecoder(res.Body).Decode(&chat))
				require.Len(t, chat.Messages, 2)
				msg := chat.Messages[0]
				require.Len(t, msg.ToolCalls, 1)
				assert.Equal(t, "lookup", msg.ToolCalls[0].Function.Name)
				assert.Equal(t, msg.ToolCalls[0].ID, chat.Messages[1].ToolCallID)
				assert.Equal(t, []any{map[string]any{"type": "text", "text": "ok"}}, msg.Content)

				if name == "kimi-k2.5" {
					assert.Empty(t, msg.ReasoningContent)
				} else {
					assert.Equal(t, "plan now", msg.ReasoningContent)
				}
			})
		}
	}
}
