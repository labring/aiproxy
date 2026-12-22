package hopscotch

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
	registry.Register(model.ChannelTypeHopscotch, &Adaptor{})
}

const baseURL = "https://api.hopscotchlabs.ai/v1"

func (a *Adaptor) DefaultBaseURL() string {
	return baseURL
}

func (a *Adaptor) SupportMode(mt *meta.Meta) bool {
	m := adaptor.ModeFromMeta(mt)

	return m == mode.ChatCompletions ||
		m == mode.Embeddings ||
		m == mode.Anthropic
}

func (a *Adaptor) Metadata() adaptor.Metadata {
	return adaptor.Metadata{
		Readme: "Hopscotch OpenAI-compatible API\n" +
			"Supports chat completions and embeddings\n" +
			"Anthropic requests are converted to OpenAI-compatible requests\n" +
			"Model IDs are pinned as provider/model, e.g. z-ai/glm-5.3 (chat), " +
			"cohere/embed-english-v3.0 (embeddings, 1024 dims, up to 96 inputs per request), " +
			"deepinfra/bge-m3 (embeddings, 1024 dims)\n" +
			"API keys: https://platform.hopscotchlabs.ai/keys\n" +
			"Documentation: https://docs.hopscotchlabs.ai/integrations/overview",
		ConfigSchema: openai.ConfigSchema(),
	}
}
