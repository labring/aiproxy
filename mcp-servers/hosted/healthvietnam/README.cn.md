# Health Vietnam MCP 服务器

> 免鉴权只读 Streamable HTTP MCP 端点：`https://healthvietnam.com/mcp`
> 开源仓库：<https://github.com/healthvietnam/healthvietnam.com>

Health Vietnam (`v1.2.0`) 通过 Streamable HTTP 提供 **12 个只读 MCP 工具**（`readOnlyHint: true`），无需 API Key：

- **循证医学检索与知识图谱**：支持中文、英语、越南语等 8 种语言检索健康指南、疾病专题、健康测评方法学（覆盖 `28` 个专科的 `52` 套测评）。
- **60 个无状态计算工具**：包含临床评分与换算（BMI/TDEE 采用 WHO 亚太阈值、eGFR、肌酐清除率、HbA1c 换算、儿科与产科计算等）及 2026 越南薪资/个税/社保计算器。
- **越南医疗机构名录**：检索全越 `134,700+` 家医疗机构及 `5,900+` 家医保（BHYT）定点机构。

> [!NOTE]
> 仅作医学参考与科普使用，不提供临床诊断，亦不存储用户隐私（Zero-PHI）。接入时请携带常规 `User-Agent` 请求头（模板已默认配置 `aiproxy-mcp/1.0`）。
