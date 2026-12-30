package martllm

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
	registry.Register(model.ChannelTypeMartLLM, &Adaptor{})
}

const baseURL = "https://api.martllm.com/v1"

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
		Readme: "MartLLM OpenAI-compatible API\n" +
			"Supports chat completions and embeddings\n" +
			"Anthropic requests are converted to OpenAI-compatible requests\n" +
			"Model IDs are pinned as maker/model, e.g. z-ai/glm-5.3 (chat), " +
			"baai/bge-m3 (embeddings, 1024 dims, up to 2048 inputs per request)\n" +
			"Models: https://api.martllm.com/v1/models (embeddings: ?type=embedding)\n" +
			"API keys: https://martllm.com/signup?ref=agent:aiproxy&next=/dashboard/keys\n" +
			"Documentation: https://martllm.com/docs/quickstart",
		ConfigSchema: openai.ConfigSchema(),
	}
}
