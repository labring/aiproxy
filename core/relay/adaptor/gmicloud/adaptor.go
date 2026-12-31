package gmicloud

import (
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/adaptor/registry"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
)

type Adaptor struct {
	openai.Adaptor
}

func init() {
	registry.Register(model.ChannelTypeGMICloud, &Adaptor{})
}

const baseURL = "https://api.gmi-serving.com/v1"

func (a *Adaptor) DefaultBaseURL() string {
	return baseURL
}

func (a *Adaptor) SupportMode(mt *meta.Meta) bool {
	m := adaptor.ModeFromMeta(mt)

	return m == mode.ChatCompletions ||
		m == mode.Anthropic
}

func (a *Adaptor) Metadata() adaptor.Metadata {
	return adaptor.Metadata{
		Readme: "GMI Cloud OpenAI-compatible API\n" +
			"Supports chat completions\n" +
			"Anthropic requests are converted to OpenAI-compatible requests\n" +
			"Model IDs look like provider/model, e.g. deepseek-ai/DeepSeek-V4-Pro\n" +
			"API keys: https://docs.gmicloud.ai/cluster-engine/user-management/api-keys\n" +
			"Documentation: https://docs.gmicloud.ai/inference-engine/api-reference/llm-api-reference",
		ConfigSchema: openai.ConfigSchema(),
	}
}
