//nolint:testpackage
package model

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const customPriceYAMLTestModel = "custom-price-yaml-model"

type customPriceEmptyModelConfigCache struct{}

func (customPriceEmptyModelConfigCache) GetModelConfig(string) (ModelConfig, bool) {
	return ModelConfig{}, false
}

func loadCustomPriceYAMLModelConfig(t *testing.T, content, modelName string) ModelConfig {
	t.Helper()

	useConfigFile(t, content)

	yamlConfig := LoadYAMLConfig()
	require.NotNil(t, yamlConfig)

	cache := applyYAMLConfigToModelConfigCache(customPriceEmptyModelConfigCache{})
	modelConfig, ok := cache.GetModelConfig(modelName)
	require.True(t, ok)

	return modelConfig
}

func requireCustomPriceYAMLError(t *testing.T, content, expectedError string) {
	t.Helper()

	useConfigFile(t, content)

	require.Nil(t, LoadYAMLConfig(), "invalid YAML pricing config must be rejected")

	var yamlConfig YAMLConfig

	err := yaml.Unmarshal([]byte(content), &yamlConfig)
	require.Error(t, err)
	require.ErrorContains(t, err, expectedError)
}

func logCustomPrice(t *testing.T, label string, price Price) {
	t.Helper()

	t.Logf(
		"%s: input=%.10f output=%.10f per_request=%.10f cached=%.10f "+
			"input_unit=%d output_unit=%d effective_input_unit=%d effective_output_unit=%d",
		label,
		float64(price.InputPrice),
		float64(price.OutputPrice),
		float64(price.PerRequestPrice),
		float64(price.CachedPrice),
		int64(price.InputPriceUnit),
		int64(price.OutputPriceUnit),
		price.GetInputPriceUnit(),
		price.GetOutputPriceUnit(),
	)
}

func TestCustomPriceYAML(t *testing.T) {
	t.Run("repository_config_example", func(t *testing.T) {
		exampleContent, err := os.ReadFile(filepath.Join("..", "..", "config.example.yaml"))
		require.NoError(t, err)

		modelConfig := loadCustomPriceYAMLModelConfig(t, string(exampleContent), "gpt-4")
		logCustomPrice(t, "config.example.yaml gpt-4", modelConfig.Price)

		require.Equal(
			t,
			0.03,
			float64(modelConfig.Price.InputPrice),
			"config.example.yaml price.input must populate Price.InputPrice",
		)
		require.Equal(
			t,
			0.06,
			float64(modelConfig.Price.OutputPrice),
			"config.example.yaml price.output must populate Price.OutputPrice",
		)
		require.Equal(t, int64(PriceUnit), modelConfig.Price.GetInputPriceUnit())
		require.Equal(t, int64(PriceUnit), modelConfig.Price.GetOutputPriceUnit())
	})

	t.Run("example_input_output_keys", func(t *testing.T) {
		modelConfig := loadCustomPriceYAMLModelConfig(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      input: 0.03
      output: 0.06
`, customPriceYAMLTestModel)
		logCustomPrice(t, "price.input/output", modelConfig.Price)

		require.Equal(
			t,
			0.03,
			float64(modelConfig.Price.InputPrice),
			"price.input must populate Price.InputPrice",
		)
		require.Equal(
			t,
			0.06,
			float64(modelConfig.Price.OutputPrice),
			"price.output must populate Price.OutputPrice",
		)
	})

	t.Run("json_tag_snake_case_keys", func(t *testing.T) {
		modelConfig := loadCustomPriceYAMLModelConfig(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      input_price: 0.03
      output_price: 0.06
      input_price_unit: 1000000
      output_price_unit: 2000000
      per_request_price: 0.01
      cached_price: 0.015
`, customPriceYAMLTestModel)
		logCustomPrice(t, "price snake_case keys", modelConfig.Price)

		require.Equal(t, 0.03, float64(modelConfig.Price.InputPrice))
		require.Equal(t, 0.06, float64(modelConfig.Price.OutputPrice))
		require.Equal(t, ZeroNullInt64(1000000), modelConfig.Price.InputPriceUnit)
		require.Equal(t, ZeroNullInt64(2000000), modelConfig.Price.OutputPriceUnit)
		require.Equal(t, 0.01, float64(modelConfig.Price.PerRequestPrice))
		require.Equal(t, 0.015, float64(modelConfig.Price.CachedPrice))
	})

	t.Run("lowercased_go_field_yaml_keys", func(t *testing.T) {
		modelConfig := loadCustomPriceYAMLModelConfig(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      inputprice: 0.03
      outputprice: 0.06
      inputpriceunit: 1000000
      outputpriceunit: 2000000
      perrequestprice: 0.01
      cachedprice: 0.015
`, customPriceYAMLTestModel)
		logCustomPrice(t, "price lowercased field keys", modelConfig.Price)

		require.Equal(t, 0.03, float64(modelConfig.Price.InputPrice))
		require.Equal(t, 0.06, float64(modelConfig.Price.OutputPrice))
		require.Equal(t, ZeroNullInt64(1000000), modelConfig.Price.InputPriceUnit)
		require.Equal(t, ZeroNullInt64(2000000), modelConfig.Price.OutputPriceUnit)
		require.Equal(t, 0.01, float64(modelConfig.Price.PerRequestPrice))
		require.Equal(t, 0.015, float64(modelConfig.Price.CachedPrice))
	})

	t.Run("explicit_zero_and_omitted_price", func(t *testing.T) {
		explicitZero := loadCustomPriceYAMLModelConfig(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      inputprice: 0
      outputprice: 0
      inputpriceunit: 0
      outputpriceunit: 0
`, customPriceYAMLTestModel)
		logCustomPrice(t, "explicit zero price", explicitZero.Price)

		omitted := loadCustomPriceYAMLModelConfig(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
`, customPriceYAMLTestModel)
		logCustomPrice(t, "omitted price", omitted.Price)

		require.Equal(t, omitted.Price, explicitZero.Price)
		require.Zero(t, explicitZero.Price.InputPrice)
		require.Zero(t, explicitZero.Price.OutputPrice)
		require.Equal(t, int64(PriceUnit), explicitZero.Price.GetInputPriceUnit())

		canonicalZero := loadCustomPriceYAMLModelConfig(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      input_price: 0
      output_price: 0
      input_price_unit: 0
      output_price_unit: 0
`, customPriceYAMLTestModel)
		require.Equal(t, omitted.Price, canonicalZero.Price)

		usedAmount := decimal.NewFromInt(1500).
			Mul(decimal.NewFromFloat(float64(explicitZero.Price.InputPrice))).
			Div(decimal.NewFromInt(explicitZero.Price.GetInputPriceUnit()))
		require.True(t, usedAmount.IsZero())
		t.Logf(
			"explicit zero and omitted price both yield amount=%s (intentional free)",
			usedAmount.String(),
		)
	})

	t.Run("conflicting_price_keys_rejected", func(t *testing.T) {
		requireCustomPriceYAMLError(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      input: 8.88
      input_price: 9.99
      output: 7.77
      outputprice: 0.06
`, "conflicting keys")
	})

	t.Run("unknown_price_key_rejected", func(t *testing.T) {
		requireCustomPriceYAMLError(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      input_price: 0.03
      outpout_price: 0.06
`, "unknown key")
	})

	t.Run("duplicate_price_key_rejected", func(t *testing.T) {
		requireCustomPriceYAMLError(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      input_price: 0.03
      input_price: 0.04
`, "duplicate key")
	})

	t.Run("merge_key", func(t *testing.T) {
		useConfigFile(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price: &shared
      input_price: 0.03
      output_price: 0.06
  - model: custom-price-yaml-merged
    owner: openai
    type_name: chat
    price:
      <<: *shared
      output_price: 0.09
`)

		yamlConfig := LoadYAMLConfig()
		require.NotNil(t, yamlConfig)
		require.Len(t, yamlConfig.ModelConfigs, 2)

		merged := yamlConfig.ModelConfigs[1].Price
		require.Equal(t, 0.03, float64(merged.InputPrice), "merged key")
		require.Equal(t, 0.09, float64(merged.OutputPrice), "the key of the mapping itself")
	})

	t.Run("merge_key_sequence", func(t *testing.T) {
		useConfigFile(t, `modelconfigs:
  - model: custom-price-yaml-model
    price: &first
      input_price: 0.03
      output_price: 0.06
  - model: custom-price-yaml-second
    price: &second
      input_price: 5
  - model: custom-price-yaml-merged
    price:
      <<: [*first, *second]
`)

		yamlConfig := LoadYAMLConfig()
		require.NotNil(t, yamlConfig)
		require.Len(t, yamlConfig.ModelConfigs, 3)

		merged := yamlConfig.ModelConfigs[2].Price
		require.Equal(
			t,
			0.03,
			float64(merged.InputPrice),
			"of two merged mappings, the first one sets the key",
		)
		require.Equal(t, 0.06, float64(merged.OutputPrice))
	})

	t.Run("merge_key_unknown_key_rejected", func(t *testing.T) {
		requireCustomPriceYAMLError(t, `x-defaults: &shared
  input_price: 0.03
  outpout_price: 0.06
modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      <<: *shared
`, "unknown key")
	})

	t.Run("merge_key_requires_mapping", func(t *testing.T) {
		requireCustomPriceYAMLError(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      <<: 5
`, "merge key requires a mapping or a sequence of mappings")
	})

	t.Run("merge_key_referring_to_itself_rejected", func(t *testing.T) {
		requireCustomPriceYAMLError(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price: &shared
      <<: *shared
`, "merge keys are nested too deeply")
	})

	t.Run("canonical_price_fields", func(t *testing.T) {
		modelConfig := loadCustomPriceYAMLModelConfig(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      per_request_price: 0.01
      input_price: 0.03
      input_price_unit: 1000000
      image_input_price: 0.11
      image_input_price_unit: 1100000
      audio_input_price: 0.12
      audio_input_price_unit: 1200000
      video_input_price: 0.13
      video_input_price_unit: 1300000
      output_price: 0.06
      output_price_unit: 2000000
      image_output_price: 0.21
      image_output_price_unit: 2100000
      audio_output_price: 0.22
      audio_output_price_unit: 2200000
      thinking_mode_output_price: 0.31
      thinking_mode_output_price_unit: 3100000
      cached_price: 0.015
      cached_price_unit: 1500000
      cache_creation_price: 0.016
      cache_creation_hour_price: 0.032
      cache_creation_price_unit: 1600000
      web_search_price: 0.02
      web_search_price_unit: 2000000
`, customPriceYAMLTestModel)
		logCustomPrice(t, "canonical price keys", modelConfig.Price)

		price := modelConfig.Price
		require.Equal(t, 0.01, float64(price.PerRequestPrice))
		require.Equal(t, 0.03, float64(price.InputPrice))
		require.Equal(t, ZeroNullInt64(1000000), price.InputPriceUnit)
		require.Equal(t, 0.11, float64(price.ImageInputPrice))
		require.Equal(t, ZeroNullInt64(1100000), price.ImageInputPriceUnit)
		require.Equal(t, 0.12, float64(price.AudioInputPrice))
		require.Equal(t, ZeroNullInt64(1200000), price.AudioInputPriceUnit)
		require.Equal(t, 0.13, float64(price.VideoInputPrice))
		require.Equal(t, ZeroNullInt64(1300000), price.VideoInputPriceUnit)
		require.Equal(t, 0.06, float64(price.OutputPrice))
		require.Equal(t, ZeroNullInt64(2000000), price.OutputPriceUnit)
		require.Equal(t, 0.21, float64(price.ImageOutputPrice))
		require.Equal(t, ZeroNullInt64(2100000), price.ImageOutputPriceUnit)
		require.Equal(t, 0.22, float64(price.AudioOutputPrice))
		require.Equal(t, ZeroNullInt64(2200000), price.AudioOutputPriceUnit)
		require.Equal(t, 0.31, float64(price.ThinkingModeOutputPrice))
		require.Equal(t, ZeroNullInt64(3100000), price.ThinkingModeOutputPriceUnit)
		require.Equal(t, 0.015, float64(price.CachedPrice))
		require.Equal(t, ZeroNullInt64(1500000), price.CachedPriceUnit)
		require.Equal(t, 0.016, float64(price.CacheCreationPrice))
		require.Equal(t, 0.032, float64(price.CacheCreationHourPrice))
		require.Equal(t, ZeroNullInt64(1600000), price.CacheCreationPriceUnit)
		require.Equal(t, 0.02, float64(price.WebSearchPrice))
		require.Equal(t, ZeroNullInt64(2000000), price.WebSearchPriceUnit)
	})

	t.Run("conditional_prices_strict", func(t *testing.T) {
		modelConfig := loadCustomPriceYAMLModelConfig(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      conditional_prices:
        - condition:
            input_token_min: 100
            inputtokenmax: 200
            output_token_min: 300
            outputtokenmax: 400
            starttime: 1000
            end_time: 2000
            dailystarttime: "09:00"
            daily_end_time: "18:00"
            timezone: "Asia/Shanghai"
            resolution:
              - "1024x1024"
            quality:
              - "hd"
            servicetier: "priority"
            inputmedia: true
            input_video: false
            outputaudio: true
          price:
            input_price: 0.04
            output_price: 0.08
`, customPriceYAMLTestModel)
		require.Len(t, modelConfig.Price.ConditionalPrices, 1)

		conditional := modelConfig.Price.ConditionalPrices[0]
		require.Equal(t, int64(100), conditional.Condition.InputTokenMin)
		require.Equal(t, int64(200), conditional.Condition.InputTokenMax)
		require.Equal(t, int64(300), conditional.Condition.OutputTokenMin)
		require.Equal(t, int64(400), conditional.Condition.OutputTokenMax)
		require.Equal(t, int64(1000), conditional.Condition.StartTime)
		require.Equal(t, int64(2000), conditional.Condition.EndTime)
		require.Equal(t, "09:00", conditional.Condition.DailyStartTime)
		require.Equal(t, "18:00", conditional.Condition.DailyEndTime)
		require.Equal(t, "Asia/Shanghai", conditional.Condition.Timezone)
		require.Equal(t, []string{"1024x1024"}, conditional.Condition.Resolution)
		require.Equal(t, []string{"hd"}, conditional.Condition.Quality)
		require.Equal(t, "priority", conditional.Condition.ServiceTier)
		require.NotNil(t, conditional.Condition.InputMedia)
		require.True(t, *conditional.Condition.InputMedia)
		require.NotNil(t, conditional.Condition.InputVideo)
		require.False(t, *conditional.Condition.InputVideo)
		require.NotNil(t, conditional.Condition.OutputAudio)
		require.True(t, *conditional.Condition.OutputAudio)
		require.Equal(t, 0.04, float64(conditional.Price.InputPrice))
		require.Equal(t, 0.08, float64(conditional.Price.OutputPrice))
	})

	t.Run("conditional_price_condition_conflict_rejected", func(t *testing.T) {
		requireCustomPriceYAMLError(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      conditional_prices:
        - condition:
            input_token_min: 100
            inputtokenmin: 200
          price:
            input_price: 0.04
`, "conflicting keys")
	})

	t.Run("conditional_price_condition_unknown_key_rejected", func(t *testing.T) {
		requireCustomPriceYAMLError(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      conditional_prices:
        - condition:
            input_token_min: 100
            inputtokenminimum: 200
          price:
            input_price: 0.04
`, "unknown key")
	})

	t.Run("conditional_price_unknown_key_rejected", func(t *testing.T) {
		requireCustomPriceYAMLError(t, `modelconfigs:
  - model: custom-price-yaml-model
    owner: openai
    type_name: chat
    price:
      conditional_prices:
        - condition:
            input_token_min: 100
          price:
            input_price: 0.04
          unexpected: true
`, "unknown key")
	})

	t.Run("json_original_pricing", func(t *testing.T) {
		var fromJSON ModelConfig

		err := json.Unmarshal([]byte(`{
			"model": "custom-price-yaml-model",
			"price": {
				"input_price": 0.03,
				"output_price": 0.06,
				"input_price_unit": 1000000,
				"output_price_unit": 2000000,
				"per_request_price": 0.01,
				"cached_price": 0.015
			}
		}`), &fromJSON)
		require.NoError(t, err)
		logCustomPrice(t, "json price", fromJSON.Price)

		require.Equal(t, 0.03, float64(fromJSON.Price.InputPrice))
		require.Equal(t, 0.06, float64(fromJSON.Price.OutputPrice))
		require.Equal(t, ZeroNullInt64(1000000), fromJSON.Price.InputPriceUnit)
		require.Equal(t, ZeroNullInt64(2000000), fromJSON.Price.OutputPriceUnit)
		require.Equal(t, 0.01, float64(fromJSON.Price.PerRequestPrice))
		require.Equal(t, 0.015, float64(fromJSON.Price.CachedPrice))
		require.Equal(t, int64(1000000), fromJSON.Price.GetInputPriceUnit())
		require.Equal(t, int64(2000000), fromJSON.Price.GetOutputPriceUnit())

		usedAmount := decimal.NewFromInt(1500).
			Mul(decimal.NewFromFloat(float64(fromJSON.Price.InputPrice))).
			Div(decimal.NewFromInt(fromJSON.Price.GetInputPriceUnit()))
		require.True(t, usedAmount.Equal(decimal.RequireFromString("0.000045")))

		var fromJSONExampleKeys ModelConfig

		err = json.Unmarshal(
			[]byte(
				`{"model": "custom-price-yaml-model", "price": {"input": 0.03, "output": 0.06}}`,
			),
			&fromJSONExampleKeys,
		)
		require.NoError(t, err)
		logCustomPrice(t, "json example keys", fromJSONExampleKeys.Price)
		require.Zero(t, fromJSONExampleKeys.Price.InputPrice)
		require.Zero(t, fromJSONExampleKeys.Price.OutputPrice)
	})
}
