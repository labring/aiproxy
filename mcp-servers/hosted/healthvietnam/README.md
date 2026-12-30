# Health Vietnam MCP Server

> Zero-auth, read-only Streamable HTTP MCP endpoint: `https://healthvietnam.com/mcp`
> Repository: <https://github.com/healthvietnam/healthvietnam.com>

Health Vietnam (`v1.2.0`) exposes **12 read-only MCP tools** (`readOnlyHint: true`) over Streamable HTTP with no API key required:

- **Evidence-based medical search & knowledge graph**: Search articles, medical hubs, topic taxonomies, and evidence-backed health quiz methodologies (`52` quizzes across `28` specialties) in `vi`, `en`, `zh`, `lo`, `km`, `my`, `th`, and `id`.
- **60 stateless calculators**: Clinical tools (BMI/TDEE with WHO Asia-Pacific cutoffs, eGFR, creatinine clearance, HbA1c-to-eAG, pediatric dosing, obstetric tools) plus 2026 Vietnam salary/PIT/BHXH calculators — `60/60` callable via MCP and REST.
- **Vietnam medical & BHYT directory**: Search `134,700+` healthcare providers and `5,900+` BHYT-covered facilities by province, specialty, and facility type.

> [!NOTE]
> Educational and informational reference only — do not submit personally identifiable information (PII) or protected health information (PHI). Always set a standard/descriptive `User-Agent` header (defaulted to `aiproxy-mcp/1.0` in this template).
