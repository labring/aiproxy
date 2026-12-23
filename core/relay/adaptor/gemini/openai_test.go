package gemini_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/gemini"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertRequestPreservesSystemMessages(t *testing.T) {
	t.Parallel()

	requestMeta := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeGoogleGemini},
		mode.Gemini,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{
		"model": "gemini-2.5-flash",
		"messages": [
			{"role": "system", "content": "Answer in Spanish."},
			{"role": "user", "content": "Say hello."},
			{"role": "system", "content": "Keep it brief."}
		]
	}`),
	)

	result, err := gemini.ConvertRequest(requestMeta, req)
	require.NoError(t, err)

	var converted relaymodel.GeminiChatRequest
	require.NoError(t, json.NewDecoder(result.Body).Decode(&converted))
	require.NotNil(t, converted.SystemInstruction)
	assert.Equal(t, []*relaymodel.GeminiPart{
		{Text: "Answer in Spanish."},
		{Text: "Keep it brief."},
	}, converted.SystemInstruction.Parts)
	require.Len(t, converted.Contents, 1)
	assert.Equal(t, relaymodel.RoleUser, converted.Contents[0].Role)
	assert.Equal(t, []*relaymodel.GeminiPart{{Text: "Say hello."}}, converted.Contents[0].Parts)
}

func TestConvertRequestMapsDeveloperMessagesToSystemInstruction(t *testing.T) {
	t.Parallel()

	requestMeta := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeGoogleGemini},
		mode.Gemini,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{
		"model": "gemini-2.5-flash",
		"messages": [
			{"role": "developer", "content": "Answer in Spanish."},
			{"role": "user", "content": "Say hello."}
		]
	}`),
	)

	result, err := gemini.ConvertRequest(requestMeta, req)
	require.NoError(t, err)

	var converted relaymodel.GeminiChatRequest
	require.NoError(t, json.NewDecoder(result.Body).Decode(&converted))
	require.NotNil(t, converted.SystemInstruction)
	assert.Equal(t, []*relaymodel.GeminiPart{
		{Text: "Answer in Spanish."},
	}, converted.SystemInstruction.Parts)
	require.Len(t, converted.Contents, 1)
	assert.Equal(t, relaymodel.RoleUser, converted.Contents[0].Role)
	assert.Equal(t, []*relaymodel.GeminiPart{{Text: "Say hello."}}, converted.Contents[0].Parts)
}

func TestConvertRequest_JsonObject(t *testing.T) {
	// Setup metadata
	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.Gemini,
		"gemini-1.5-pro",
		model.ModelConfig{},
	)

	// Create OpenAI request with response_format: {"type": "json_object"}
	openAIReq := relaymodel.GeneralOpenAIRequest{
		Model: "gemini-1.5-pro",
		Messages: []relaymodel.Message{
			{
				Role:    "user",
				Content: "Hello, give me JSON",
			},
		},
		ResponseFormat: &relaymodel.ResponseFormat{
			Type: "json_object",
		},
	}

	jsonData, _ := sonic.Marshal(openAIReq)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)

	// Convert request
	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	// Parse body to check GenerationConfig
	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)

	// Verify GenerationConfig.ResponseMimeType is "application/json"
	assert.NotNil(t, geminiReq.GenerationConfig)
	assert.Equal(t, "application/json", geminiReq.GenerationConfig.ResponseMimeType)
}

func TestConvertRequest_TTSModelSetsAudioModalityAndSpeechConfig(t *testing.T) {
	t.Parallel()

	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-flash-tts",
		model.ModelConfig{},
	)

	openAIReq := relaymodel.GeneralOpenAIRequest{
		Model: "gemini-2.5-flash-tts",
		Messages: []relaymodel.Message{
			{
				Role:    relaymodel.RoleUser,
				Content: "Say hello.",
			},
		},
		Audio: &relaymodel.Audio{
			Voice: "Puck",
		},
	}

	jsonData, err := sonic.Marshal(openAIReq)
	assert.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)
	assert.NoError(t, err)

	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, err := io.ReadAll(result.Body)
	assert.NoError(t, err)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.NotNil(t, geminiReq.GenerationConfig)
	assert.Equal(
		t,
		[]string{relaymodel.GeminiModalityAudio},
		geminiReq.GenerationConfig.ResponseModalities,
	)
	assert.NotNil(t, geminiReq.GenerationConfig.SpeechConfig)
	assert.NotNil(t, geminiReq.GenerationConfig.SpeechConfig.VoiceConfig)
	assert.NotNil(
		t,
		geminiReq.GenerationConfig.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig,
	)
	assert.Equal(
		t,
		"Puck",
		geminiReq.GenerationConfig.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName,
	)
	assert.Nil(t, geminiReq.GenerationConfig.ThinkingConfig)
}

func TestConvertTTSRequestMapsOpenAISpeechToGemini(t *testing.T) {
	t.Parallel()

	channel := &model.Channel{Type: model.ChannelTypeGoogleGemini}
	meta := meta.NewMeta(
		channel,
		mode.AudioSpeech,
		"gemini-2.5-flash-tts",
		model.ModelConfig{},
	)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/audio/speech",
		bytes.NewBufferString(
			`{"model":"gemini-2.5-flash-tts","input":"Say hello.","voice":"Kore"}`,
		),
	)
	assert.NoError(t, err)

	result, err := gemini.ConvertTTSRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, err := io.ReadAll(result.Body)
	assert.NoError(t, err)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.Len(t, geminiReq.Contents, 1)
	assert.Equal(t, "Say hello.", geminiReq.Contents[0].Parts[0].Text)
	assert.Equal(
		t,
		[]string{relaymodel.GeminiModalityAudio},
		geminiReq.GenerationConfig.ResponseModalities,
	)
	assert.Equal(
		t,
		"Kore",
		geminiReq.GenerationConfig.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName,
	)
}

func TestTTSHandlerReturnsAudioOutputTokensForPricing(t *testing.T) {
	gin.SetMode(gin.TestMode)

	adaptor := &gemini.Adaptor{}
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		"/v1/audio/speech",
		nil,
	)

	m := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeGoogleGemini},
		mode.AudioSpeech,
		"gemini-2.5-flash-tts",
		model.ModelConfig{},
	)
	m.RequestUsage.InputTokens = 10

	audioData := base64.StdEncoding.EncodeToString([]byte("audio bytes"))
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body: io.NopCloser(bytes.NewBufferString(`{
			"candidates": [{
				"content": {
					"parts": [{
						"inlineData": {
							"mimeType": "audio/wav",
							"data": "` + audioData + `"
						}
					}]
				},
				"finishReason": "STOP"
			}],
			"usageMetadata": {
				"promptTokenCount": 10,
				"candidatesTokenCount": 20,
				"totalTokenCount": 30,
				"promptTokensDetails": [{"modality": "TEXT", "tokenCount": 10}],
				"candidatesTokensDetails": [{"modality": "AUDIO", "tokenCount": 20}]
			}
		}`)),
	}

	result, err := adaptor.DoResponse(m, nil, ctx, resp)
	assert.Nil(t, err)
	assert.Equal(t, model.ZeroNullInt64(20), result.Usage.OutputTokens)
	assert.Equal(t, model.ZeroNullInt64(20), result.Usage.AudioOutputTokens)
	assert.Equal(t, model.ZeroNullInt64(30), result.Usage.TotalTokens)
}

func TestTTSHandlerSSEUsage(t *testing.T) {
	t.Parallel()

	audioData := base64.StdEncoding.EncodeToString([]byte("audio bytes"))

	for _, tc := range []struct {
		name          string
		usageJSON     string
		wantUsageJSON string
		wantInput     int64
		wantOutput    int64
		wantTotal     int64
	}{
		{
			name: "with usageMetadata emits token usage",
			usageJSON: `,"usageMetadata": {
				"promptTokenCount": 10,
				"candidatesTokenCount": 20,
				"totalTokenCount": 30,
				"candidatesTokensDetails": [{"modality": "AUDIO", "tokenCount": 20}]
			}`,
			wantUsageJSON: `"usage":{"input_tokens":10,"output_tokens":20,"total_tokens":30}`,
			wantInput:     10,
			wantOutput:    20,
			wantTotal:     30,
		},
		{
			name: "total below input plus output is normalized",
			usageJSON: `,"usageMetadata": {
				"promptTokenCount": 10,
				"candidatesTokenCount": 20,
				"totalTokenCount": 15,
				"candidatesTokensDetails": [{"modality": "AUDIO", "tokenCount": 20}]
			}`,
			wantUsageJSON: `"usage":{"input_tokens":10,"output_tokens":20,"total_tokens":30}`,
			wantInput:     10,
			wantOutput:    20,
			wantTotal:     30,
		},
		{
			name:          "without usageMetadata falls back to input count with zero output",
			wantUsageJSON: `"usage":{"input_tokens":10,"output_tokens":0,"total_tokens":10}`,
			wantInput:     10,
			wantOutput:    0,
			wantTotal:     10,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			adaptor := &gemini.Adaptor{}
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"/v1/audio/speech",
				nil,
			)

			m := meta.NewMeta(
				&model.Channel{Type: model.ChannelTypeGoogleGemini},
				mode.AudioSpeech,
				"gemini-2.5-flash-tts",
				model.ModelConfig{},
			)
			m.Set("stream_format", "sse")
			m.RequestUsage.InputTokens = 10

			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body: io.NopCloser(bytes.NewBufferString(`{
					"candidates": [{
						"content": {
							"parts": [{
								"inlineData": {
									"mimeType": "audio/wav",
									"data": "` + audioData + `"
								}
							}]
						},
						"finishReason": "STOP"
					}]` + tc.usageJSON + `
				}`)),
			}

			result, err := adaptor.DoResponse(m, nil, ctx, resp)
			assert.Nil(t, err)
			assert.EqualValues(t, tc.wantInput, result.Usage.InputTokens)
			assert.EqualValues(t, tc.wantOutput, result.Usage.OutputTokens)
			assert.EqualValues(t, tc.wantOutput, result.Usage.AudioOutputTokens)
			assert.EqualValues(t, tc.wantTotal, result.Usage.TotalTokens)

			body := recorder.Body.String()
			assert.Contains(t, body, tc.wantUsageJSON)
		})
	}
}

func TestConvertRequest_JsonSchema(t *testing.T) {
	// Setup metadata
	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.Gemini,
		"gemini-1.5-pro",
		model.ModelConfig{},
	)

	// Create OpenAI request with response_format: {"type": "json_schema", "json_schema": {"schema": {"type": "object", "properties": {"foo": {"type": "string"}}, "additionalProperties": false, "$schema": "http://json-schema.org/draft-07/schema#"}}}
	openAIReq := relaymodel.GeneralOpenAIRequest{
		Model: "gemini-1.5-pro",
		Messages: []relaymodel.Message{
			{
				Role:    "user",
				Content: "Hello, give me JSON",
			},
		},
		ResponseFormat: &relaymodel.ResponseFormat{
			Type: "json_schema",
			JSONSchema: &relaymodel.JSONSchema{
				Schema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"foo": map[string]any{
							"type": "string",
						},
					},
					"additionalProperties": false,
					"$schema":              "http://json-schema.org/draft-07/schema#",
				},
				Name: "test_schema",
			},
		},
	}

	jsonData, _ := sonic.Marshal(openAIReq)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)

	// Convert request
	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	// Parse body to check GenerationConfig
	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)

	// Verify GenerationConfig
	assert.NotNil(t, geminiReq.GenerationConfig)
	assert.Equal(t, "application/json", geminiReq.GenerationConfig.ResponseMimeType)
	assert.NotNil(t, geminiReq.GenerationConfig.ResponseSchema)

	schema := geminiReq.GenerationConfig.ResponseSchema

	// Check if unsupported fields are removed
	_, hasSchema := schema["$schema"]
	assert.False(t, hasSchema, "Expected $schema to be removed")

	_, hasAdditionalProperties := schema["additionalProperties"]
	assert.False(t, hasAdditionalProperties, "Expected additionalProperties to be removed")
}

func TestConvertRequest_Gemini25FlashLiteDoesNotAutoInjectThinkingConfig(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeVertexAI,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-flash-lite",
		model.ModelConfig{},
	)

	openAIReq := relaymodel.GeneralOpenAIRequest{
		Model: "gemini-2.5-flash-lite",
		Messages: []relaymodel.Message{
			{
				Role:    "user",
				Content: "Hello",
			},
		},
	}

	jsonData, _ := sonic.Marshal(openAIReq)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)

	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.NotNil(t, geminiReq.GenerationConfig)
	assert.Nil(t, geminiReq.GenerationConfig.ThinkingConfig)
}

func TestConvertRequest_Gemini25ProAutoInjectsThinkingConfig(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeVertexAI,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-pro",
		model.ModelConfig{},
	)

	openAIReq := relaymodel.GeneralOpenAIRequest{
		Model: "gemini-2.5-pro",
		Messages: []relaymodel.Message{
			{
				Role:    "user",
				Content: "Hello",
			},
		},
	}

	jsonData, _ := sonic.Marshal(openAIReq)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)

	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.NotNil(t, geminiReq.GenerationConfig)
	assert.NotNil(t, geminiReq.GenerationConfig.ThinkingConfig)
	assert.True(t, geminiReq.GenerationConfig.ThinkingConfig.IncludeThoughts)
}

func TestConvertRequest_ReasoningEffortToThinkingConfig(t *testing.T) {
	tests := []struct {
		name             string
		modelName        string
		reasoningEffort  string
		expectedBudget   *int
		expectedLevel    string
		expectedThoughts bool
	}{
		{
			name:             "gemini 2.5 uses thinking budget",
			modelName:        "gemini-2.5-pro",
			reasoningEffort:  "high",
			expectedBudget:   new(16384),
			expectedThoughts: true,
		},
		{
			name:             "gemini 3 pro uses thinking level",
			modelName:        "gemini-3-pro",
			reasoningEffort:  "high",
			expectedLevel:    "high",
			expectedThoughts: false,
		},
		{
			name:             "gemini 2.5 flash disables thinking with none",
			modelName:        "gemini-2.5-flash",
			reasoningEffort:  "none",
			expectedBudget:   new(0),
			expectedThoughts: false,
		},
		{
			name:             "gemini 2.5 pro none uses minimum budget",
			modelName:        "gemini-2.5-pro",
			reasoningEffort:  "none",
			expectedBudget:   new(128),
			expectedThoughts: false,
		},
		{
			name:             "gemini 3 pro cannot disable thinking",
			modelName:        "gemini-3-pro",
			reasoningEffort:  "none",
			expectedLevel:    "low",
			expectedThoughts: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			channel := &model.Channel{
				Type: model.ChannelTypeGoogleGemini,
			}
			meta := meta.NewMeta(
				channel,
				mode.ChatCompletions,
				tt.modelName,
				model.ModelConfig{},
			)

			openAIReq := relaymodel.GeneralOpenAIRequest{
				Model:           tt.modelName,
				ReasoningEffort: &tt.reasoningEffort,
				Messages: []relaymodel.Message{
					{
						Role:    "user",
						Content: "hello",
					},
				},
			}

			jsonData, _ := sonic.Marshal(openAIReq)
			req, _ := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"http://localhost/v1/chat/completions",
				bytes.NewBuffer(jsonData),
			)

			result, err := gemini.ConvertRequest(meta, req)
			assert.NoError(t, err)

			bodyBytes, _ := io.ReadAll(result.Body)

			var geminiReq relaymodel.GeminiChatRequest

			err = json.Unmarshal(bodyBytes, &geminiReq)
			assert.NoError(t, err)
			assert.NotNil(t, geminiReq.GenerationConfig)
			assert.NotNil(t, geminiReq.GenerationConfig.ThinkingConfig)

			if tt.expectedBudget != nil {
				assert.NotNil(t, geminiReq.GenerationConfig.ThinkingConfig.ThinkingBudget)
				assert.Equal(
					t,
					*tt.expectedBudget,
					*geminiReq.GenerationConfig.ThinkingConfig.ThinkingBudget,
				)
			} else {
				assert.Nil(t, geminiReq.GenerationConfig.ThinkingConfig.ThinkingBudget)
			}

			assert.Equal(
				t,
				tt.expectedLevel,
				geminiReq.GenerationConfig.ThinkingConfig.ThinkingLevel,
			)
			assert.Equal(
				t,
				tt.expectedThoughts,
				geminiReq.GenerationConfig.ThinkingConfig.IncludeThoughts,
			)
		})
	}
}

func TestConvertRequest_HeliumThinkingLevels(t *testing.T) {
	for _, tc := range []struct {
		name, modelName, actualModel, effort, nativeLevel, wantLevel string
	}{
		{"minimal", "gemini-helium", "", "minimal", "", "minimal"},
		{"low", "gemini-helium", "", "low", "", "low"},
		{"medium", "gemini-helium", "", "medium", "", "medium"},
		{"high", "gemini-helium", "", "high", "", "high"},
		{"xhigh", "gemini-helium", "", "xhigh", "", "xhigh"},
		{"provider default", "gemini-helium", "", "", "", ""},
		{"native override", "gemini-helium", "", "xhigh", "low", "low"},
		{"mapped alias", "chat", "models/gemini-helium", "xhigh", "", "xhigh"},
		{"origin first", "gemini-3-flash", "gemini-helium", "xhigh", "", "high"},
		{"legacy pro", "gemini-3-pro", "", "xhigh", "", "high"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := meta.NewMeta(
				&model.Channel{Type: model.ChannelTypeGoogleGemini},
				mode.ChatCompletions,
				tc.modelName,
				model.ModelConfig{},
			)
			if tc.actualModel != "" {
				m.ActualModel = tc.actualModel
			}

			input := map[string]any{
				"model":    tc.modelName,
				"messages": []relaymodel.Message{{Role: "user", Content: "hello"}},
			}
			if tc.effort != "" {
				input["reasoning_effort"] = tc.effort
			}

			if tc.nativeLevel != "" {
				input["generationConfig"] = map[string]any{
					"thinkingConfig": map[string]string{"thinkingLevel": tc.nativeLevel},
				}
			}

			data, err := json.Marshal(input)
			require.NoError(t, err)
			req := httptest.NewRequestWithContext(
				t.Context(), http.MethodPost, "/v1/chat/completions", bytes.NewReader(data),
			)
			result, err := (&gemini.Adaptor{}).ConvertRequest(m, nil, req)
			require.NoError(t, err)

			var output struct {
				GenerationConfig map[string]json.RawMessage `json:"generationConfig"`
			}
			require.NoError(t, json.NewDecoder(result.Body).Decode(&output))

			if tc.wantLevel == "" {
				assert.NotContains(t, output.GenerationConfig, "thinkingConfig")
				return
			}

			var thinking map[string]any
			require.NoError(t, json.Unmarshal(output.GenerationConfig["thinkingConfig"], &thinking))
			assert.Equal(t, tc.wantLevel, thinking["thinkingLevel"])
			assert.NotContains(t, thinking, "thinkingBudget")
		})
	}
}

func TestConvertRequest_ReasoningBudgetNotClampedByMaxOutputTokens(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-pro",
		model.ModelConfig{},
	)

	reasoningEffort := "high"
	maxTokens := 1000
	openAIReq := relaymodel.GeneralOpenAIRequest{
		Model:           "gemini-2.5-pro",
		ReasoningEffort: &reasoningEffort,
		MaxTokens:       maxTokens,
		Messages: []relaymodel.Message{
			{
				Role:    "user",
				Content: "hello",
			},
		},
	}

	jsonData, _ := sonic.Marshal(openAIReq)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)

	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.NotNil(t, geminiReq.GenerationConfig)
	assert.NotNil(t, geminiReq.GenerationConfig.ThinkingConfig)
	assert.NotNil(t, geminiReq.GenerationConfig.ThinkingConfig.ThinkingBudget)
	assert.Equal(t, 16384, *geminiReq.GenerationConfig.ThinkingConfig.ThinkingBudget)
}

func TestConvertRequest_ReasoningUsesOriginModelNameFirst(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-pro",
		model.ModelConfig{},
	)
	meta.ActualModel = "mapped-upstream-model"

	reasoningEffort := "none"
	openAIReq := relaymodel.GeneralOpenAIRequest{
		Model:           "gemini-2.5-pro",
		ReasoningEffort: &reasoningEffort,
		Messages: []relaymodel.Message{
			{
				Role:    "user",
				Content: "hello",
			},
		},
	}

	jsonData, _ := sonic.Marshal(openAIReq)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)

	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.NotNil(t, geminiReq.GenerationConfig)
	assert.NotNil(t, geminiReq.GenerationConfig.ThinkingConfig)
	assert.NotNil(t, geminiReq.GenerationConfig.ThinkingConfig.ThinkingBudget)
	assert.Equal(t, 128, *geminiReq.GenerationConfig.ThinkingConfig.ThinkingBudget)
}

func TestConvertRequest_DisableAutoImageURLToBase64(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
		Configs: model.ChannelConfigs{
			"disable_auto_image_url_to_base64": true,
		},
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-1.5-pro",
		model.ModelConfig{},
	)

	openAIReq := relaymodel.GeneralOpenAIRequest{
		Model: "gemini-1.5-pro",
		Messages: []relaymodel.Message{
			{
				Role: "user",
				Content: []relaymodel.MessageContent{
					{
						Type: relaymodel.ContentTypeImageURL,
						ImageURL: &relaymodel.ImageURL{
							URL: "https://example.com/test.png",
						},
					},
				},
			},
		},
	}

	jsonData, _ := sonic.Marshal(openAIReq)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)

	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.Len(t, geminiReq.Contents, 1)
	assert.Len(t, geminiReq.Contents[0].Parts, 1)
	assert.Nil(t, geminiReq.Contents[0].Parts[0].InlineData)
	assert.NotNil(t, geminiReq.Contents[0].Parts[0].FileData)
	assert.Equal(t, "", geminiReq.Contents[0].Parts[0].FileData.MimeType)
	assert.Equal(t, "https://example.com/test.png", geminiReq.Contents[0].Parts[0].FileData.FileURI)
}

func TestBuildMessagePartsUsesInlineDataForDataURL(t *testing.T) {
	t.Parallel()

	part := gemini.BuildMessagePartForTest(
		relaymodel.MessageContent{
			Type: relaymodel.ContentTypeImageURL,
			ImageURL: &relaymodel.ImageURL{
				URL: "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
			},
		},
	)

	assert.NotNil(t, part.InlineData)
	assert.Nil(t, part.FileData)
	assert.Equal(t, "image/png", part.InlineData.MimeType)
	assert.NotEmpty(t, part.InlineData.Data)
}

func TestBuildMessagePartsUsesFileDataForHTTPWhenAutoBase64Disabled(t *testing.T) {
	t.Parallel()

	part := gemini.BuildMessagePartForTest(
		relaymodel.MessageContent{
			Type: relaymodel.ContentTypeImageURL,
			ImageURL: &relaymodel.ImageURL{
				URL: "https://example.com/test.png",
			},
		},
	)

	assert.Nil(t, part.InlineData)
	assert.NotNil(t, part.FileData)
	assert.Equal(t, "https://example.com/test.png", part.FileData.FileURI)
}

func TestBuildMessagePartsUsesFileDataForHTTPURL(t *testing.T) {
	t.Parallel()

	part := gemini.BuildMessagePartForTest(
		relaymodel.MessageContent{
			Type: relaymodel.ContentTypeImageURL,
			ImageURL: &relaymodel.ImageURL{
				URL: "https://example.com/test.png",
			},
		},
	)

	assert.Nil(t, part.InlineData)
	assert.NotNil(t, part.FileData)
	assert.Equal(t, "https://example.com/test.png", part.FileData.FileURI)
}

func TestProcessImageTasksRewritesInlineDataHTTPURLToBase64(t *testing.T) {
	t.Parallel()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{
			0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n',
			0x00, 0x00, 0x00, 0x0d, 'I', 'H', 'D', 'R',
			0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
			0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
			0x89, 0x00, 0x00, 0x00, 0x0d, 'I', 'D', 'A', 'T',
			0x78, 0x9c, 0x63, 0xf8, 0xcf, 0xc0, 0x50, 0x0f,
			0x00, 0x04, 0x85, 0x01, 0x80, 0x84, 0xa9, 0x8c,
			0x20, 0x00, 0x00, 0x00, 'I', 'E', 'N', 'D', 0xae,
			0x42, 0x60, 0x82,
		})
	}))
	defer ts.Close()

	part := gemini.BuildMessagePartForTest(
		relaymodel.MessageContent{
			Type: relaymodel.ContentTypeImageURL,
			ImageURL: &relaymodel.ImageURL{
				URL: ts.URL + "/test.png",
			},
		},
	)

	err := gemini.ProcessImageTasksForTest(context.Background(), []*relaymodel.GeminiPart{part})
	assert.NoError(t, err)
	assert.NotNil(t, part.InlineData)
	assert.Nil(t, part.FileData)
	assert.Equal(t, "image/png", part.InlineData.MimeType)
	assert.NotEmpty(t, part.InlineData.Data)
}

func TestBuildMessagePartsPreservesInvalidDataURLAsFileData(t *testing.T) {
	t.Parallel()

	part := gemini.BuildMessagePartForTest(
		relaymodel.MessageContent{
			Type: relaymodel.ContentTypeImageURL,
			ImageURL: &relaymodel.ImageURL{
				URL: "data:image/png;bad",
			},
		},
	)

	assert.Nil(t, part.InlineData)
	assert.NotNil(t, part.FileData)
	assert.Equal(t, "data:image/png;bad", part.FileData.FileURI)
}

func TestConvertRequestKeepsFileDataWhenImageConversionFails(t *testing.T) {
	t.Parallel()

	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-1.5-pro",
		model.ModelConfig{},
	)

	openAIReq := relaymodel.GeneralOpenAIRequest{
		Model: "gemini-1.5-pro",
		Messages: []relaymodel.Message{
			{
				Role: "user",
				Content: []relaymodel.MessageContent{
					{
						Type: relaymodel.ContentTypeImageURL,
						ImageURL: &relaymodel.ImageURL{
							URL: "data:image/png;bad",
						},
					},
				},
			},
		},
	}

	jsonData, _ := sonic.Marshal(openAIReq)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)

	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.Len(t, geminiReq.Contents, 1)
	assert.Len(t, geminiReq.Contents[0].Parts, 1)
	assert.Nil(t, geminiReq.Contents[0].Parts[0].InlineData)
	assert.NotNil(t, geminiReq.Contents[0].Parts[0].FileData)
	assert.Equal(
		t,
		"data:image/png;bad",
		geminiReq.Contents[0].Parts[0].FileData.FileURI,
	)
}

func TestProcessImageTasksKeepsFileDataWhenConversionFails(t *testing.T) {
	t.Parallel()

	part := gemini.BuildMessagePartForTest(
		relaymodel.MessageContent{
			Type: relaymodel.ContentTypeImageURL,
			ImageURL: &relaymodel.ImageURL{
				URL: "data:image/png;bad",
			},
		},
	)

	err := gemini.ProcessImageTasksForTest(context.Background(), []*relaymodel.GeminiPart{part})
	assert.NoError(t, err)
	assert.Nil(t, part.InlineData)
	assert.NotNil(t, part.FileData)
	assert.Equal(t, "data:image/png;bad", part.FileData.FileURI)
}

func TestConvertRequest_OpenAIAudioAndVideoParts(t *testing.T) {
	t.Parallel()

	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)

	audioData := base64.StdEncoding.EncodeToString([]byte("audio bytes"))
	openAIReq := map[string]any{
		"model": "gemini-2.5-flash",
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{
						"type": "text",
						"text": "Describe these files",
					},
					{
						"type": "input_audio",
						"input_audio": map[string]any{
							"data":   audioData,
							"format": "wav",
						},
					},
					{
						"type": "video_url",
						"video_url": map[string]any{
							"url": "gs://bucket/video.mp4",
						},
					},
				},
			},
		},
	}

	jsonData, err := sonic.Marshal(openAIReq)
	assert.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)
	assert.NoError(t, err)

	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, err := io.ReadAll(result.Body)
	assert.NoError(t, err)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.Len(t, geminiReq.Contents, 1)
	assert.Len(t, geminiReq.Contents[0].Parts, 3)
	assert.Equal(t, "Describe these files", geminiReq.Contents[0].Parts[0].Text)
	assert.NotNil(t, geminiReq.Contents[0].Parts[1].InlineData)
	assert.Equal(t, "audio/wav", geminiReq.Contents[0].Parts[1].InlineData.MimeType)
	assert.Equal(t, audioData, geminiReq.Contents[0].Parts[1].InlineData.Data)
	assert.NotNil(t, geminiReq.Contents[0].Parts[2].FileData)
	assert.Equal(t, "video/mp4", geminiReq.Contents[0].Parts[2].FileData.MimeType)
	assert.Equal(t, "gs://bucket/video.mp4", geminiReq.Contents[0].Parts[2].FileData.FileURI)
}

func TestConvertRequestAutoConvertsAudioAndVideoURLs(t *testing.T) {
	t.Parallel()

	audioData := []byte("audio bytes")
	videoData := []byte("video bytes")

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/audio.wav":
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(audioData)
		case "/video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(videoData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)

	openAIReq := map[string]any{
		"model": "gemini-2.5-flash",
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{
						"type": "input_audio",
						"input_audio": map[string]any{
							"url": ts.URL + "/audio.wav",
						},
					},
					{
						"type": "video_url",
						"video_url": map[string]any{
							"url": ts.URL + "/video.mp4",
						},
					},
				},
			},
		},
	}

	jsonData, err := sonic.Marshal(openAIReq)
	assert.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)
	assert.NoError(t, err)

	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, err := io.ReadAll(result.Body)
	assert.NoError(t, err)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.Len(t, geminiReq.Contents, 1)
	assert.Len(t, geminiReq.Contents[0].Parts, 2)
	assert.NotNil(t, geminiReq.Contents[0].Parts[0].InlineData)
	assert.Equal(t, "audio/wav", geminiReq.Contents[0].Parts[0].InlineData.MimeType)
	assert.Equal(
		t,
		base64.StdEncoding.EncodeToString(audioData),
		geminiReq.Contents[0].Parts[0].InlineData.Data,
	)
	assert.Nil(t, geminiReq.Contents[0].Parts[0].FileData)
	assert.NotNil(t, geminiReq.Contents[0].Parts[1].InlineData)
	assert.Equal(t, "video/mp4", geminiReq.Contents[0].Parts[1].InlineData.MimeType)
	assert.Equal(
		t,
		base64.StdEncoding.EncodeToString(videoData),
		geminiReq.Contents[0].Parts[1].InlineData.Data,
	)
	assert.Nil(t, geminiReq.Contents[0].Parts[1].FileData)
}

func TestConvertRequestAutoConvertsAudioHTTPDataURL(t *testing.T) {
	t.Parallel()

	audioData := []byte("audio bytes")

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/audio.wav", r.URL.Path)
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(audioData)
	}))
	defer ts.Close()

	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)

	openAIReq := map[string]any{
		"model": "gemini-2.5-flash",
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{
						"type": "input_audio",
						"input_audio": map[string]any{
							"data":   ts.URL + "/audio.wav",
							"format": "wav",
						},
					},
				},
			},
		},
	}

	jsonData, err := sonic.Marshal(openAIReq)
	assert.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)
	assert.NoError(t, err)

	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, err := io.ReadAll(result.Body)
	assert.NoError(t, err)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.Len(t, geminiReq.Contents, 1)
	assert.Len(t, geminiReq.Contents[0].Parts, 1)
	assert.NotNil(t, geminiReq.Contents[0].Parts[0].InlineData)
	assert.Equal(t, "audio/wav", geminiReq.Contents[0].Parts[0].InlineData.MimeType)
	assert.Equal(
		t,
		base64.StdEncoding.EncodeToString(audioData),
		geminiReq.Contents[0].Parts[0].InlineData.Data,
	)
	assert.Nil(t, geminiReq.Contents[0].Parts[0].FileData)
}

func TestConvertRequestCanDisableAudioAndVideoURLAutoBase64(t *testing.T) {
	t.Parallel()

	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
		Configs: model.ChannelConfigs{
			"disable_auto_audio_url_to_base64": true,
			"disable_auto_video_url_to_base64": true,
		},
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)

	openAIReq := map[string]any{
		"model": "gemini-2.5-flash",
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{
						"type": "input_audio",
						"input_audio": map[string]any{
							"url": "https://example.com/audio.wav",
						},
					},
					{
						"type": "video_url",
						"video_url": map[string]any{
							"url": "https://example.com/video.mp4",
						},
					},
				},
			},
		},
	}

	jsonData, err := sonic.Marshal(openAIReq)
	assert.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)
	assert.NoError(t, err)

	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, err := io.ReadAll(result.Body)
	assert.NoError(t, err)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.Len(t, geminiReq.Contents, 1)
	assert.Len(t, geminiReq.Contents[0].Parts, 2)
	assert.Nil(t, geminiReq.Contents[0].Parts[0].InlineData)
	assert.NotNil(t, geminiReq.Contents[0].Parts[0].FileData)
	assert.Equal(t, "audio/wav", geminiReq.Contents[0].Parts[0].FileData.MimeType)
	assert.Equal(
		t,
		"https://example.com/audio.wav",
		geminiReq.Contents[0].Parts[0].FileData.FileURI,
	)
	assert.Nil(t, geminiReq.Contents[0].Parts[1].InlineData)
	assert.NotNil(t, geminiReq.Contents[0].Parts[1].FileData)
	assert.Equal(t, "video/mp4", geminiReq.Contents[0].Parts[1].FileData.MimeType)
	assert.Equal(
		t,
		"https://example.com/video.mp4",
		geminiReq.Contents[0].Parts[1].FileData.FileURI,
	)
}

func TestConvertRequestVertexAIAlwaysConvertsAudioAndVideoURLs(t *testing.T) {
	t.Parallel()

	audioData := []byte("audio bytes")
	videoData := []byte("video bytes")

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/audio.wav":
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(audioData)
		case "/video.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(videoData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	channel := &model.Channel{
		Type: model.ChannelTypeVertexAI,
		Configs: model.ChannelConfigs{
			"disable_auto_audio_url_to_base64": true,
			"disable_auto_video_url_to_base64": true,
		},
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)

	openAIReq := map[string]any{
		"model": "gemini-2.5-flash",
		"messages": []map[string]any{
			{
				"role": "user",
				"content": []map[string]any{
					{
						"type": "input_audio",
						"input_audio": map[string]any{
							"data":   ts.URL + "/audio.wav",
							"format": "wav",
						},
					},
					{
						"type": "video_url",
						"video_url": map[string]any{
							"url": ts.URL + "/video.mp4",
						},
					},
				},
			},
		},
	}

	jsonData, err := sonic.Marshal(openAIReq)
	assert.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)
	assert.NoError(t, err)

	result, err := gemini.ConvertRequest(meta, req)
	assert.NoError(t, err)

	bodyBytes, err := io.ReadAll(result.Body)
	assert.NoError(t, err)

	var geminiReq relaymodel.GeminiChatRequest

	err = json.Unmarshal(bodyBytes, &geminiReq)
	assert.NoError(t, err)
	assert.Len(t, geminiReq.Contents, 1)
	assert.Len(t, geminiReq.Contents[0].Parts, 2)
	assert.NotNil(t, geminiReq.Contents[0].Parts[0].InlineData)
	assert.Equal(t, "audio/wav", geminiReq.Contents[0].Parts[0].InlineData.MimeType)
	assert.Equal(
		t,
		base64.StdEncoding.EncodeToString(audioData),
		geminiReq.Contents[0].Parts[0].InlineData.Data,
	)
	assert.Nil(t, geminiReq.Contents[0].Parts[0].FileData)
	assert.NotNil(t, geminiReq.Contents[0].Parts[1].InlineData)
	assert.Equal(t, "video/mp4", geminiReq.Contents[0].Parts[1].InlineData.MimeType)
	assert.Equal(
		t,
		base64.StdEncoding.EncodeToString(videoData),
		geminiReq.Contents[0].Parts[1].InlineData.Data,
	)
	assert.Nil(t, geminiReq.Contents[0].Parts[1].FileData)
}

func TestProcessMediaTasksKeepsFileDataWhenConversionFails(t *testing.T) {
	t.Parallel()

	part := gemini.BuildMessagePartForTest(
		relaymodel.MessageContent{
			Type: relaymodel.ContentTypeVideoURL,
			VideoURL: &relaymodel.VideoURL{
				URL: "https://example.com/video.mp4",
			},
		},
	)

	gemini.ProcessMediaTasksForTest(context.Background(), "video", []*relaymodel.GeminiPart{part})
	assert.Nil(t, part.InlineData)
	assert.NotNil(t, part.FileData)
	assert.Equal(t, "https://example.com/video.mp4", part.FileData.FileURI)
}

func TestProcessMediaTasksKeepsFileDataWhenContextCanceled(t *testing.T) {
	t.Parallel()

	part := gemini.BuildMessagePartForTest(
		relaymodel.MessageContent{
			Type: relaymodel.ContentTypeVideoURL,
			VideoURL: &relaymodel.VideoURL{
				URL: "https://example.com/video.mp4",
			},
		},
	)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	gemini.ProcessMediaTasksForTest(ctx, "video", []*relaymodel.GeminiPart{part})
	assert.Nil(t, part.InlineData)
	assert.NotNil(t, part.FileData)
	assert.Equal(t, "https://example.com/video.mp4", part.FileData.FileURI)
}

func TestBuildMessagePartsUsesInlineDataForMediaDataURL(t *testing.T) {
	t.Parallel()

	t.Run("video_url", func(t *testing.T) {
		t.Parallel()

		videoData := base64.StdEncoding.EncodeToString([]byte("video bytes"))
		part := gemini.BuildMessagePartForTest(
			relaymodel.MessageContent{
				Type: relaymodel.ContentTypeVideoURL,
				VideoURL: &relaymodel.VideoURL{
					URL: "data:video/mp4;base64," + videoData,
				},
			},
		)

		assert.NotNil(t, part.InlineData)
		assert.Nil(t, part.FileData)
		assert.Equal(t, "video/mp4", part.InlineData.MimeType)
		assert.Equal(t, videoData, part.InlineData.Data)
	})

	t.Run("input_audio", func(t *testing.T) {
		t.Parallel()

		audioData := base64.StdEncoding.EncodeToString([]byte("audio bytes"))
		part := gemini.BuildMessagePartForTest(
			relaymodel.MessageContent{
				Type: relaymodel.ContentTypeInputAudio,
				InputAudio: &relaymodel.InputAudio{
					Data: "data:audio/wav;base64," + audioData,
				},
			},
		)

		assert.NotNil(t, part.InlineData)
		assert.Nil(t, part.FileData)
		assert.Equal(t, "audio/wav", part.InlineData.MimeType)
		assert.Equal(t, audioData, part.InlineData.Data)
	})
}

func TestResponseChat2OpenAIConvertsAudioInlineDataAndUsage(t *testing.T) {
	t.Parallel()

	meta := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeGoogleGemini},
		mode.ChatCompletions,
		"gemini-2.5-flash-tts",
		model.ModelConfig{},
	)
	audioData := base64.StdEncoding.EncodeToString([]byte("audio bytes"))
	response := &relaymodel.GeminiChatResponse{
		Candidates: []*relaymodel.GeminiChatCandidate{
			{
				Content: relaymodel.GeminiChatContent{
					Parts: []*relaymodel.GeminiPart{
						{
							InlineData: &relaymodel.GeminiInlineData{
								MimeType: "audio/wav",
								Data:     audioData,
							},
						},
					},
				},
				FinishReason: relaymodel.GeminiFinishReasonStop,
			},
		},
		UsageMetadata: &relaymodel.GeminiUsageMetadata{
			PromptTokenCount:     12,
			CandidatesTokenCount: 34,
			TotalTokenCount:      46,
			PromptTokensDetails: []relaymodel.GeminiTokensDetail{
				{Modality: relaymodel.GeminiModalityText, TokenCount: 12},
			},
			CandidatesTokensDetails: []relaymodel.GeminiTokensDetail{
				{Modality: relaymodel.GeminiModalityAudio, TokenCount: 34},
			},
		},
	}

	openAIResponse := gemini.ResponseChat2OpenAIForTest(meta, response)
	assert.Len(t, openAIResponse.Choices, 1)

	assert.Equal(t, "", openAIResponse.Choices[0].Message.Content)
	assert.NotNil(t, openAIResponse.Choices[0].Message.Audio)
	assert.Equal(t, audioData, openAIResponse.Choices[0].Message.Audio.Data)
	assert.NotNil(t, openAIResponse.Usage)
	assert.Equal(t, int64(34), openAIResponse.Usage.CompletionTokensDetails.AudioTokens)
	assert.Equal(
		t,
		model.ZeroNullInt64(34),
		openAIResponse.Usage.ToModelUsage().AudioOutputTokens,
	)
}

func TestResponseChat2OpenAICountsToolUsePromptTokensAsInput(t *testing.T) {
	t.Parallel()

	meta := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeGoogleGemini},
		mode.ChatCompletions,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)
	response := &relaymodel.GeminiChatResponse{
		Candidates: []*relaymodel.GeminiChatCandidate{
			{
				Content: relaymodel.GeminiChatContent{
					Parts: []*relaymodel.GeminiPart{{Text: "answer"}},
				},
				FinishReason: relaymodel.GeminiFinishReasonStop,
			},
		},
		UsageMetadata: &relaymodel.GeminiUsageMetadata{
			PromptTokenCount:        12,
			ToolUsePromptTokenCount: 34,
			CandidatesTokenCount:    5,
			TotalTokenCount:         51,
		},
	}

	// The handler bills the usage it reports to the client.
	check := func(usage *relaymodel.ChatUsage) {
		t.Helper()

		assert.Equal(t, int64(46), usage.PromptTokens)
		assert.Equal(
			t,
			usage.TotalTokens,
			usage.PromptTokens+usage.CompletionTokens,
		)
		assert.Equal(
			t,
			model.ZeroNullInt64(46),
			usage.ToModelUsage().InputTokens,
		)
	}

	check(&gemini.ResponseChat2OpenAIForTest(meta, response).Usage)

	streamResponse := gemini.StreamResponseChat2OpenAIForTest(meta, response)
	require.NotNil(t, streamResponse.Usage)
	check(streamResponse.Usage)
}

func TestStreamResponseChat2OpenAIConvertsAudioInlineDataToDeltaAudio(t *testing.T) {
	t.Parallel()

	meta := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeGoogleGemini},
		mode.ChatCompletions,
		"gemini-2.5-flash-tts",
		model.ModelConfig{},
	)
	audioData := base64.StdEncoding.EncodeToString([]byte("audio bytes"))
	response := &relaymodel.GeminiChatResponse{
		Candidates: []*relaymodel.GeminiChatCandidate{
			{
				Content: relaymodel.GeminiChatContent{
					Parts: []*relaymodel.GeminiPart{
						{
							InlineData: &relaymodel.GeminiInlineData{
								MimeType: "audio/wav",
								Data:     audioData,
							},
						},
					},
				},
			},
		},
	}

	openAIChunk := gemini.StreamResponseChat2OpenAIForTest(meta, response)
	assert.Len(t, openAIChunk.Choices, 1)
	assert.Equal(t, "", openAIChunk.Choices[0].Delta.Content)
	assert.NotNil(t, openAIChunk.Choices[0].Delta.Audio)
	assert.Equal(t, audioData, openAIChunk.Choices[0].Delta.Audio.Data)
}

func TestFinishReason2OpenAI(t *testing.T) {
	for _, tt := range []struct{ reason, want string }{
		{"", ""},
		{"STOP", "stop"},
		{"MAX_TOKENS", "length"},
		{"SAFETY", "content_filter"},
		{"RECITATION", "content_filter"},
		{"OTHER", "stop"},
	} {
		t.Run(tt.reason, func(t *testing.T) {
			assert.Equal(t, tt.want, gemini.FinishReason2OpenAI(tt.reason))
		})
	}
}

func TestConvertRequest_StopSequences(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.0-flash",
		model.ModelConfig{},
	)

	newRequest := func(body string) *http.Request {
		req, _ := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			strings.NewReader(body),
		)

		return req
	}

	convert := func(t *testing.T, body string) *relaymodel.GeminiChatRequest {
		t.Helper()

		result, err := gemini.ConvertRequest(meta, newRequest(body))
		assert.NoError(t, err)

		bodyBytes, _ := io.ReadAll(result.Body)

		var geminiReq relaymodel.GeminiChatRequest

		assert.NoError(t, json.Unmarshal(bodyBytes, &geminiReq))

		return &geminiReq
	}

	t.Run("openai array stop maps to stopSequences", func(t *testing.T) {
		geminiReq := convert(t, `{
			"model": "gemini-2.0-flash",
			"messages": [{"role": "user", "content": "hi"}],
			"stop": ["END", "STOP"]
		}`)
		assert.Equal(t, []string{"END", "STOP"}, geminiReq.GenerationConfig.StopSequences)
	})

	t.Run("openai string stop maps to one sequence", func(t *testing.T) {
		geminiReq := convert(t, `{
			"model": "gemini-2.0-flash",
			"messages": [{"role": "user", "content": "hi"}],
			"stop": "END"
		}`)
		assert.Equal(t, []string{"END"}, geminiReq.GenerationConfig.StopSequences)
	})

	t.Run("native generationConfig stopSequences wins", func(t *testing.T) {
		geminiReq := convert(t, `{
			"model": "gemini-2.0-flash",
			"messages": [{"role": "user", "content": "hi"}],
			"stop": ["A"],
			"generationConfig": {"stopSequences": ["B"]}
		}`)
		assert.Equal(t, []string{"B"}, geminiReq.GenerationConfig.StopSequences)
	})

	t.Run("absent stop leaves sequences unset", func(t *testing.T) {
		geminiReq := convert(t, `{
			"model": "gemini-2.0-flash",
			"messages": [{"role": "user", "content": "hi"}]
		}`)
		assert.Empty(t, geminiReq.GenerationConfig.StopSequences)
	})
}

func TestConvertRequest_MaxCompletionTokens(t *testing.T) {
	m := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeGoogleGemini},
		mode.Gemini,
		"gemini-1.5-pro",
		model.ModelConfig{},
	)

	jsonData, _ := sonic.Marshal(relaymodel.GeneralOpenAIRequest{
		Model:               "gemini-1.5-pro",
		Messages:            []relaymodel.Message{{Role: "user", Content: "hi"}},
		MaxCompletionTokens: 321,
	})
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)

	result, err := gemini.ConvertRequest(m, req)
	assert.NoError(t, err)

	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	assert.NoError(t, json.Unmarshal(bodyBytes, &geminiReq))
	assert.NotNil(t, geminiReq.GenerationConfig)
	require.NotNil(t, geminiReq.GenerationConfig.MaxOutputTokens)
	assert.Equal(t, 321, *geminiReq.GenerationConfig.MaxOutputTokens)
}

func TestConvertRequest_TemperatureAndTopPAreForwarded(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeVertexAI,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)

	temperature := 0.3
	topP := 0.8
	openAIReq := relaymodel.GeneralOpenAIRequest{
		Model: "gemini-2.5-flash",
		Messages: []relaymodel.Message{
			{
				Role:    "user",
				Content: "Hello",
			},
		},
		Temperature: &temperature,
		TopP:        &topP,
	}

	jsonData, _ := sonic.Marshal(openAIReq)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)

	result, err := gemini.ConvertRequest(meta, req)
	require.NoError(t, err)

	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	require.NoError(t, json.Unmarshal(bodyBytes, &geminiReq))
	require.NotNil(t, geminiReq.GenerationConfig)
	require.NotNil(t, geminiReq.GenerationConfig.Temperature)
	require.NotNil(t, geminiReq.GenerationConfig.TopP)
	assert.InDelta(t, 0.3, *geminiReq.GenerationConfig.Temperature, 1e-9)
	assert.InDelta(t, 0.8, *geminiReq.GenerationConfig.TopP, 1e-9)
}

func TestConvertRequest_TemperatureAndTopPPrecedence(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.0-flash",
		model.ModelConfig{},
	)

	convert := func(t *testing.T, body string) *relaymodel.GeminiChatGenerationConfig {
		t.Helper()

		req, _ := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			strings.NewReader(body),
		)

		result, err := gemini.ConvertRequest(meta, req)
		require.NoError(t, err)

		bodyBytes, _ := io.ReadAll(result.Body)

		var geminiReq relaymodel.GeminiChatRequest

		require.NoError(t, json.Unmarshal(bodyBytes, &geminiReq))
		require.NotNil(t, geminiReq.GenerationConfig)

		return geminiReq.GenerationConfig
	}

	t.Run("native generationConfig values are kept", func(t *testing.T) {
		config := convert(t, `{
			"model": "gemini-2.0-flash",
			"messages": [{"role": "user", "content": "hi"}],
			"generationConfig": {"temperature": 0.9, "topP": 0.5}
		}`)
		require.NotNil(t, config.Temperature)
		require.NotNil(t, config.TopP)
		assert.InDelta(t, 0.9, *config.Temperature, 1e-9)
		assert.InDelta(t, 0.5, *config.TopP, 1e-9)
	})

	t.Run("openai-style values override native generationConfig", func(t *testing.T) {
		config := convert(t, `{
			"model": "gemini-2.0-flash",
			"messages": [{"role": "user", "content": "hi"}],
			"temperature": 0.3,
			"top_p": 0.8,
			"generationConfig": {"temperature": 0.9, "topP": 0.5}
		}`)
		require.NotNil(t, config.Temperature)
		require.NotNil(t, config.TopP)
		assert.InDelta(t, 0.3, *config.Temperature, 1e-9)
		assert.InDelta(t, 0.8, *config.TopP, 1e-9)
	})

	t.Run("absent values leave sampling unset", func(t *testing.T) {
		config := convert(t, `{
			"model": "gemini-2.0-flash",
			"messages": [{"role": "user", "content": "hi"}]
		}`)
		assert.Nil(t, config.Temperature)
		assert.Nil(t, config.TopP)
	})
}

func TestConvertRequest_TemperatureAndTopPByModel(t *testing.T) {
	tests := []struct {
		name      string
		origin    string
		actual    string
		forwarded bool
	}{
		{name: "gemini 1.5", origin: "gemini-1.5-pro", forwarded: true},
		{name: "gemini 2.0", origin: "gemini-2.0-flash", forwarded: true},
		{name: "gemini 2.5", origin: "gemini-2.5-flash", forwarded: true},
		{name: "gemini 3 preview", origin: "gemini-3-flash-preview"},
		{name: "gemini 3.1 pro", origin: "gemini-3.1-pro-preview"},
		{name: "gemini 3.6", origin: "gemini-3.6-flash"},
		{name: "gemini 3.8", origin: "gemini-3.8-flash"},
		{name: "gemini 4", origin: "gemini-4-carbon"},
		{
			name:   "alias mapped to gemini 3.8",
			origin: "gemini-2.5-flash",
			actual: "gemini-3.8-flash",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			actual := tc.actual
			if actual == "" {
				actual = tc.origin
			}

			m := meta.NewMeta(
				&model.Channel{Type: model.ChannelTypeGoogleGemini},
				mode.ChatCompletions,
				tc.origin,
				model.ModelConfig{},
			)
			m.ActualModel = actual

			temperature, topP := 0.3, 0.8
			jsonData, _ := sonic.Marshal(relaymodel.GeneralOpenAIRequest{
				Model:       tc.origin,
				Messages:    []relaymodel.Message{{Role: "user", Content: "hi"}},
				Temperature: &temperature,
				TopP:        &topP,
				TopK:        40,
			})
			req, _ := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"http://localhost/v1/chat/completions",
				bytes.NewBuffer(jsonData),
			)

			result, err := gemini.ConvertRequest(m, req)
			require.NoError(t, err)

			bodyBytes, _ := io.ReadAll(result.Body)

			var geminiReq relaymodel.GeminiChatRequest

			require.NoError(t, json.Unmarshal(bodyBytes, &geminiReq))
			require.NotNil(t, geminiReq.GenerationConfig)

			if !tc.forwarded {
				assert.Nil(t, geminiReq.GenerationConfig.Temperature)
				assert.Nil(t, geminiReq.GenerationConfig.TopP)
				assert.Zero(t, geminiReq.GenerationConfig.TopK)

				return
			}

			require.NotNil(t, geminiReq.GenerationConfig.Temperature)
			require.NotNil(t, geminiReq.GenerationConfig.TopP)
			assert.InDelta(t, 0.3, *geminiReq.GenerationConfig.Temperature, 1e-9)
			assert.InDelta(t, 0.8, *geminiReq.GenerationConfig.TopP, 1e-9)
			assert.InDelta(t, 40, geminiReq.GenerationConfig.TopK, 1e-9)
		})
	}
}

func TestConvertRequest_Gemini3KeepsNativeGenerationConfig(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-3.8-flash",
		model.ModelConfig{},
	)

	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		strings.NewReader(`{
			"model": "gemini-3.8-flash",
			"messages": [{"role": "user", "content": "hi"}],
			"temperature": 0.3,
			"top_p": 0.8,
			"generationConfig": {"temperature": 0.9, "topP": 0.5}
		}`),
	)

	result, err := gemini.ConvertRequest(meta, req)
	require.NoError(t, err)

	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	require.NoError(t, json.Unmarshal(bodyBytes, &geminiReq))
	require.NotNil(t, geminiReq.GenerationConfig)
	require.NotNil(t, geminiReq.GenerationConfig.Temperature)
	require.NotNil(t, geminiReq.GenerationConfig.TopP)
	assert.InDelta(t, 0.9, *geminiReq.GenerationConfig.Temperature, 1e-9)
	assert.InDelta(t, 0.5, *geminiReq.GenerationConfig.TopP, 1e-9)
}

func TestConvertRequest_SeedAndPenaltiesAreForwarded(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeVertexAI,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)

	presence := 0.4
	frequency := 0.6
	openAIReq := relaymodel.GeneralOpenAIRequest{
		Model: "gemini-2.5-flash",
		Messages: []relaymodel.Message{
			{
				Role:    "user",
				Content: "Hello",
			},
		},
		Seed:             42,
		PresencePenalty:  &presence,
		FrequencyPenalty: &frequency,
	}

	jsonData, _ := sonic.Marshal(openAIReq)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)

	result, err := gemini.ConvertRequest(meta, req)
	require.NoError(t, err)

	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	require.NoError(t, json.Unmarshal(bodyBytes, &geminiReq))
	require.NotNil(t, geminiReq.GenerationConfig)
	require.NotNil(t, geminiReq.GenerationConfig.Seed)
	require.NotNil(t, geminiReq.GenerationConfig.PresencePenalty)
	require.NotNil(t, geminiReq.GenerationConfig.FrequencyPenalty)
	assert.Equal(t, 42, *geminiReq.GenerationConfig.Seed)
	assert.InDelta(t, 0.4, *geminiReq.GenerationConfig.PresencePenalty, 1e-9)
	assert.InDelta(t, 0.6, *geminiReq.GenerationConfig.FrequencyPenalty, 1e-9)
}

func TestConvertRequest_ZeroPenaltiesAreNotForwarded(t *testing.T) {
	channel := &model.Channel{
		Type: model.ChannelTypeVertexAI,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)

	presence := 0.0
	frequency := 0.0
	openAIReq := relaymodel.GeneralOpenAIRequest{
		Model: "gemini-2.5-flash",
		Messages: []relaymodel.Message{
			{
				Role:    "user",
				Content: "Hello",
			},
		},
		Seed:             42,
		PresencePenalty:  &presence,
		FrequencyPenalty: &frequency,
	}

	jsonData, _ := sonic.Marshal(openAIReq)
	req, _ := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(jsonData),
	)

	result, err := gemini.ConvertRequest(meta, req)
	require.NoError(t, err)

	bodyBytes, _ := io.ReadAll(result.Body)

	var geminiReq relaymodel.GeminiChatRequest

	require.NoError(t, json.Unmarshal(bodyBytes, &geminiReq))
	require.NotNil(t, geminiReq.GenerationConfig)
	assert.Nil(t, geminiReq.GenerationConfig.PresencePenalty)
	assert.Nil(t, geminiReq.GenerationConfig.FrequencyPenalty)
}

func TestConvertRequest_PenaltiesOnlyForModelsThatAcceptThem(t *testing.T) {
	t.Parallel()

	presence := 0.4
	frequency := 0.6

	tests := []struct {
		name        string
		channelType model.ChannelType
		originModel string
		actualModel string
		wantPenalty bool
	}{
		{
			name:        "gemini 2.0 on the Gemini API",
			channelType: model.ChannelTypeGoogleGemini,
			originModel: "gemini-2.0-flash",
			wantPenalty: true,
		},
		{
			name:        "gemini 2.5 on the Gemini API",
			channelType: model.ChannelTypeGoogleGemini,
			originModel: "gemini-2.5-flash",
		},
		{
			name:        "gemini 2.5 on Vertex AI",
			channelType: model.ChannelTypeVertexAI,
			originModel: "gemini-2.5-flash",
			wantPenalty: true,
		},
		{
			name:        "gemini 3 on the Gemini API",
			channelType: model.ChannelTypeGoogleGemini,
			originModel: "gemini-3-pro-preview",
		},
		{
			name:        "gemini 3 on Vertex AI",
			channelType: model.ChannelTypeVertexAI,
			originModel: "gemini-3-pro-preview",
			wantPenalty: true,
		},
		{
			name:        "gemini 3.5 on Vertex AI",
			channelType: model.ChannelTypeVertexAI,
			originModel: "gemini-3.5-flash",
			wantPenalty: true,
		},
		{
			name:        "gemini 3.6 on Vertex AI",
			channelType: model.ChannelTypeVertexAI,
			originModel: "gemini-3.6-flash",
		},
		{
			name:        "gemini 3.8 on the Gemini API",
			channelType: model.ChannelTypeGoogleGemini,
			originModel: "gemini-3.8-flash",
		},
		{
			name:        "gemini 4 on Vertex AI",
			channelType: model.ChannelTypeVertexAI,
			originModel: "gemini-4-neon",
		},
		{
			name:        "model without a version",
			channelType: model.ChannelTypeGoogleGemini,
			originModel: "gemini-flash-latest",
		},
		{
			name:        "alias of gemini 2.0",
			channelType: model.ChannelTypeGoogleGemini,
			originModel: "fast-alias",
			actualModel: "gemini-2.0-flash",
			wantPenalty: true,
		},
		{
			name:        "alias of gemini 3.8",
			channelType: model.ChannelTypeGoogleGemini,
			originModel: "fast-alias",
			actualModel: "gemini-3.8-flash",
		},
		{
			name:        "gemini 2.5 mapped to gemini 3.8",
			channelType: model.ChannelTypeVertexAI,
			originModel: "gemini-2.5-flash",
			actualModel: "gemini-3.8-flash",
		},
		{
			name:        "gemini 2.5 image model on Vertex AI",
			channelType: model.ChannelTypeVertexAI,
			originModel: "gemini-2.5-flash-image",
		},
		{
			name:        "gemini 2.5 TTS model on Vertex AI",
			channelType: model.ChannelTypeVertexAI,
			originModel: "gemini-2.5-flash-preview-tts",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			meta := meta.NewMeta(
				&model.Channel{Type: tt.channelType},
				mode.ChatCompletions,
				tt.originModel,
				model.ModelConfig{},
			)
			if tt.actualModel != "" {
				meta.ActualModel = tt.actualModel
			}

			openAIReq := relaymodel.GeneralOpenAIRequest{
				Model: tt.originModel,
				Messages: []relaymodel.Message{
					{
						Role:    "user",
						Content: "Hello",
					},
				},
				Seed:             42,
				PresencePenalty:  &presence,
				FrequencyPenalty: &frequency,
			}

			jsonData, err := sonic.Marshal(openAIReq)
			require.NoError(t, err)

			req, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"http://localhost/v1/chat/completions",
				bytes.NewBuffer(jsonData),
			)
			require.NoError(t, err)

			result, err := gemini.ConvertRequest(meta, req)
			require.NoError(t, err)

			bodyBytes, err := io.ReadAll(result.Body)
			require.NoError(t, err)

			var geminiReq relaymodel.GeminiChatRequest

			require.NoError(t, json.Unmarshal(bodyBytes, &geminiReq))
			require.NotNil(t, geminiReq.GenerationConfig)

			config := geminiReq.GenerationConfig

			// Every model takes a seed.
			require.NotNil(t, config.Seed)
			assert.Equal(t, 42, *config.Seed)

			if !tt.wantPenalty {
				assert.Nil(t, config.PresencePenalty)
				assert.Nil(t, config.FrequencyPenalty)

				return
			}

			require.NotNil(t, config.PresencePenalty)
			require.NotNil(t, config.FrequencyPenalty)
			assert.InDelta(t, 0.4, *config.PresencePenalty, 1e-9)
			assert.InDelta(t, 0.6, *config.FrequencyPenalty, 1e-9)
		})
	}
}

func TestConvertRequest_NativePenaltiesAreKept(t *testing.T) {
	t.Parallel()

	channel := &model.Channel{
		Type: model.ChannelTypeGoogleGemini,
	}
	meta := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"gemini-3.8-flash",
		model.ModelConfig{},
	)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		strings.NewReader(`{
			"model": "gemini-3.8-flash",
			"messages": [{"role": "user", "content": "hi"}],
			"presence_penalty": 0.4,
			"generationConfig": {"presencePenalty": 0.5}
		}`),
	)
	require.NoError(t, err)

	result, err := gemini.ConvertRequest(meta, req)
	require.NoError(t, err)

	bodyBytes, err := io.ReadAll(result.Body)
	require.NoError(t, err)

	var geminiReq relaymodel.GeminiChatRequest

	require.NoError(t, json.Unmarshal(bodyBytes, &geminiReq))
	require.NotNil(t, geminiReq.GenerationConfig)
	require.NotNil(t, geminiReq.GenerationConfig.PresencePenalty)
	assert.InDelta(t, 0.5, *geminiReq.GenerationConfig.PresencePenalty, 1e-9)
	assert.Nil(t, geminiReq.GenerationConfig.FrequencyPenalty)
}

func TestConvertRequest_SeedIsForwardedOnlyAsInt32(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		seed     float64
		wantSeed int
	}{
		{name: "integer", seed: 42, wantSeed: 42},
		{name: "negative integer", seed: -7, wantSeed: -7},
		{name: "largest int32", seed: 2147483647, wantSeed: 2147483647},
		{name: "fractional", seed: 42.5},
		{name: "larger than int32", seed: 3000000000},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			channel := &model.Channel{
				Type: model.ChannelTypeGoogleGemini,
			}
			meta := meta.NewMeta(
				channel,
				mode.ChatCompletions,
				"gemini-2.0-flash",
				model.ModelConfig{},
			)

			openAIReq := relaymodel.GeneralOpenAIRequest{
				Model: "gemini-2.0-flash",
				Messages: []relaymodel.Message{
					{
						Role:    "user",
						Content: "Hello",
					},
				},
				Seed: tt.seed,
			}

			jsonData, err := sonic.Marshal(openAIReq)
			require.NoError(t, err)

			req, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"http://localhost/v1/chat/completions",
				bytes.NewBuffer(jsonData),
			)
			require.NoError(t, err)

			result, err := gemini.ConvertRequest(meta, req)
			require.NoError(t, err)

			bodyBytes, err := io.ReadAll(result.Body)
			require.NoError(t, err)

			var geminiReq relaymodel.GeminiChatRequest

			require.NoError(t, json.Unmarshal(bodyBytes, &geminiReq))
			require.NotNil(t, geminiReq.GenerationConfig)

			if tt.wantSeed == 0 {
				assert.Nil(t, geminiReq.GenerationConfig.Seed)

				return
			}

			require.NotNil(t, geminiReq.GenerationConfig.Seed)
			assert.Equal(t, tt.wantSeed, *geminiReq.GenerationConfig.Seed)
		})
	}
}

func TestConvertRequest_ToolResponsePreservesLargeInt64(t *testing.T) {
	t.Parallel()

	requestMeta := meta.NewMeta(
		&model.Channel{Type: model.ChannelTypeGoogleGemini},
		mode.ChatCompletions,
		"gemini-2.5-flash",
		model.ModelConfig{},
	)
	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/v1/chat/completions",
		strings.NewReader(`{
		"model": "gemini-2.5-flash",
		"messages": [
			{"role": "user", "content": "Get user 1"},
			{
				"role": "assistant",
				"tool_calls": [
					{
						"id": "call_1",
						"type": "function",
						"function": {
							"name": "get_user",
							"arguments": "{\"id\": 9007199254740993}"
						}
					}
				]
			},
			{
				"role": "tool",
				"tool_call_id": "call_1",
				"content": "{\"id\": 9007199254740993, \"nested\": {\"snowflake\": 1234567890123456789}}"
			}
		]
	}`),
	)

	result, err := gemini.ConvertRequest(requestMeta, req)
	require.NoError(t, err)

	bodyBytes, err := io.ReadAll(result.Body)
	require.NoError(t, err)

	dec := json.NewDecoder(bytes.NewReader(bodyBytes))
	dec.UseNumber()

	var converted map[string]any
	require.NoError(t, dec.Decode(&converted))

	contents, ok := converted["contents"].([]any)
	require.True(t, ok)
	require.Len(t, contents, 3)

	toolMsg, ok := contents[2].(map[string]any)
	require.True(t, ok)

	parts, ok := toolMsg["parts"].([]any)
	require.True(t, ok)
	require.Len(t, parts, 1)

	part, ok := parts[0].(map[string]any)
	require.True(t, ok)

	funcResp, ok := part["functionResponse"].(map[string]any)
	require.True(t, ok)

	respObj, ok := funcResp["response"].(map[string]any)
	require.True(t, ok)

	contentObj, ok := respObj["content"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, json.Number("9007199254740993"), contentObj["id"])

	nestedObj, ok := contentObj["nested"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, json.Number("1234567890123456789"), nestedObj["snowflake"])
}
