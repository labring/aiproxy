package trustedrouter

import (
	"net/http"

	"github.com/gin-gonic/gin"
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

const (
	baseURL = "https://api.trustedrouter.com/v1"
	// appTitle is a fixed app name, it carries no user or tenant data.
	appTitle = "AI Proxy"
)

func (a *Adaptor) DefaultBaseURL() string {
	return baseURL
}

func (a *Adaptor) SupportMode(mt *meta.Meta) bool {
	m := adaptor.ModeFromMeta(mt)

	return m == mode.ChatCompletions ||
		m == mode.Embeddings ||
		m == mode.Anthropic
}

func (a *Adaptor) SetupRequestHeader(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	req *http.Request,
) error {
	if err := a.Adaptor.SetupRequestHeader(meta, store, c, req); err != nil {
		return err
	}

	req.Header.Set("X-Title", appTitle)

	return nil
}

func (a *Adaptor) Metadata() adaptor.Metadata {
	return adaptor.Metadata{
		Readme: "TrustedRouter OpenAI-compatible API\n" +
			"Supports chat completions and embeddings\n" +
			"Anthropic requests are converted to OpenAI-compatible requests\n" +
			"Model IDs are vendor/model, e.g. deepseek/deepseek-v4-flash (chat), " +
			"qwen/qwen3-embedding-8b (embeddings)\n" +
			"Models: https://api.trustedrouter.com/v1/models\n" +
			"API keys: https://trustedrouter.com/console/api-keys?utm_source=ai-proxy\n" +
			"Documentation: https://trustedrouter.com/docs?utm_source=ai-proxy",
		ConfigSchema: openai.ConfigSchema(),
	}
}
