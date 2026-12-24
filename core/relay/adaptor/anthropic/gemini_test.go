package anthropic_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

func TestConvertGeminiRequestToStruct_Tools(t *testing.T) {
	// JSON from user issue report (simplified)
	requestJSON := `{
		"contents": [
			{
				"parts": [{"text": "test"}],
				"role": "user"
			}
		],
		"tools": [
			{
				"functionDeclarations": [
					{
						"name": "list_directory",
						"description": "Lists files",
						"parametersJsonSchema": {
							"type": "object",
							"properties": {
								"dir_path": {"type": "string", "description": "path"}
							},
							"required": ["dir_path"]
						}
					}
				]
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
		ActualModel: "claude-3-sonnet-20240229",
	}

	claudeReq, err := anthropic.ConvertGeminiRequestToStruct(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
	}

	// Expectation: Tools should be populated
	if len(claudeReq.Tools) == 0 {
		t.Errorf("Expected tools to be populated, but got empty")
	} else {
		tool := claudeReq.Tools[0]
		if tool.Name != "list_directory" {
			t.Errorf("Expected tool name list_directory, got %s", tool.Name)
		}

		if tool.InputSchema == nil {
			t.Errorf(
				"Expected InputSchema to be populated (from parametersJsonSchema), but got nil",
			)
		}
	}
}

func TestConvertGeminiRequestToStruct_Tools_StandardParameters(t *testing.T) {
	// JSON with standard "parameters" field
	requestJSON := `{
		"contents": [
			{
				"parts": [{"text": "test"}],
				"role": "user"
			}
		],
		"tools": [
			{
				"functionDeclarations": [
					{
						"name": "get_weather",
						"description": "Get weather",
						"parameters": {
							"type": "object",
							"properties": {
								"location": {"type": "string", "description": "City"}
							},
							"required": ["location"]
						}
					}
				]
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
		ActualModel: "claude-3-sonnet-20240229",
	}

	claudeReq, err := anthropic.ConvertGeminiRequestToStruct(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
	}

	if len(claudeReq.Tools) == 0 {
		t.Errorf("Expected tools to be populated, but got empty")
	} else {
		tool := claudeReq.Tools[0]
		if tool.Name != "get_weather" {
			t.Errorf("Expected tool name get_weather, got %s", tool.Name)
		}

		if tool.InputSchema == nil {
			t.Errorf("Expected InputSchema to be populated (from parameters), but got nil")
		}

		if tool.InputSchema.Type != "object" {
			t.Errorf("Expected InputSchema type object, got %s", tool.InputSchema.Type)
		}
	}
}

func TestConvertGeminiRequestToStruct_TemperatureAndTopP(t *testing.T) {
	requestJSON := `{
		"contents": [
			{
				"parts": [{"text": "test"}],
				"role": "user"
			}
		],
		"generationConfig": {
			"temperature": 0.5,
			"topP": 0.9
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

	req.Header.Set("Content-Type", "application/json")

	meta := &meta.Meta{
		ActualModel: "claude-3-sonnet-20240229",
	}

	claudeReq, err := anthropic.ConvertGeminiRequestToStruct(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
	}

	if claudeReq.Temperature != nil && claudeReq.TopP != nil {
		t.Errorf("Expected only one of Temperature or TopP to be set, but got both")
	}

	if claudeReq.Temperature == nil {
		t.Errorf("Expected Temperature to be set")
	}
}

func TestConvertGeminiRequestToStruct_TopPOnly(t *testing.T) {
	requestJSON := `{
		"contents": [
			{
				"parts": [{"text": "test"}],
				"role": "user"
			}
		],
		"generationConfig": {
			"topP": 0.9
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

	req.Header.Set("Content-Type", "application/json")

	meta := &meta.Meta{
		ActualModel: "claude-3-sonnet-20240229",
	}

	claudeReq, err := anthropic.ConvertGeminiRequestToStruct(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
	}

	if claudeReq.Temperature != nil {
		t.Errorf("Expected Temperature to be nil, but got %v", claudeReq.Temperature)
	}

	if claudeReq.TopP == nil {
		t.Errorf("Expected TopP to be set")
	}
}

func TestConvertGeminiRequestToStruct_TemperatureOnly(t *testing.T) {
	requestJSON := `{
		"contents": [
			{
				"parts": [{"text": "test"}],
				"role": "user"
			}
		],
		"generationConfig": {
			"temperature": 0.5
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

	req.Header.Set("Content-Type", "application/json")

	meta := &meta.Meta{
		ActualModel: "claude-3-sonnet-20240229",
	}

	claudeReq, err := anthropic.ConvertGeminiRequestToStruct(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
	}

	if claudeReq.Temperature == nil {
		t.Errorf("Expected Temperature to be set")
	}

	if claudeReq.TopP != nil {
		t.Errorf("Expected TopP to be nil")
	}
}

func TestConvertGeminiRequestToStruct_NormalizesThinkingForAdaptiveModels(t *testing.T) {
	requestJSON := `{
		"contents": [
			{
				"parts": [{"text": "test"}],
				"role": "user"
			}
		],
		"generationConfig": {
			"maxOutputTokens": 4096,
			"thinkingConfig": {
				"thinkingBudget": 2048,
				"includeThoughts": true
			}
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

	req.Header.Set("Content-Type", "application/json")

	meta := &meta.Meta{
		ActualModel: "claude-opus-4-7",
	}

	claudeReq, err := anthropic.ConvertGeminiRequestToStruct(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
	}

	if claudeReq.Thinking == nil {
		t.Fatal("expected thinking to be set")
	}

	if claudeReq.Thinking.Type != relaymodel.ClaudeThinkingTypeAdaptive {
		t.Fatalf("expected adaptive thinking, got %s", claudeReq.Thinking.Type)
	}

	if claudeReq.Thinking.BudgetTokens != 0 {
		t.Fatalf("expected budget_tokens to be removed, got %d", claudeReq.Thinking.BudgetTokens)
	}
}

func TestConvertGeminiRequestToStruct_Opus47OmitsSamplingParams(t *testing.T) {
	requestJSON := `{
		"contents": [
			{
				"role": "user",
				"parts": [{"text": "Hello"}]
			}
		],
		"generationConfig": {
			"temperature": 0.7,
			"topK": 40,
			"topP": 0.9
		}
	}`

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1beta/models/claude-opus-4-7:generateContent",
		strings.NewReader(requestJSON),
	)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")

	m := &meta.Meta{
		ActualModel: "claude-opus-4-7",
	}

	claudeReq, err := anthropic.ConvertGeminiRequestToStruct(m, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
	}

	if claudeReq.Temperature != nil {
		t.Fatalf("expected Temperature to be nil, got %v", *claudeReq.Temperature)
	}

	if claudeReq.TopP != nil {
		t.Fatalf("expected TopP to be nil, got %v", *claudeReq.TopP)
	}

	if claudeReq.TopK != 0 {
		t.Fatalf("expected TopK to be 0, got %d", claudeReq.TopK)
	}
}

func TestConvertGeminiRequestToStruct_Claude56AdaptiveOnlyAndSampling(t *testing.T) {
	for _, modelName := range []string{"claude-opus-5-6", "claude-sonnet-5-6"} {
		t.Run(modelName+"/disabled strips thinking and sampling", func(t *testing.T) {
			requestJSON := `{
				"contents": [{"role": "user", "parts": [{"text": "Hello"}]}],
				"generationConfig": {
					"temperature": 0.7,
					"topP": 0.9,
					"topK": 40,
					"thinkingConfig": {"thinkingBudget": 0}
				}
			}`

			req, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1beta/models/"+modelName+":generateContent",
				strings.NewReader(requestJSON),
			)
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}

			claudeReq, err := anthropic.ConvertGeminiRequestToStruct(&meta.Meta{
				ActualModel: modelName,
				OriginModel: modelName,
			}, req)
			if err != nil {
				t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
			}

			if claudeReq.Thinking != nil {
				t.Fatalf("expected Thinking to be nil, got %+v", claudeReq.Thinking)
			}

			if claudeReq.Temperature != nil || claudeReq.TopP != nil || claudeReq.TopK != 0 {
				t.Fatalf(
					"expected sampling params to be omitted, got temp=%v topP=%v topK=%d",
					claudeReq.Temperature,
					claudeReq.TopP,
					claudeReq.TopK,
				)
			}
		})

		t.Run(modelName+"/adaptive preserves max_tokens and omits topP", func(t *testing.T) {
			requestJSON := `{
				"contents": [{"role": "user", "parts": [{"text": "Hello"}]}],
				"generationConfig": {
					"maxOutputTokens": 1000,
					"topP": 0.98,
					"thinkingConfig": {"thinkingBudget": 16384}
				}
			}`

			req, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1beta/models/"+modelName+":generateContent",
				strings.NewReader(requestJSON),
			)
			if err != nil {
				t.Fatalf("failed to create request: %v", err)
			}

			claudeReq, err := anthropic.ConvertGeminiRequestToStruct(&meta.Meta{
				ActualModel: modelName,
				OriginModel: modelName,
			}, req)
			if err != nil {
				t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
			}

			if claudeReq.MaxTokens != 1000 {
				t.Fatalf("expected MaxTokens 1000, got %d", claudeReq.MaxTokens)
			}

			if claudeReq.Thinking == nil ||
				claudeReq.Thinking.Type != relaymodel.ClaudeThinkingTypeAdaptive {
				t.Fatalf("expected adaptive thinking, got %+v", claudeReq.Thinking)
			}

			if claudeReq.OutputConfig == nil || claudeReq.OutputConfig.Effort == nil ||
				*claudeReq.OutputConfig.Effort != "high" {
				t.Fatalf("expected effort high, got %+v", claudeReq.OutputConfig)
			}

			if claudeReq.TopP != nil {
				t.Fatalf("expected TopP to be nil, got %v", *claudeReq.TopP)
			}
		})
	}
}

func TestClaudeGeminiUsageIncludesCache(t *testing.T) {
	m := &meta.Meta{ActualModel: "claude-sonnet-4"}
	usage := relaymodel.ClaudeUsage{
		InputTokens:              10,
		OutputTokens:             5,
		CacheReadInputTokens:     100,
		CacheCreationInputTokens: 20,
	}

	t.Run("non-stream", func(t *testing.T) {
		resp := anthropic.ConvertClaudeToGeminiResponse(m, &relaymodel.ClaudeResponse{Usage: usage})
		if resp.UsageMetadata == nil {
			t.Fatal("expected usage metadata")
		}

		if resp.UsageMetadata.PromptTokenCount != 130 ||
			resp.UsageMetadata.CachedContentTokenCount != 100 ||
			resp.UsageMetadata.TotalTokenCount != 135 {
			t.Fatalf("unexpected usage: %+v", resp.UsageMetadata)
		}
	})

	t.Run("stream message_delta", func(t *testing.T) {
		state := &anthropic.GeminiStreamState{}
		stop := relaymodel.ClaudeStopReasonEndTurn
		resp := state.ConvertClaudeStreamToGemini(m, &relaymodel.ClaudeStreamResponse{
			Type:  relaymodel.ClaudeStreamTypeMessageDelta,
			Delta: &relaymodel.ClaudeDelta{StopReason: &stop},
			Usage: usage.ToStreamUsage(),
		})

		if resp == nil || resp.UsageMetadata == nil {
			t.Fatal("expected usage metadata")
		}

		mu := resp.UsageMetadata.ToModelUsage()
		if int64(mu.InputTokens) != 130 || int64(mu.CachedTokens) != 100 ||
			int64(mu.OutputTokens) != 5 {
			t.Fatalf("unexpected billed usage: %+v", mu)
		}
	})

	t.Run("stream start then output-only delta", func(t *testing.T) {
		state := &anthropic.GeminiStreamState{}
		state.ConvertClaudeStreamToGemini(m, &relaymodel.ClaudeStreamResponse{
			Type: relaymodel.ClaudeStreamTypeMessageStart,
			Message: &relaymodel.ClaudeResponse{Usage: relaymodel.ClaudeUsage{
				InputTokens:              10,
				CacheReadInputTokens:     100,
				CacheCreationInputTokens: 20,
			}},
		})

		stop := relaymodel.ClaudeStopReasonEndTurn
		resp := state.ConvertClaudeStreamToGemini(m, &relaymodel.ClaudeStreamResponse{
			Type:  relaymodel.ClaudeStreamTypeMessageDelta,
			Delta: &relaymodel.ClaudeDelta{StopReason: &stop},
			Usage: &relaymodel.ClaudeStreamUsage{OutputTokens: new(int64(5))},
		})

		if resp == nil || resp.UsageMetadata == nil {
			t.Fatal("expected usage metadata")
		}

		mu := resp.UsageMetadata.ToModelUsage()
		if int64(mu.InputTokens) != 130 || int64(mu.CachedTokens) != 100 ||
			int64(mu.OutputTokens) != 5 {
			t.Fatalf("unexpected billed usage: %+v", mu)
		}
	})
}

func TestGeminiStreamHandlerBillsLikeNonStream(t *testing.T) {
	gin.SetMode(gin.TestMode)

	m := &meta.Meta{ActualModel: "claude-sonnet-4"}
	start := `{"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":10,` +
		`"cache_read_input_tokens":100,"cache_creation_input_tokens":20,` +
		`"server_tool_use":{"web_search_requests":2}}}}`
	update := `{"type":"message_delta","usage":{"cache_read_input_tokens":0,"cache_creation_input_tokens":25}}`
	final := `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`
	body := "data: " + start + "\n\ndata: " + update + "\n\ndata: " + final + "\n\ndata: [DONE]\n\n"

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)

	got, errResp := anthropic.GeminiStreamHandler(m, c, &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
	})
	if errResp != nil {
		t.Fatalf("unexpected error: %v", errResp)
	}

	want := relaymodel.ClaudeUsage{
		InputTokens:              10,
		OutputTokens:             5,
		CacheCreationInputTokens: 25,
		ServerToolUse:            &relaymodel.ClaudeServerToolUse{WebSearchRequests: 2},
	}
	exp := want.ToOpenAIUsage().ToModelUsage()

	if got.Usage != exp {
		t.Fatalf("stream usage %+v != non-stream usage %+v", got.Usage, exp)
	}
}

func TestClaudeStopReasonToGeminiFinishReason(t *testing.T) {
	m := &meta.Meta{}

	cases := []struct {
		claude string
		want   string
	}{
		{relaymodel.ClaudeStopReasonEndTurn, relaymodel.GeminiFinishReasonStop},
		{relaymodel.ClaudeStopReasonToolUse, relaymodel.GeminiFinishReasonStop},
		{relaymodel.ClaudeStopReasonMaxTokens, relaymodel.GeminiFinishReasonMaxTokens},
		{relaymodel.ClaudeStopReasonContextLimit, relaymodel.GeminiFinishReasonMaxTokens},
		{relaymodel.ClaudeStopReasonRefusal, relaymodel.GeminiFinishReasonSafety},
	}

	for _, tc := range cases {
		t.Run("non-stream "+tc.claude, func(t *testing.T) {
			resp := anthropic.ConvertClaudeToGeminiResponse(m, &relaymodel.ClaudeResponse{
				StopReason: tc.claude,
			})
			if got := resp.Candidates[0].FinishReason; got != tc.want {
				t.Fatalf("finish reason = %q, want %q", got, tc.want)
			}
		})

		t.Run("stream "+tc.claude, func(t *testing.T) {
			state := &anthropic.GeminiStreamState{}
			stop := tc.claude

			resp := state.ConvertClaudeStreamToGemini(m, &relaymodel.ClaudeStreamResponse{
				Type:  relaymodel.ClaudeStreamTypeMessageDelta,
				Delta: &relaymodel.ClaudeDelta{StopReason: &stop},
			})
			if resp == nil || len(resp.Candidates) == 0 {
				t.Fatal("expected a candidate")
			}

			if got := resp.Candidates[0].FinishReason; got != tc.want {
				t.Fatalf("finish reason = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConvertGeminiRequestToStruct_StopSequences(t *testing.T) {
	requestJSON := `{
		"contents": [
			{
				"parts": [{"text": "test"}],
				"role": "user"
			}
		],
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

	req.Header.Set("Content-Type", "application/json")

	meta := &meta.Meta{
		ActualModel: "claude-3-sonnet-20240229",
	}

	claudeReq, err := anthropic.ConvertGeminiRequestToStruct(meta, req)
	if err != nil {
		t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
	}

	if !reflect.DeepEqual(claudeReq.StopSequences, []string{"END", "STOP"}) {
		t.Fatalf("expected stop sequences [END STOP], got %#v", claudeReq.StopSequences)
	}
}

func TestConvertGeminiRequestToStruct_Tools_NormalizesGeminiSchemaTypes(t *testing.T) {
	requestJSON := `{
		"contents": [{"parts": [{"text": "test"}], "role": "user"}],
		"tools": [{
			"functionDeclarations": [{
				"name": "get_weather",
				"parameters": {
					"type": "OBJECT",
					"properties": {
						"city": {"type": "STRING"},
						"days": {"type": "ARRAY", "items": {"type": "INTEGER"}}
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
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}

	req.Header.Set("Content-Type", "application/json")

	claudeReq, err := anthropic.ConvertGeminiRequestToStruct(
		&meta.Meta{ActualModel: "claude-3-sonnet-20240229"},
		req,
	)
	if err != nil {
		t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
	}

	if len(claudeReq.Tools) != 1 || claudeReq.Tools[0].InputSchema == nil {
		t.Fatalf("expected one tool with input schema, got %+v", claudeReq.Tools)
	}

	schema := claudeReq.Tools[0].InputSchema
	if schema.Type != "object" {
		t.Errorf("expected input_schema.type object, got %s", schema.Type)
	}

	want := map[string]any{
		"city": map[string]any{"type": "string"},
		"days": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
	}
	if !reflect.DeepEqual(schema.Properties, want) {
		t.Errorf("expected lower-case property types %v, got %v", want, schema.Properties)
	}
}

func TestConvertGeminiRequestToStruct_AllowedFunctionNamesMultiple(t *testing.T) {
	t.Run("multiple allowedFunctionNames filter tools and use tool_choice any", func(t *testing.T) {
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

		claudeReq, err := anthropic.ConvertGeminiRequestToStruct(
			&meta.Meta{ActualModel: "claude-3-sonnet-20240229"},
			req,
		)
		if err != nil {
			t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
		}

		wantChoice := map[string]any{"type": relaymodel.ToolChoiceAny}
		if !reflect.DeepEqual(claudeReq.ToolChoice, wantChoice) {
			t.Errorf("expected tool_choice %v, got %v", wantChoice, claudeReq.ToolChoice)
		}

		if len(claudeReq.Tools) != 2 {
			t.Fatalf("expected 2 filtered tools, got %d", len(claudeReq.Tools))
		}

		if claudeReq.Tools[0].Name != "get_weather" || claudeReq.Tools[1].Name != "get_time" {
			t.Errorf(
				"expected filtered tools [get_weather get_time], got [%s %s]",
				claudeReq.Tools[0].Name,
				claudeReq.Tools[1].Name,
			)
		}
	})

	t.Run("single allowedFunctionName still forces that tool", func(t *testing.T) {
		requestJSON := `{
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
			strings.NewReader(requestJSON),
		)
		if err != nil {
			t.Fatalf("failed to create request: %v", err)
		}

		req.Header.Set("Content-Type", "application/json")

		claudeReq, err := anthropic.ConvertGeminiRequestToStruct(
			&meta.Meta{ActualModel: "claude-3-sonnet-20240229"},
			req,
		)
		if err != nil {
			t.Fatalf("ConvertGeminiRequestToStruct failed: %v", err)
		}

		wantChoice := map[string]any{"type": relaymodel.ToolChoiceTypeTool, "name": "get_weather"}
		if !reflect.DeepEqual(claudeReq.ToolChoice, wantChoice) {
			t.Errorf("expected tool_choice %v, got %v", wantChoice, claudeReq.ToolChoice)
		}

		if len(claudeReq.Tools) != 2 {
			t.Fatalf("expected 2 tools, got %d", len(claudeReq.Tools))
		}
	})
}

func TestGeminiClaude46KeepsTopK(t *testing.T) {
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost,
		"/v1beta/models/claude-sonnet-4-6:generateContent", strings.NewReader(`{
			"contents":[{"role":"user","parts":[{"text":"hi"}]}],
			"generationConfig":{"topK":40}
		}`))

	got, err := anthropic.ConvertGeminiRequestToStruct(&meta.Meta{
		ActualModel: "claude-sonnet-4-6",
	}, req)
	if err != nil {
		t.Fatal(err)
	}

	if got.TopK != 40 {
		t.Fatalf("expected top_k=40, got %d", got.TopK)
	}
}
