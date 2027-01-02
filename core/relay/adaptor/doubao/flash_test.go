package doubao_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common/consume"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/doubao"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	kimi     = "kimi-k3-2-flash-261221"
	standard = "deepseek-v4-1-flash-261214"
	economy  = "deepseek-v4-1-flash-economy-261214"
)

func convertFlash(t *testing.T, mt *meta.Meta, body string) map[string]any {
	t.Helper()

	req := httptest.NewRequestWithContext(
		t.Context(),
		http.MethodPost,
		"/",
		strings.NewReader(body),
	)
	res, err := (&doubao.Adaptor{}).ConvertRequest(mt, nil, req)
	require.NoError(t, err)

	var got map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&got))
	require.Equal(t, mt.ActualModel, got["model"])

	return got
}

func TestArkFlashEffort(t *testing.T) {
	for m, body := range map[mode.Mode]string{
		mode.ChatCompletions: `{"reasoning_effort":"%s","thinking":{"type":"enabled"}}`,
		mode.Anthropic:       `{"output_config":{"effort":"%s"}}`,
		mode.Gemini:          `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"%s"}}}`,
		mode.Responses:       `{"reasoning":{"effort":"%s","summary":"auto"}}`,
	} {
		for _, name := range []string{kimi, standard, economy} {
			t.Run(name+"/"+m.String(), func(t *testing.T) {
				mt := &meta.Meta{Mode: m, OriginModel: name, ActualModel: name}
				if name == economy {
					mt.OriginModel = "gpt-5"
				}

				for _, tc := range []struct{ raw, kimiEffort, dsEffort string }{
					{"none", "low", "none"},
					{"minimal", "low", "low"},
					{"low", "low", "low"},
					{"medium", "medium", "high"},
					{"high", "high", "high"},
					{"xhigh", "xhigh", "high"},
					{"max", "max", "max"},
					{"maximum", "max", "max"},
					{"ULTRA", "max", "max"},
				} {
					got := convertFlash(t, mt, fmt.Sprintf(body, tc.raw))

					want := tc.dsEffort
					if name == kimi {
						want = tc.kimiEffort
					}

					assert.NotContains(t, got, "thinking", tc.raw)

					if m == mode.Responses {
						assert.Equal(
							t,
							map[string]any{"effort": want, "summary": "auto"},
							got["reasoning"],
							tc.raw,
						)
						assert.NotContains(t, got, "reasoning_effort")
					} else {
						assert.Equal(t, want, got["reasoning_effort"], tc.raw)
					}
				}
			})
		}
	}
}

func TestArkFlashThinkingSwitch(t *testing.T) {
	for m, body := range map[mode.Mode]string{
		mode.Anthropic: `{"thinking":{"type":"disabled"},"output_config":{"effort":"max"}}`,
		mode.Gemini:    `{"generationConfig":{"thinkingConfig":{"thinkingBudget":0}}}`,
	} {
		for name, want := range map[string]string{kimi: "low", standard: "none", economy: "none"} {
			mt := &meta.Meta{Mode: m, ActualModel: name}
			got := convertFlash(t, mt, body)
			assert.Equal(t, want, got["reasoning_effort"])
			assert.NotContains(t, got, "thinking")
		}
	}

	mt := &meta.Meta{Mode: mode.Gemini, OriginModel: "gpt-5", ActualModel: kimi}
	got := convertFlash(t, mt, `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"xhigh"}}}`)
	assert.Equal(t, "xhigh", got["reasoning_effort"])

	mt = &meta.Meta{Mode: mode.ChatCompletions, OriginModel: kimi, ActualModel: "ep-123"}
	got = convertFlash(t, mt, `{"thinking":{"type":"disabled"}}`)
	assert.NotContains(t, got, "thinking")
	assert.Equal(t, "low", got["reasoning_effort"])

	mt.Mode = mode.Responses
	got = convertFlash(t, mt, `{"thinking":{"type":"disabled"},"reasoning":null}`)
	assert.NotContains(t, got, "thinking")
	assert.Equal(t, map[string]any{"effort": "low"}, got["reasoning"])

	mt.Mode = mode.ChatCompletions
	mt.ActualModel = standard
	got = convertFlash(
		t,
		mt,
		`{"thinking":{"type":"disabled"},"tool_choice":"required","temperature":0.2}`,
	)
	assert.Equal(t, "none", got["reasoning_effort"])
	assert.NotContains(t, got, "thinking")
	assert.Equal(t, "required", got["tool_choice"])
	assert.Equal(t, 0.2, got["temperature"])

	got = convertFlash(
		t,
		mt,
		`{"reasoning_effort":"max","tool_choice":"required","temperature":0.2,"top_p":0.8}`,
	)
	assert.Equal(t, "required", got["tool_choice"])
	assert.Equal(t, 0.2, got["temperature"])
	assert.Equal(t, 0.8, got["top_p"])

	mt.ActualModel = "doubao-seed-1-6-250615"
	got = convertFlash(t, mt, `{"reasoning_effort":"minimal","temperature":0.2}`)
	assert.Equal(t, "minimal", got["reasoning_effort"])
	assert.Equal(t, map[string]any{"type": "disabled"}, got["thinking"])
	assert.Equal(t, 0.2, got["temperature"])
}

func TestArkDeepSeekDisabled(t *testing.T) {
	for _, name := range []string{standard, economy} {
		mt := &meta.Meta{ActualModel: name}
		for _, raw := range []string{"minimal", "low", "medium", "high", "xhigh", "max"} {
			mt.Mode = mode.ChatCompletions
			got := convertFlash(
				t,
				mt,
				`{"thinking":{"type":"disabled"},"reasoning_effort":"`+raw+`"}`,
			)
			assert.Equal(t, "none", got["reasoning_effort"], raw)
			assert.NotContains(t, got, "thinking")

			mt.Mode = mode.Responses
			got = convertFlash(
				t,
				mt,
				`{"thinking":{"type":"disabled"},"reasoning":{"effort":"`+raw+`","summary":"auto"}}`,
			)
			assert.Equal(
				t,
				map[string]any{"effort": "none", "summary": "auto"},
				got["reasoning"],
				raw,
			)
			assert.NotContains(t, got, "thinking")
		}

		got := convertFlash(
			t,
			&meta.Meta{Mode: mode.Responses, ActualModel: name},
			`{"thinking":{"type":"disabled"}}`,
		)
		assert.Equal(t, map[string]any{"effort": "none"}, got["reasoning"])
		assert.NotContains(t, got, "thinking")
	}
}

func TestArkFlashGeminiDefaultEffort(t *testing.T) {
	for _, name := range []string{kimi, standard, economy} {
		mt := &meta.Meta{Mode: mode.Gemini, ActualModel: name}
		for _, cfg := range []string{`{"includeThoughts":false}`, `{"includeThoughts":true}`, `{"thinkingBudget":-1}`} {
			got := convertFlash(t, mt, `{"generationConfig":{"thinkingConfig":`+cfg+`}}`)
			assert.NotContains(t, got, "reasoning_effort", cfg)
		}
	}
}

func TestArkFlashSampling(t *testing.T) {
	for _, name := range []string{kimi, standard, economy} {
		const params = `"temperature":0.2,"top_p":0.8,"frequency_penalty":0.5,"presence_penalty":0.5`

		for m, body := range map[mode.Mode]string{
			mode.ChatCompletions: `{"model":"` + name + `",` + params + `}`,
			mode.Responses:       `{"model":"` + name + `",` + params + `}`,
			mode.Anthropic:       `{` + params + `}`,
			mode.Gemini:          `{"generationConfig":{"temperature":0.2,"topP":0.8,"frequencyPenalty":0.5,"presencePenalty":0.5}}`,
		} {
			got := convertFlash(t, &meta.Meta{Mode: m, ActualModel: name}, body)
			if name == kimi {
				assert.NotContains(t, got, "temperature", m)
			} else {
				assert.Equal(t, 0.2, got["temperature"], m)
			}

			assert.Equal(t, 0.8, got["top_p"], m)

			for _, key := range []string{"frequency_penalty", "presence_penalty", "thinking", "reasoning_effort", "reasoning"} {
				assert.NotContains(t, got, key, m)
			}
		}
	}
}

func TestArkKimiCacheTTL(t *testing.T) {
	for _, m := range []mode.Mode{mode.ChatCompletions, mode.Responses} {
		mt := &meta.Meta{Mode: m, OriginModel: "alias", ActualModel: kimi}
		for _, options := range []string{
			`{"ttl":"5m"}`, `{"ttl":"1h"}`, `{"mode":"implicit","ttl":"1h"}`,
			`{"mode":"explicit","ttl":"1h"}`, `{"mode":"EXPLICIT","ttl":"1h"}`,
		} {
			got := convertFlash(t, mt, `{"prompt_cache_options":`+options+`}`)
			data, err := json.Marshal(got["prompt_cache_options"])
			require.NoError(t, err)
			assert.JSONEq(t, options, string(data))
		}
	}

	mt := &meta.Meta{Mode: mode.Anthropic, ActualModel: kimi}
	got := convertFlash(t, mt, `{"messages":[{"role":"user","content":[
		{"type":"tool_result","tool_use_id":"a","content":[
			{"type":"text","text":"ok","cache_control":{"type":"ephemeral","ttl":"1h"}}
		]}
	]}]}`)
	assert.NotContains(t, got, "prompt_cache_options")
	assert.NotContains(t, fmt.Sprint(got["messages"]), "cache_control")
	assert.Contains(t, fmt.Sprint(got["messages"]), "ok")
}

func flashConfig(t *testing.T, name string) model.ModelConfig {
	t.Helper()

	for _, cfg := range doubao.ModelList {
		if cfg.Model == name {
			return cfg
		}
	}

	t.Fatalf("missing preset %s", name)

	return model.ModelConfig{}
}

func flashReply(t *testing.T, mt *meta.Meta, mime, body string) adaptor.DoResponseResult {
	t.Helper()

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil)
	result, err := (&doubao.Adaptor{}).DoResponse(mt, nil, c, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {mime}},
		Body:       io.NopCloser(strings.NewReader(body)),
	})
	require.Nil(t, err)

	return result
}

func TestArkKimiCacheBilling(t *testing.T) {
	const mixed = `"input_cache_write_5m_tokens":1000,"input_cache_write_1h_tokens":2000`

	for _, tc := range []struct {
		mode    mode.Mode
		details string
		writes  float64
	}{
		{mode.ChatCompletions, `"cache_write_tokens":3000,` + mixed, 0.010},
		{mode.Responses, mixed, 0.010},
		{mode.Anthropic, `"input_cache_write_5m_tokens":3000`, 0.006},
		{mode.Anthropic, mixed, 0.010},
		{mode.Gemini, `"cache_write_tokens":3000,"input_cache_write_1h_tokens":3000`, 0.012},
		{mode.ChatCompletions, `"cache_write_tokens":3000`, 0.006},
	} {
		mt := meta.NewMeta(nil, tc.mode, kimi, flashConfig(t, kimi))

		body := `{"choices":[],"usage":{
			"prompt_tokens":5000,"completion_tokens":1000,"total_tokens":6000,
			"prompt_tokens_details":{"cached_tokens":1000,` + tc.details + `}}}`
		if tc.mode == mode.Responses {
			body = `{"status":"completed","usage":{
				"input_tokens":5000,"output_tokens":1000,"total_tokens":6000,
				"input_tokens_details":{"cached_tokens":1000,` + tc.details + `}}}`
		}

		result := flashReply(t, mt, "application/json", body)
		assert.EqualValues(t, 3000, result.Usage.CacheCreationTokens, tc.details)
		amount := consume.CalculateAmountDetail(
			http.StatusOK,
			result.Usage,
			result.UsageContext,
			mt.ModelConfig.Price,
		)
		assert.Equal(t, 0.002, amount.InputAmount)
		assert.Equal(t, tc.writes, amount.CacheCreationAmount)
		assert.InDelta(t, 0.01004+tc.writes, amount.UsedAmount, 1e-12)
	}
}

func TestArkFlashMessagesHistory(t *testing.T) {
	const body = `{"messages":[{"role":"assistant","content":[
		{"type":"thinking","thinking":"plan"},{"type":"tool_use","id":"a","name":"lookup","input":{}}
	]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"ok"}]}]}`

	for _, name := range []string{standard, economy, kimi} {
		got := convertFlash(t, &meta.Meta{Mode: mode.Anthropic, ActualModel: name}, body)
		msgs, ok := got["messages"].([]any)
		require.True(t, ok)
		require.Len(t, msgs, 2)
		first, ok := msgs[0].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "plan", first["reasoning_content"])
		assert.Empty(t, first["content"])
		assert.Len(t, first["tool_calls"], 1)
	}
}

func TestArkFlashPresets(t *testing.T) {
	for _, tc := range []struct {
		name            string
		context, output int
		price           model.Price
		amount          float64
	}{
		{kimi, 1048576, 1048576, model.Price{InputPrice: 0.002, CachedPrice: 0.00004, OutputPrice: 0.008, CacheCreationPrice: 0.002, CacheCreationHourPrice: 0.004}, 0.01204},
		{standard, 1024000, 384000, model.Price{InputPrice: 0.002, CachedPrice: 0.00004, OutputPrice: 0.008}, 0.01004},
		{economy, 1024000, 384000, model.Price{InputPrice: 0.0016, CachedPrice: 0.000032, OutputPrice: 0.0064}, 0.008032},
	} {
		var matches int
		for _, cfg := range doubao.ModelList {
			if cfg.Model != tc.name {
				continue
			}

			matches++

			assert.Equal(t, mode.ChatCompletions, cfg.Type)
			assert.Equal(t, model.ModelOwnerDoubao, cfg.Owner)
			require.NoError(t, cfg.Price.ValidateConditionalPrices())
			assert.Equal(t, tc.name == standard, cfg.ShouldSummaryServiceTier())

			if tc.name == standard {
				tc.price.ConditionalPrices = []model.ConditionalPrice{
					{
						Condition: model.PriceCondition{ServiceTier: "flex"},
						Price: model.Price{
							InputPrice:  0.001,
							CachedPrice: 0.00002,
							OutputPrice: 0.004,
						},
					},
				}
			}

			assert.Equal(t, tc.price, cfg.Price)

			// 1K each of uncached input, cache hits and output, plus 1K writes for Kimi.
			usage := model.Usage{InputTokens: 2000, CachedTokens: 1000, OutputTokens: 1000}
			if tc.name == kimi {
				usage.InputTokens += 1000
				usage.CacheCreationTokens = 1000
			}

			usage.TotalTokens = usage.InputTokens + usage.OutputTokens
			amount := consume.CalculateAmountDetail(
				http.StatusOK,
				usage,
				model.UsageContext{},
				cfg.Price,
			)
			assert.Equal(t, tc.amount, amount.UsedAmount)

			flex := consume.CalculateAmountDetail(
				http.StatusOK,
				usage,
				model.UsageContext{ServiceTier: "flex"},
				cfg.Price,
			)
			if tc.name == standard {
				assert.Equal(t, 0.00502, flex.UsedAmount)
			} else {
				assert.Equal(t, tc.amount, flex.UsedAmount)
			}

			assert.Equal(t, model.NewModelConfig(
				model.WithModelConfigMaxContextTokens(tc.context),
				model.WithModelConfigMaxOutputTokens(tc.output),
				model.WithModelConfigVision(true),
				model.WithModelConfigToolChoice(true),
			), cfg.Config)
		}

		assert.Equal(t, 1, matches, tc.name)
	}
}

func TestArkDeepSeekFlexStore(t *testing.T) {
	mt := &meta.Meta{Mode: mode.Responses, ActualModel: standard}
	for _, store := range []string{"", `,"store":true`, `,"store":false`} {
		got := convertFlash(t, mt, `{"model":"`+standard+`","service_tier":"flex"`+store+`}`)
		assert.Equal(t, false, got["store"])
	}

	got := convertFlash(t, mt, `{"service_tier":"default","store":true}`)
	assert.Equal(t, true, got["store"])
}

func TestArkDeepSeekServiceTier(t *testing.T) {
	const (
		chatUsage     = `"usage":{"prompt_tokens":2000,"prompt_tokens_details":{"cached_tokens":1000},"completion_tokens":1000,"total_tokens":3000}`
		responseUsage = `"usage":{"input_tokens":2000,"input_tokens_details":{"cached_tokens":1000},"output_tokens":1000,"total_tokens":3000}`
	)

	for _, m := range []mode.Mode{mode.ChatCompletions, mode.Responses, mode.Anthropic, mode.Gemini} {
		mt := meta.NewMeta(nil, m, standard, flashConfig(t, standard))
		mt.RequestUsageContext.ServiceTier = "flex"

		req := `{"service_tier":"flex"}`
		if m == mode.Gemini {
			req = `{"serviceTier":"flex"}`
		}

		got := convertFlash(t, mt, req)
		assert.Equal(t, "flex", got["service_tier"], m)
		assert.NotContains(t, got, "serviceTier")

		if m == mode.Anthropic {
			auto := convertFlash(t, mt, `{"service_tier":"auto"}`)
			assert.NotContains(t, auto, "service_tier")
		}

		for tier, cost := range map[string]float64{"default": 0.01004, "flex": 0.00502} {
			field := `"service_tier":"` + tier + `"`
			reply := `{"id":"chat",` + field + `,"choices":[],` + chatUsage + `}`

			stream := `data: {"id":"chat",` + field + `,"choices":[{"delta":{"content":"ok"}}]}

data: {"id":"chat","choices":[],` + chatUsage + `}

data: [DONE]

`
			if m == mode.Responses {
				reply = `{"id":"resp",` + field + `,"status":"completed",` + responseUsage + `}`
				stream = `data: {"type":"response.created","response":{"id":"resp",` + field + `}}

data: {"type":"response.completed","response":{"id":"resp","status":"completed",` + responseUsage + `}}

`
			}

			for mime, body := range map[string]string{"application/json": reply, "text/event-stream": stream} {
				t.Run(m.String()+"/"+tier+"/"+mime, func(t *testing.T) {
					result := flashReply(t, mt, mime, body)
					assert.Equal(t, tier, result.UsageContext.ServiceTier)
					ctx := result.UsageContext.WithFallback(mt.RequestUsageContext)
					amount := consume.CalculateAmountDetail(
						http.StatusOK,
						result.Usage,
						ctx,
						mt.ModelConfig.Price,
					)
					assert.Equal(t, cost, amount.UsedAmount)
				})
			}
		}
	}
}
