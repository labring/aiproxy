package healthvietnam

import (
	"github.com/labring/aiproxy/core/model"
	mcpservers "github.com/labring/aiproxy/mcp-servers"
)

const (
	defaultURL       = "https://healthvietnam.com/mcp"
	defaultUserAgent = "aiproxy-mcp/1.0"
)

var configTemplates = mcpservers.ProxyConfigTemplates{
	"url": {
		ConfigTemplate: mcpservers.ConfigTemplate{
			Name:        "URL",
			Required:    mcpservers.ConfigRequiredTypeInitOptional,
			Example:     defaultURL,
			Default:     defaultURL,
			Description: "The Streamable HTTP URL of the Health Vietnam MCP server",
		},
		Type: model.ParamTypeURL,
	},
	"User-Agent": {
		ConfigTemplate: mcpservers.ConfigTemplate{
			Name:        "User-Agent",
			Required:    mcpservers.ConfigRequiredTypeInitOptional,
			Example:     defaultUserAgent,
			Default:     defaultUserAgent,
			Description: "Custom User-Agent header sent when proxying Streamable HTTP requests",
		},
		Type: model.ParamTypeHeader,
	},
}
