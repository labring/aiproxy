package healthvietnam

import (
	_ "embed"

	"github.com/labring/aiproxy/core/model"
	mcpservers "github.com/labring/aiproxy/mcp-servers"
)

//go:embed README.md
var readme string

//go:embed README.cn.md
var readmeCN string

// need import in mcpregister/hosted.go
func init() {
	mcpservers.Register(
		mcpservers.NewMcp(
			"health-vietnam",
			"Health Vietnam",
			model.PublicMCPTypeProxyStreamable,
			mcpservers.WithNameCN("Health Vietnam 越南健康百科与临床工具"),
			mcpservers.WithProxyConfigTemplates(configTemplates),
			mcpservers.WithTags(
				[]string{"health", "medical", "calculators", "multilingual", "vietnam"},
			),
			mcpservers.WithGitHubURL(
				"https://github.com/healthvietnam/healthvietnam.com",
			),
			mcpservers.WithDescription(
				"Zero-auth, read-only Streamable HTTP MCP server providing 12 tools across evidence-based medical guides, 60 stateless clinical & salary calculators, 52 health quiz methodologies, and 134,700+ Vietnam medical & BHYT facilities in 8 Southeast Asian languages (educational reference only; non-PHI).",
			),
			mcpservers.WithDescriptionCN(
				"免鉴权、只读 Streamable HTTP MCP 服务器，提供 12 个工具，涵盖循证健康百科、60 个无状态临床与薪酬计算器、52 套健康测评方法学及 134,700+ 越南医疗与医保机构名录，支持 8 种语言（仅供参考，严禁传输个人健康敏感信息）。",
			),
			mcpservers.WithReadme(readme),
			mcpservers.WithReadmeCN(readmeCN),
		),
	)
}
