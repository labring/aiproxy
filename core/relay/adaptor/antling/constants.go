package antling

import (
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/mode"
)

const (
	ling33Flash     = "Ling-3.3-flash"
	ling33MaxTokens = 32_000
)

var ModelList = []model.ModelConfig{
	{
		Model: ling33Flash,
		Type:  mode.ChatCompletions,
		Owner: model.ModelOwnerAntGroup,
		// Direct Ant Ling API rates in CNY per 1,000 tokens.
		Price: model.Price{
			InputPrice:  0.0022,
			OutputPrice: 0.0088,
			CachedPrice: 0.00022,
		},
		Config: model.NewModelConfig(
			model.WithModelConfigMaxContextTokens(1_000_000),
			model.WithModelConfigMaxOutputTokens(ling33MaxTokens),
			model.WithModelConfigVision(true),
			model.WithModelConfigToolChoice(true),
		),
	},
	{
		Model: "Ling-1T",
		Type:  mode.ChatCompletions,
		Owner: model.ModelOwnerAntGroup,
		Config: model.NewModelConfig(
			model.WithModelConfigToolChoice(true),
		),
	},
	{
		Model: "Ling-2.5-1T",
		Type:  mode.ChatCompletions,
		Owner: model.ModelOwnerAntGroup,
		Config: model.NewModelConfig(
			model.WithModelConfigToolChoice(true),
		),
	},
	{
		Model: "Ling-flash-2.0",
		Type:  mode.ChatCompletions,
		Owner: model.ModelOwnerAntGroup,
		Config: model.NewModelConfig(
			model.WithModelConfigToolChoice(true),
		),
	},
	{
		Model: "Ling-mini-2.0",
		Type:  mode.ChatCompletions,
		Owner: model.ModelOwnerAntGroup,
		Config: model.NewModelConfig(
			model.WithModelConfigToolChoice(true),
		),
	},
	{
		Model: "Ring-2.5-1T",
		Type:  mode.ChatCompletions,
		Owner: model.ModelOwnerAntGroup,
		Config: model.NewModelConfig(
			model.WithModelConfigToolChoice(true),
		),
	},
	{
		Model: "Ring-flash-2.0",
		Type:  mode.ChatCompletions,
		Owner: model.ModelOwnerAntGroup,
		Config: model.NewModelConfig(
			model.WithModelConfigToolChoice(true),
		),
	},
	{
		Model: "Ring-mini-2.0",
		Type:  mode.ChatCompletions,
		Owner: model.ModelOwnerAntGroup,
		Config: model.NewModelConfig(
			model.WithModelConfigToolChoice(true),
		),
	},
	{
		Model: "Ming-flash-omni-2.0",
		Type:  mode.ChatCompletions,
		Owner: model.ModelOwnerAntGroup,
		Config: model.NewModelConfig(
			model.WithModelConfigVision(true),
			model.WithModelConfigToolChoice(true),
		),
	},
}
