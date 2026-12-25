package trustedrouter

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
	registry.Register(model.ChannelTypeTrustedRouter, &Adaptor{})
}

const baseURL = "https://api.trustedrouter.com/v1"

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
		Readme: "TrustedRouter OpenAI-compatible API\n" +
			"Supports chat completions and embeddings\n" +
			"Anthropic requests are converted to OpenAI-compatible requests\n" +
			"Model IDs are vendor/model, e.g. deepseek/deepseek-v4-flash (chat), " +
			"qwen/qwen3-embedding-8b (embeddings)\n" +
			"Models: https://api.trustedrouter.com/v1/models\n" +
			"API keys: https://trustedrouter.com/console/api-keys\n" +
			"Documentation: https://trustedrouter.com/docs",
		ConfigSchema: openai.ConfigSchema(),
	}
}
