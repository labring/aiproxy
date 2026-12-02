package assetfeed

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
	registry.Register(model.ChannelTypeAssetFeed, &Adaptor{})
}

const baseURL = "https://api.assetfeed.com/api/v1/models"

func (a *Adaptor) DefaultBaseURL() string {
	return baseURL
}

func (a *Adaptor) SupportMode(mt *meta.Meta) bool {
	m := adaptor.ModeFromMeta(mt)

	return m == mode.Embeddings || m == mode.Rerank
}

func (a *Adaptor) Metadata() adaptor.Metadata {
	return adaptor.Metadata{
		Readme: "AssetFeed embeddings and rerank\n" +
			"Embeddings: assetfeed/assetfeed-embed-v1 (up to 64 inputs per request)\n" +
			"Rerank: assetfeed/assetfeed-rerank-v1 (up to 100 documents per request)\n" +
			"API keys: https://assetfeed.com/api-keys\n" +
			"Models: https://assetfeed.com/models",
		ConfigSchema: openai.ConfigSchema(),
	}
}
