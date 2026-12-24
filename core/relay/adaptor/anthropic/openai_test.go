package anthropic_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor/anthropic"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/smartystreets/goconvey/convey"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelDefaultMaxTokens(t *testing.T) {
	convey.Convey("ModelDefaultMaxTokens", t, func() {
		convey.So(
			anthropic.ModelDefaultMaxTokens("claude-sonnet-4-20250514"),
			convey.ShouldEqual,
			64000,
		)
		convey.So(
			anthropic.ModelDefaultMaxTokens("claude-sonnet-4-5-20250929"),
			convey.ShouldEqual,
			64000,
		)
		convey.So(
			anthropic.ModelDefaultMaxTokens("claude-opus-4-1-20250805"),
			convey.ShouldEqual,
			204800,
		)
		convey.So(
			anthropic.ModelDefaultMaxTokens("claude-opus-5-6"),
			convey.ShouldEqual,
			64000,
		)
		convey.So(
			anthropic.ModelDefaultMaxTokens("claude-sonnet-5-6"),
			convey.ShouldEqual,
			64000,
		)
	})
}

func TestOpenAIConvertRequest_DefaultMaxTokensForSonnet4(t *testing.T) {
	convey.Convey("OpenAIConvertRequest default max_tokens for Sonnet 4", t, func() {
		m := &meta.Meta{
			ActualModel: "claude-sonnet-4-20250514",
			OriginModel: "claude-sonnet-4-20250514",
			Mode:        mode.ChatCompletions,
		}

		reqBody := relaymodel.GeneralOpenAIRequest{
			Model: "claude-sonnet-4-20250514",
			Messages: []relaymodel.Message{
				{
					Role:    "user",
					Content: "hello",
				},
			},
		}

		data, err := sonic.Marshal(reqBody)
		convey.So(err, convey.ShouldBeNil)

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			bytes.NewBuffer(data),
		)
		convey.So(err, convey.ShouldBeNil)

		claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
		convey.So(err, convey.ShouldBeNil)
		convey.So(claudeReq.MaxTokens, convey.ShouldEqual, 64000)

		marshaled, err := json.Marshal(claudeReq)
		convey.So(err, convey.ShouldBeNil)
		convey.So(string(marshaled), convey.ShouldContainSubstring, `"max_tokens":64000`)
	})
}

func TestStreamResponse2OpenAI(t *testing.T) {
	convey.Convey("StreamResponse2OpenAI", t, func() {
		streamState := anthropic.NewStreamState()
		m := &meta.Meta{
			OriginModel: "claude-3-7-sonnet-20250219",
		}

		convey.Convey("should handle signature_delta", func() {
			data := []byte(`{
				"type": "content_block_delta",
				"index": 0,
				"delta": {
					"type": "signature_delta",
					"signature": "test_signature"
				}
			}`)

			resp, err := streamState.StreamResponse2OpenAI(m, data)
			convey.So(err, convey.ShouldBeNil)
			convey.So(resp.Choices[0].Delta.Signature, convey.ShouldEqual, "test_signature")
		})

		convey.Convey("should handle thinking_delta", func() {
			data := []byte(`{
				"type": "content_block_delta",
				"index": 0,
				"delta": {
					"type": "thinking_delta",
					"thinking": "I am thinking"
				}
			}`)

			resp, err := streamState.StreamResponse2OpenAI(m, data)
			convey.So(err, convey.ShouldBeNil)
			convey.So(resp.Choices[0].Delta.ReasoningContent, convey.ShouldEqual, "I am thinking")
		})

		convey.Convey("should capture upstream ID from message_start", func() {
			data := []byte(`{
				"type": "message_start",
				"message": {
					"id": "msg_test_123",
					"type": "message",
					"role": "assistant",
					"model": "claude-3-7-sonnet-20250219",
					"usage": {
						"input_tokens": 10,
						"output_tokens": 0
					}
				}
			}`)

			resp, err := streamState.StreamResponse2OpenAI(m, data)
			convey.So(err, convey.ShouldBeNil)
			convey.So(resp.ID, convey.ShouldEqual, "msg_test_123")
		})
	})
}

func TestResponse2OpenAI(t *testing.T) {
	convey.Convey("Response2OpenAI", t, func() {
		m := &meta.Meta{
			OriginModel: "claude-3-7-sonnet-20250219",
		}

		convey.Convey("should keep every text block of a message that also calls tools", func() {
			data := []byte(`{
				"id": "msg_123",
				"type": "message",
				"role": "assistant",
				"model": "claude-3-7-sonnet-20250219",
				"content": [
					{"type": "text", "text": "Looking it up."},
					{"type": "tool_use", "id": "toolu_1", "name": "get", "input": {"id": 7}},
					{"type": "text", "text": "It is 42."}
				],
				"stop_reason": "tool_use",
				"usage": {"input_tokens": 10, "output_tokens": 20}
			}`)

			resp, err := anthropic.Response2OpenAI(m, data)
			convey.So(err, convey.ShouldBeNil)
			convey.So(
				resp.Choices[0].Message.Content,
				convey.ShouldEqual,
				"Looking it up.It is 42.",
			)
			convey.So(resp.Choices[0].Message.ToolCalls, convey.ShouldHaveLength, 1)
		})

		convey.Convey("should handle thinking and signature in content", func() {
			data := []byte(`{
				"id": "msg_123",
				"type": "message",
				"role": "assistant",
				"model": "claude-3-7-sonnet-20250219",
				"content": [
					{
						"type": "thinking",
						"thinking": "I am thinking...",
						"signature": "test_signature_block"
					},
					{
						"type": "text",
						"text": "Hello"
					}
				],
				"usage": {
					"input_tokens": 10,
					"output_tokens": 20
				}
			}`)

			resp, err := anthropic.Response2OpenAI(m, data)
			convey.So(err, convey.ShouldBeNil)
			convey.So(resp.ID, convey.ShouldEqual, "msg_123")
			convey.So(
				resp.Choices[0].Message.ReasoningContent,
				convey.ShouldEqual,
				"I am thinking...",
			)
			convey.So(resp.Choices[0].Message.Signature, convey.ShouldEqual, "test_signature_block")
			convey.So(resp.Choices[0].Message.Content, convey.ShouldEqual, "Hello")
		})
	})
}

func TestOpenAIConvertRequest_DisableAutoImageURLToBase64(t *testing.T) {
	channel := &model.Channel{
		Configs: model.ChannelConfigs{
			"disable_auto_image_url_to_base64": true,
		},
	}
	m := meta.NewMeta(
		channel,
		mode.ChatCompletions,
		"claude-sonnet-4-20250514",
		model.ModelConfig{},
	)

	reqBody := relaymodel.GeneralOpenAIRequest{
		Model: "claude-sonnet-4-20250514",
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

	data, err := sonic.Marshal(reqBody)
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(data),
	)
	require.NoError(t, err)

	claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
	require.NoError(t, err)
	require.Len(t, claudeReq.Messages, 1)
	require.Len(t, claudeReq.Messages[0].Content, 1)
	require.NotNil(t, claudeReq.Messages[0].Content[0].Source)
	require.Equal(
		t,
		relaymodel.ClaudeImageSourceTypeURL,
		claudeReq.Messages[0].Content[0].Source.Type,
	)
	require.Equal(t, "https://example.com/test.png", claudeReq.Messages[0].Content[0].Source.URL)
}

func TestOpenAIConvertRequest_KeepsImageURLWhenAutoBase64Fails(t *testing.T) {
	m := meta.NewMeta(
		&model.Channel{},
		mode.ChatCompletions,
		"claude-sonnet-4-20250514",
		model.ModelConfig{},
	)

	reqBody := relaymodel.GeneralOpenAIRequest{
		Model: "claude-sonnet-4-20250514",
		Messages: []relaymodel.Message{
			{
				Role: relaymodel.RoleUser,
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

	data, err := sonic.Marshal(reqBody)
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(data),
	)
	require.NoError(t, err)

	claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
	require.NoError(t, err)
	require.Len(t, claudeReq.Messages, 1)
	require.Len(t, claudeReq.Messages[0].Content, 1)
	require.NotNil(t, claudeReq.Messages[0].Content[0].Source)
	assert.Equal(
		t,
		relaymodel.ClaudeImageSourceTypeURL,
		claudeReq.Messages[0].Content[0].Source.Type,
	)
	assert.Equal(t, "data:image/png;bad", claudeReq.Messages[0].Content[0].Source.URL)
}

func TestOpenAIConvertRequest_AdaptiveThinkingModels(t *testing.T) {
	t.Run("opus 4.7 rewrites enabled thinking to adaptive", func(t *testing.T) {
		m := &meta.Meta{
			ActualModel: "claude-opus-4-7",
			OriginModel: "claude-opus-4-7",
			Mode:        mode.ChatCompletions,
		}

		reqBody := relaymodel.GeneralOpenAIRequest{
			Model: "claude-opus-4-7",
			Messages: []relaymodel.Message{
				{Role: relaymodel.RoleUser, Content: "hello"},
			},
			ReasoningEffort: new("low"),
		}

		data, err := sonic.Marshal(reqBody)
		require.NoError(t, err)

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			bytes.NewBuffer(data),
		)
		require.NoError(t, err)

		claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
		require.NoError(t, err)
		require.NotNil(t, claudeReq.Thinking)
		assert.Equal(t, relaymodel.ClaudeThinkingTypeAdaptive, claudeReq.Thinking.Type)
		assert.Zero(t, claudeReq.Thinking.BudgetTokens)
		require.NotNil(t, claudeReq.OutputConfig)
		require.NotNil(t, claudeReq.OutputConfig.Effort)
		assert.Equal(t, "low", *claudeReq.OutputConfig.Effort)
	})

	t.Run("sonnet 4.5 keeps budget thinking", func(t *testing.T) {
		m := &meta.Meta{
			ActualModel: "claude-sonnet-4-5",
			OriginModel: "claude-sonnet-4-5",
			Mode:        mode.ChatCompletions,
		}

		reqBody := relaymodel.GeneralOpenAIRequest{
			Model: "claude-sonnet-4-5",
			Messages: []relaymodel.Message{
				{Role: relaymodel.RoleUser, Content: "hello"},
			},
			ReasoningEffort: new("low"),
		}

		data, err := sonic.Marshal(reqBody)
		require.NoError(t, err)

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			bytes.NewBuffer(data),
		)
		require.NoError(t, err)

		claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
		require.NoError(t, err)
		require.NotNil(t, claudeReq.Thinking)
		assert.Equal(t, relaymodel.ClaudeThinkingTypeEnabled, claudeReq.Thinking.Type)
		assert.Equal(t, 2048, claudeReq.Thinking.BudgetTokens)
		assert.Nil(t, claudeReq.OutputConfig)
	})

	t.Run("claude 3.7 sonnet keeps budget thinking", func(t *testing.T) {
		m := &meta.Meta{
			ActualModel: "claude-3-7-sonnet-20250219",
			OriginModel: "claude-3-7-sonnet-20250219",
			Mode:        mode.ChatCompletions,
		}

		reqBody := relaymodel.GeneralOpenAIRequest{
			Model: "claude-3-7-sonnet-20250219",
			Messages: []relaymodel.Message{
				{Role: relaymodel.RoleUser, Content: "hello"},
			},
			ReasoningEffort: new("medium"),
		}

		data, err := sonic.Marshal(reqBody)
		require.NoError(t, err)

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			bytes.NewBuffer(data),
		)
		require.NoError(t, err)

		claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
		require.NoError(t, err)
		require.NotNil(t, claudeReq.Thinking)
		assert.Equal(t, relaymodel.ClaudeThinkingTypeEnabled, claudeReq.Thinking.Type)
		assert.Equal(t, 8192, claudeReq.Thinking.BudgetTokens)
		assert.Nil(t, claudeReq.OutputConfig)
	})

	t.Run("future sonnet defaults to adaptive", func(t *testing.T) {
		m := &meta.Meta{
			ActualModel: "claude-sonnet-5-0",
			OriginModel: "claude-sonnet-5-0",
			Mode:        mode.ChatCompletions,
		}

		reqBody := relaymodel.GeneralOpenAIRequest{
			Model: "claude-sonnet-5-0",
			Messages: []relaymodel.Message{
				{Role: relaymodel.RoleUser, Content: "hello"},
			},
			ReasoningEffort: new("high"),
		}

		data, err := sonic.Marshal(reqBody)
		require.NoError(t, err)

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			bytes.NewBuffer(data),
		)
		require.NoError(t, err)

		claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
		require.NoError(t, err)
		require.NotNil(t, claudeReq.Thinking)
		assert.Equal(t, relaymodel.ClaudeThinkingTypeAdaptive, claudeReq.Thinking.Type)
		assert.Zero(t, claudeReq.Thinking.BudgetTokens)
		require.NotNil(t, claudeReq.OutputConfig)
		require.NotNil(t, claudeReq.OutputConfig.Effort)
		assert.Equal(t, "high", *claudeReq.OutputConfig.Effort)
	})

	t.Run("mythos removes unsupported disabled thinking", func(t *testing.T) {
		m := &meta.Meta{
			ActualModel: "claude-mythos-preview",
			OriginModel: "claude-mythos-preview",
			Mode:        mode.ChatCompletions,
		}

		reqBody := relaymodel.GeneralOpenAIRequest{
			Model: "claude-mythos-preview",
			Messages: []relaymodel.Message{
				{Role: relaymodel.RoleUser, Content: "hello"},
			},
			ReasoningEffort: new("none"),
		}

		data, err := sonic.Marshal(reqBody)
		require.NoError(t, err)

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			bytes.NewBuffer(data),
		)
		require.NoError(t, err)

		claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
		require.NoError(t, err)
		assert.Nil(t, claudeReq.Thinking)
	})
}

func TestConvertRequestToBytes_PreservesNativeThinking(t *testing.T) {
	m := &meta.Meta{
		ActualModel: "claude-opus-4-7",
		OriginModel: "claude-opus-4-7",
		Mode:        mode.Anthropic,
	}

	reqBody := map[string]any{
		"model":      "claude-opus-4-7",
		"max_tokens": 4096,
		"messages": []map[string]any{
			{"role": "user", "content": "hello"},
		},
		"thinking": map[string]any{
			"type":          "enabled",
			"budget_tokens": 2048,
		},
	}

	data, err := sonic.Marshal(reqBody)
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/messages",
		bytes.NewBuffer(data),
	)
	require.NoError(t, err)

	normalized, err := anthropic.ConvertRequestToBytes(m, req)
	require.NoError(t, err)

	var converted map[string]any
	require.NoError(t, sonic.Unmarshal(normalized, &converted))

	thinking, ok := converted["thinking"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "enabled", thinking["type"])
	assert.Equal(t, float64(2048), thinking["budget_tokens"])
}

func TestOpenAIConvertRequest_Claude3SonnetOldIDKeepsBudgetThinking(t *testing.T) {
	m := &meta.Meta{
		ActualModel: "claude-3-sonnet-20240229",
		OriginModel: "claude-3-sonnet-20240229",
		Mode:        mode.ChatCompletions,
	}

	reqBody := relaymodel.GeneralOpenAIRequest{
		Model: "claude-3-sonnet-20240229",
		Messages: []relaymodel.Message{
			{Role: relaymodel.RoleUser, Content: "hello"},
		},
		ReasoningEffort: new("low"),
	}

	data, err := sonic.Marshal(reqBody)
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(data),
	)
	require.NoError(t, err)

	claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
	require.NoError(t, err)
	require.NotNil(t, claudeReq.Thinking)
	assert.Equal(t, relaymodel.ClaudeThinkingTypeEnabled, claudeReq.Thinking.Type)
	assert.Equal(t, 2048, claudeReq.Thinking.BudgetTokens)
	assert.Nil(t, claudeReq.OutputConfig)
}

func TestOpenAIConvertRequest_ThinkingBudgetRaisesMaxTokens(t *testing.T) {
	m := &meta.Meta{
		ActualModel: "claude-3-7-sonnet-20250219",
		OriginModel: "claude-3-7-sonnet-20250219",
		Mode:        mode.ChatCompletions,
	}

	reqBody := relaymodel.ClaudeOpenAIRequest{
		Model:           "claude-3-7-sonnet-20250219",
		MaxTokens:       1000,
		ReasoningEffort: new("minimal"),
		Messages: []*relaymodel.ClaudeOpenaiMessage{
			{
				Message: relaymodel.Message{
					Role:    relaymodel.RoleUser,
					Content: "hello",
				},
			},
		},
	}

	data, err := sonic.Marshal(reqBody)
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(data),
	)
	require.NoError(t, err)

	claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
	require.NoError(t, err)
	require.NotNil(t, claudeReq.Thinking)
	assert.Equal(t, relaymodel.ClaudeThinkingTypeEnabled, claudeReq.Thinking.Type)
	assert.Equal(t, 1024, claudeReq.Thinking.BudgetTokens)
	assert.Equal(t, 2048, claudeReq.MaxTokens)
}

func TestOpenAIConvertRequest_UsesOriginModelNameFirst(t *testing.T) {
	m := &meta.Meta{
		ActualModel: "mapped-upstream-model",
		OriginModel: "claude-opus-4-7",
		Mode:        mode.ChatCompletions,
	}

	reqBody := relaymodel.ClaudeOpenAIRequest{
		Model:           "claude-opus-4-7",
		ReasoningEffort: new("low"),
		Messages: []*relaymodel.ClaudeOpenaiMessage{
			{
				Message: relaymodel.Message{
					Role:    relaymodel.RoleUser,
					Content: "hello",
				},
			},
		},
	}

	data, err := sonic.Marshal(reqBody)
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(data),
	)
	require.NoError(t, err)

	claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
	require.NoError(t, err)
	require.NotNil(t, claudeReq.Thinking)
	assert.Equal(t, relaymodel.ClaudeThinkingTypeAdaptive, claudeReq.Thinking.Type)
	require.NotNil(t, claudeReq.OutputConfig)
	require.NotNil(t, claudeReq.OutputConfig.Effort)
	assert.Equal(t, "low", *claudeReq.OutputConfig.Effort)
}

func TestOpenAIConvertRequest_Opus47OmitsSamplingParams(t *testing.T) {
	t.Run("without thinking", func(t *testing.T) {
		m := &meta.Meta{
			ActualModel: "claude-opus-4-7",
			OriginModel: "claude-opus-4-7",
			Mode:        mode.ChatCompletions,
		}

		reqBody := relaymodel.ClaudeOpenAIRequest{
			Model:       "claude-opus-4-7",
			Temperature: new(0.7),
			TopP:        new(0.9),
			TopK:        40,
			Messages: []*relaymodel.ClaudeOpenaiMessage{
				{
					Message: relaymodel.Message{
						Role:    relaymodel.RoleUser,
						Content: "hello",
					},
				},
			},
		}

		data, err := sonic.Marshal(reqBody)
		require.NoError(t, err)

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			bytes.NewBuffer(data),
		)
		require.NoError(t, err)

		claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
		require.NoError(t, err)
		assert.Nil(t, claudeReq.Temperature)
		assert.Nil(t, claudeReq.TopP)
		assert.Equal(t, 0, claudeReq.TopK)
	})

	t.Run("with adaptive thinking and high top_p", func(t *testing.T) {
		m := &meta.Meta{
			ActualModel: "claude-opus-4-7",
			OriginModel: "claude-opus-4-7",
			Mode:        mode.ChatCompletions,
		}

		reqBody := relaymodel.ClaudeOpenAIRequest{
			Model:           "claude-opus-4-7",
			ReasoningEffort: new("low"),
			TopP:            new(0.98),
			Messages: []*relaymodel.ClaudeOpenaiMessage{
				{
					Message: relaymodel.Message{
						Role:    relaymodel.RoleUser,
						Content: "hello",
					},
				},
			},
		}

		data, err := sonic.Marshal(reqBody)
		require.NoError(t, err)

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			bytes.NewBuffer(data),
		)
		require.NoError(t, err)

		claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
		require.NoError(t, err)
		assert.Nil(t, claudeReq.Temperature)
		assert.Nil(t, claudeReq.TopP)
		assert.Equal(t, 0, claudeReq.TopK)
	})

	t.Run("older model keeps sampling params", func(t *testing.T) {
		m := &meta.Meta{
			ActualModel: "claude-opus-4-6",
			OriginModel: "claude-opus-4-6",
			Mode:        mode.ChatCompletions,
		}

		reqBody := relaymodel.ClaudeOpenAIRequest{
			Model:       "claude-opus-4-6",
			Temperature: new(0.7),
			TopK:        40,
			Messages: []*relaymodel.ClaudeOpenaiMessage{
				{
					Message: relaymodel.Message{
						Role:    relaymodel.RoleUser,
						Content: "hello",
					},
				},
			},
		}

		data, err := sonic.Marshal(reqBody)
		require.NoError(t, err)

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			bytes.NewBuffer(data),
		)
		require.NoError(t, err)

		claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
		require.NoError(t, err)
		require.NotNil(t, claudeReq.Temperature)
		assert.InDelta(t, 0.7, *claudeReq.Temperature, 1e-9)
		assert.Equal(t, 40, claudeReq.TopK)
	})
}

func TestResponse2OpenAI_StopReasonMapping(t *testing.T) {
	cases := map[string]string{
		"end_turn":                      "stop",
		"stop_sequence":                 "stop",
		"max_tokens":                    "length",
		"tool_use":                      "tool_calls",
		"model_context_window_exceeded": "length",
		"refusal":                       "content_filter",
		"pause_turn":                    "stop",
	}

	for stopReason, want := range cases {
		t.Run(stopReason, func(t *testing.T) {
			data := []byte(`{
				"id": "msg_1",
				"type": "message",
				"role": "assistant",
				"model": "claude-sonnet-4-5",
				"content": [{"type": "text", "text": "hi"}],
				"stop_reason": "` + stopReason + `",
				"usage": {"input_tokens": 1, "output_tokens": 1}
			}`)

			resp, err := anthropic.Response2OpenAI(
				&meta.Meta{OriginModel: "claude-sonnet-4-5"},
				data,
			)
			require.NoError(t, err)
			assert.Equal(t, want, resp.Choices[0].FinishReason)
		})
	}
}

func TestStreamResponse2OpenAIUsageMerge(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		deltas                            []string
		input, cached, creation, searches int64
	}{
		{"output only", []string{`{"output_tokens":5}`}, 100, 30, 20, 2},
		{"updated usage", []string{`{"input_tokens":110,"output_tokens":5,"cache_read_input_tokens":40,"cache_creation_input_tokens":25,"server_tool_use":{"web_search_requests":3}}`}, 110, 40, 25, 3},
		{"explicit zeros", []string{`{"input_tokens":0,"output_tokens":5,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}`}, 0, 0, 0, 2},
		{"successive partial deltas", []string{
			`{"input_tokens":110,"output_tokens":5,"cache_creation_input_tokens":25,"server_tool_use":{"web_search_requests":3}}`,
			`{"cache_read_input_tokens":40}`,
		}, 110, 40, 25, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := anthropic.NewStreamState()
			m := &meta.Meta{OriginModel: "claude-sonnet-4-5"}
			start, err := state.StreamResponse2OpenAI(
				m,
				[]byte(
					`{"type":"message_start","message":{"id":"msg_usage","usage":{"input_tokens":100,"output_tokens":1,"cache_read_input_tokens":30,"cache_creation_input_tokens":20,"server_tool_use":{"web_search_requests":2}}}}`,
				),
			)
			require.NoError(t, err)
			require.NotNil(t, start.Usage)

			var final *relaymodel.ChatCompletionsStreamResponse
			for _, delta := range tc.deltas {
				final, err = state.StreamResponse2OpenAI(
					m,
					[]byte(
						`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":`+delta+`}`,
					),
				)
				require.NoError(t, err)
				require.NotNil(t, final.Usage)
			}

			assert.Equal(t, tc.input+tc.cached+tc.creation, final.Usage.PromptTokens)
			assert.EqualValues(t, 5, final.Usage.CompletionTokens)
			assert.Equal(t, tc.input+tc.cached+tc.creation+5, final.Usage.TotalTokens)
			require.NotNil(t, final.Usage.PromptTokensDetails)
			assert.Equal(t, tc.cached, final.Usage.PromptTokensDetails.CachedTokens)
			assert.Equal(t, tc.creation, final.Usage.PromptTokensDetails.CacheCreationTokens)
			assert.EqualValues(t, tc.searches, final.Usage.WebSearchCount)
			assert.EqualValues(t, 150, start.Usage.PromptTokens)
		})
	}
}

func TestOpenAIConvertRequest_AssistantReasoningDoesNotReplaceContent(t *testing.T) {
	m := meta.NewMeta(
		&model.Channel{},
		mode.ChatCompletions,
		"claude-sonnet-4-20250514",
		model.ModelConfig{},
	)

	reqBody := relaymodel.GeneralOpenAIRequest{
		Model: "claude-sonnet-4-20250514",
		Messages: []relaymodel.Message{
			{Role: "user", Content: "hi"},
			{
				Role:             "assistant",
				Content:          "final answer",
				ReasoningContent: "private chain of thought",
			},
			{Role: "user", Content: "thanks"},
		},
	}

	data, err := sonic.Marshal(reqBody)
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(data),
	)
	require.NoError(t, err)

	claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
	require.NoError(t, err)
	require.Len(t, claudeReq.Messages, 3)
	require.Len(t, claudeReq.Messages[1].Content, 1)
	require.Equal(t, "final answer", claudeReq.Messages[1].Content[0].Text)
}

func TestOpenAIConvertRequest_DeveloperMessageBecomesSystem(t *testing.T) {
	m := meta.NewMeta(
		&model.Channel{},
		mode.ChatCompletions,
		"claude-sonnet-4-20250514",
		model.ModelConfig{},
	)

	reqBody := relaymodel.GeneralOpenAIRequest{
		Model: "claude-sonnet-4-20250514",
		Messages: []relaymodel.Message{
			{Role: relaymodel.RoleDeveloper, Content: "Answer in Spanish."},
			{Role: "user", Content: "hi"},
		},
	}

	data, err := sonic.Marshal(reqBody)
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(data),
	)
	require.NoError(t, err)

	claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
	require.NoError(t, err)
	require.Len(t, claudeReq.System, 1)
	require.Equal(t, "Answer in Spanish.", claudeReq.System[0].Text)
	require.Len(t, claudeReq.Messages, 1)
	require.Equal(t, relaymodel.RoleUser, claudeReq.Messages[0].Role)
}

func TestOpenAIConvertRequest_StopSequences(t *testing.T) {
	m := meta.NewMeta(
		&model.Channel{},
		mode.ChatCompletions,
		"claude-sonnet-4-20250514",
		model.ModelConfig{},
	)

	newRequest := func(stop any) *http.Request {
		reqBody := relaymodel.GeneralOpenAIRequest{
			Model: "claude-sonnet-4-20250514",
			Messages: []relaymodel.Message{
				{Role: "user", Content: "hi"},
			},
			Stop: stop,
		}

		data, err := sonic.Marshal(reqBody)
		require.NoError(t, err)

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodPost,
			"http://localhost/v1/chat/completions",
			bytes.NewBuffer(data),
		)
		require.NoError(t, err)

		return req
	}

	t.Run("array", func(t *testing.T) {
		claudeReq, err := anthropic.OpenAIConvertRequest(m, newRequest([]any{"END", "STOP"}))
		require.NoError(t, err)
		require.Equal(t, []string{"END", "STOP"}, claudeReq.StopSequences)
	})

	t.Run("string", func(t *testing.T) {
		claudeReq, err := anthropic.OpenAIConvertRequest(m, newRequest("END"))
		require.NoError(t, err)
		require.Equal(t, []string{"END"}, claudeReq.StopSequences)
	})

	t.Run("absent", func(t *testing.T) {
		claudeReq, err := anthropic.OpenAIConvertRequest(m, newRequest(nil))
		require.NoError(t, err)
		require.Empty(t, claudeReq.StopSequences)
	})
}

func TestOpenAIConvertRequest_MaxCompletionTokens(t *testing.T) {
	m := &meta.Meta{
		ActualModel: "claude-sonnet-4-20250514",
		OriginModel: "claude-sonnet-4-20250514",
		Mode:        mode.ChatCompletions,
	}

	data, err := sonic.Marshal(relaymodel.GeneralOpenAIRequest{
		Model:               "claude-sonnet-4-20250514",
		Messages:            []relaymodel.Message{{Role: "user", Content: "hello"}},
		MaxCompletionTokens: 777,
	})
	require.NoError(t, err)

	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBuffer(data),
	)
	require.NoError(t, err)

	claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
	require.NoError(t, err)
	assert.Equal(t, 777, claudeReq.MaxTokens)
}

func TestClaude56ModelListAndOpenAIConversion(t *testing.T) {
	wantModels := map[string]struct {
		input, output, cached, cacheCreation float64
	}{
		"claude-opus-5-6":   {0.004, 0.02, 0.0002, 0.005},
		"claude-sonnet-5-6": {0.002, 0.01, 0.0001, 0.0025},
	}

	found := map[string]model.ModelConfig{}
	for _, cfg := range anthropic.ModelList {
		if _, ok := wantModels[cfg.Model]; ok {
			found[cfg.Model] = cfg
		}
	}

	for modelName, want := range wantModels {
		t.Run(modelName, func(t *testing.T) {
			cfg, ok := found[modelName]
			require.True(t, ok, "missing %s from anthropic.ModelList", modelName)
			assert.Equal(t, mode.ChatCompletions, cfg.Type)
			assert.Equal(t, model.ModelOwnerAnthropic, cfg.Owner)
			assert.Equal(t, int64(5), cfg.RetryTimes)
			assert.InDelta(t, want.input, float64(cfg.Price.InputPrice), 1e-9)
			assert.InDelta(t, want.output, float64(cfg.Price.OutputPrice), 1e-9)
			assert.InDelta(t, want.cached, float64(cfg.Price.CachedPrice), 1e-9)
			assert.InDelta(t, want.cacheCreation, float64(cfg.Price.CacheCreationPrice), 1e-9)

			maxCtx, ok := cfg.MaxContextTokens()
			require.True(t, ok)
			assert.Equal(t, 1000000, maxCtx)

			maxOut, ok := cfg.MaxOutputTokens()
			require.True(t, ok)
			assert.Equal(t, 128000, maxOut)

			vision, ok := cfg.SupportVision()
			require.True(t, ok)
			assert.True(t, vision)

			toolChoice, ok := cfg.SupportToolChoice()
			require.True(t, ok)
			assert.True(t, toolChoice)

			m := &meta.Meta{
				ActualModel: modelName,
				OriginModel: modelName,
				Mode:        mode.ChatCompletions,
			}

			// With reasoning_effort=xhigh, adaptive thinking must not raise max_tokens.
			data, err := sonic.Marshal(relaymodel.ClaudeOpenAIRequest{
				Model:           modelName,
				MaxTokens:       1000,
				ReasoningEffort: new("xhigh"),
				Temperature:     new(0.7),
				TopP:            new(0.98),
				TopK:            40,
				Messages: []*relaymodel.ClaudeOpenaiMessage{
					{Message: relaymodel.Message{Role: relaymodel.RoleUser, Content: "hello"}},
				},
			})
			require.NoError(t, err)

			req, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"http://localhost/v1/chat/completions",
				bytes.NewBuffer(data),
			)
			require.NoError(t, err)

			claudeReq, err := anthropic.OpenAIConvertRequest(m, req)
			require.NoError(t, err)
			assert.Equal(t, 1000, claudeReq.MaxTokens)
			require.NotNil(t, claudeReq.Thinking)
			assert.Equal(t, relaymodel.ClaudeThinkingTypeAdaptive, claudeReq.Thinking.Type)
			assert.Zero(t, claudeReq.Thinking.BudgetTokens)
			require.NotNil(t, claudeReq.OutputConfig)
			require.NotNil(t, claudeReq.OutputConfig.Effort)
			assert.Equal(t, "max", *claudeReq.OutputConfig.Effort)
			assert.Nil(t, claudeReq.Temperature)
			assert.Nil(t, claudeReq.TopP)
			assert.Zero(t, claudeReq.TopK)

			// Without thinking, sampling params are still omitted.
			plainData, err := sonic.Marshal(relaymodel.ClaudeOpenAIRequest{
				Model:       modelName,
				Temperature: new(0.7),
				TopP:        new(0.9),
				TopK:        40,
				Messages: []*relaymodel.ClaudeOpenaiMessage{
					{Message: relaymodel.Message{Role: relaymodel.RoleUser, Content: "hello"}},
				},
			})
			require.NoError(t, err)

			plainReq, err := http.NewRequestWithContext(
				t.Context(),
				http.MethodPost,
				"http://localhost/v1/chat/completions",
				bytes.NewBuffer(plainData),
			)
			require.NoError(t, err)

			plainClaudeReq, err := anthropic.OpenAIConvertRequest(m, plainReq)
			require.NoError(t, err)
			assert.Equal(t, 64000, plainClaudeReq.MaxTokens)
			assert.Nil(t, plainClaudeReq.Temperature)
			assert.Nil(t, plainClaudeReq.TopP)
			assert.Zero(t, plainClaudeReq.TopK)
		})
	}
}

func TestOpenAIConvertRequest_SkipsEmptySystemAndDeveloper(t *testing.T) {
	body := `{"model":"claude-sonnet-4-20250514","messages":[` +
		`{"role":"system","content":""},` +
		`{"role":"developer","content":"  "},` +
		`{"role":"system","content":"be brief"},` +
		`{"role":"user","content":"hi"}]}`
	req, err := http.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"http://localhost/v1/chat/completions",
		bytes.NewBufferString(body),
	)
	require.NoError(t, err)

	claudeReq, err := anthropic.OpenAIConvertRequest(&meta.Meta{
		ActualModel: "claude-sonnet-4-20250514",
		OriginModel: "claude-sonnet-4-20250514",
		Mode:        mode.ChatCompletions,
	}, req)
	require.NoError(t, err)

	require.Len(t, claudeReq.System, 1)
	assert.Equal(t, "be brief", claudeReq.System[0].Text)
}
