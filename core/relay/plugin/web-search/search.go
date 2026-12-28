package websearch

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/middleware"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptors"
	"github.com/labring/aiproxy/core/relay/controller"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/labring/aiproxy/core/relay/plugin"
	"github.com/labring/aiproxy/core/relay/plugin/noop"
	"github.com/labring/aiproxy/core/relay/plugin/patch"
	"github.com/labring/aiproxy/core/relay/utils"
	"github.com/labring/aiproxy/mcp-servers/hosted/web-search/engine"
	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
)

var _ plugin.Plugin = (*WebSearch)(nil)

type GetChannel func(modelName string) (*model.Channel, error)

// WebSearch implements web search functionality
type WebSearch struct {
	noop.Noop
	GetChannel  GetChannel
	configCache utils.PluginConfigCache[Config]
}

// NewWebSearchPlugin creates a new web search plugin
func NewWebSearchPlugin(getChannel GetChannel) plugin.Plugin {
	return &WebSearch{
		GetChannel: getChannel,
	}
}

//go:embed prompts/arxiv.md
var arxivSearchPrompts string

//go:embed prompts/internet.md
var internetSearchPrompts string

// Constants for metadata keys
const (
	searchCount  = "web-search-count"
	rewriteUsage = "web-search-rewrite-usage"
)

// Metadata helper functions
func setSearchCount(m *meta.Meta, count int) {
	m.Set(searchCount, count)
}

func getSearchCount(m *meta.Meta) int {
	return m.GetInt(searchCount)
}

func setRewriteUsage(m *meta.Meta, usage model.Usage) {
	m.Set(rewriteUsage, usage)
}

func getRewriteUsage(m *meta.Meta) *model.Usage {
	usage, ok := m.Get(rewriteUsage)
	if !ok {
		return nil
	}

	u, ok := usage.(model.Usage)
	if !ok {
		panic(fmt.Sprintf("rewrite usage type %T is not a model.Usage", usage))
	}

	return &u
}

func (p *WebSearch) getConfig(meta *meta.Meta) (Config, error) {
	return p.configCache.Load(meta, "web-search", Config{})
}

func lazyRemoveSearchOption(meta *meta.Meta) {
	patch.AddLazyPatch(meta, patch.PatchOperation{
		Op: patch.OpFunction,
		Function: func(root *ast.Node) (bool, error) {
			ok, err := root.Unset("web_search_options")
			if err != nil {
				return false, err
			}

			return ok, nil
		},
	})
}

func fallback(
	log *logrus.Entry,
	meta *meta.Meta,
	store adaptor.Store,
	req *http.Request,
	do adaptor.ConvertRequest,
	reason string,
) (adaptor.ConvertResult, error) {
	log.Debugf("web-search: fallback, reason: %s", reason)
	lazyRemoveSearchOption(meta)
	return do.ConvertRequest(meta, store, req)
}

// ConvertRequest intercepts and modifies requests to add web search capabilities
func (p *WebSearch) ConvertRequest(
	meta *meta.Meta,
	store adaptor.Store,
	req *http.Request,
	do adaptor.ConvertRequest,
) (adaptor.ConvertResult, error) {
	// Skip if not chat completions mode
	if meta.Mode != mode.ChatCompletions {
		return do.ConvertRequest(meta, store, req)
	}

	log := common.GetLoggerFromReq(req)

	// Load plugin configuration
	pluginConfig, err := p.getConfig(meta)
	if err != nil {
		log.Debugf("web-search: skipping, config load error: %v", err)
		return do.ConvertRequest(meta, store, req)
	}

	// Skip if plugin is disabled
	if !pluginConfig.Enable {
		return do.ConvertRequest(meta, store, req)
	}

	// Apply default configuration values if needed
	if err := p.validateAndApplyDefaults(&pluginConfig); err != nil {
		return fallback(log, meta, store, req, do, fmt.Sprintf("config validation failed: %v", err))
	}

	// Initialize search engines
	engines, arxivExists, err := p.initializeSearchEngines(pluginConfig.SearchFrom)
	if err != nil {
		return fallback(log, meta, store, req, do, fmt.Sprintf("init engines failed: %v", err))
	}

	if len(engines) == 0 {
		return fallback(log, meta, store, req, do, "no search engines configured")
	}

	// Read and parse request body. The AST serves both the checks below and
	// the rewrite of the searched message, so the body is parsed only once.
	body, err := common.GetRequestBodyReusable(req)
	if err != nil {
		return adaptor.ConvertResult{}, fmt.Errorf("failed to read request body: %w", err)
	}

	root, err := parseSearchBody(body)
	if err != nil {
		return fallback(log, meta, store, req, do, fmt.Sprintf("unmarshal failed: %v", err))
	}

	queryIndex, query, reason := searchTarget(&root, pluginConfig.ForceSearch)
	if reason != "" {
		return fallback(log, meta, store, req, do, reason)
	}

	// Prepare search rewrite prompt if configured
	searchRewritePrompt := p.prepareSearchRewritePrompt(
		pluginConfig.SearchRewrite,
		arxivExists,
		&root,
	)

	// Generate search contexts
	searchContexts, err := p.generateSearchContexts(
		meta,
		store,
		pluginConfig,
		query,
		searchRewritePrompt,
	)
	if err != nil {
		return fallback(
			log,
			meta,
			store,
			req,
			do,
			fmt.Sprintf("generate search contexts failed: %v", err),
		)
	}

	if len(searchContexts) == 0 {
		return fallback(log, meta, store, req, do, "no search contexts generated")
	}

	// Execute searches
	searchResult := p.executeSearches(log, context.Background(), engines, searchContexts)
	if searchResult.Count == 0 || len(searchResult.Results) == 0 {
		return fallback(log, meta, store, req, do, "no search results found")
	}

	setSearchCount(meta, searchResult.Count)

	// Rewrite only the queried message and drop web_search_options on the
	// original body: every other byte keeps the client's key order, so the
	// system prompt, tools and earlier messages stay identical across requests
	// for the upstream prompt cache.
	modifiedBody, err := rewriteSearchBody(
		&root,
		queryIndex,
		p.formatSearchResults(query, searchResult.Results, pluginConfig),
	)
	if err != nil {
		return fallback(log, meta, store, req, do, fmt.Sprintf("marshal failed: %v", err))
	}

	// Update the request
	common.SetRequestBody(req, modifiedBody)
	defer common.SetRequestBody(req, body)

	// Store references in context if needed
	if pluginConfig.NeedReference {
		meta.Set("references", searchResult.Results)
	}

	return do.ConvertRequest(meta, store, req)
}

// validateAndApplyDefaults validates configuration and applies default values
func (p *WebSearch) validateAndApplyDefaults(config *Config) error {
	// Set default max results
	if config.MaxResults == 0 {
		config.MaxResults = 10
	}

	// Configure reference settings
	if config.NeedReference {
		if config.ReferenceFormat != "" && !strings.Contains(config.ReferenceFormat, "%s") {
			return errors.New("invalid reference format")
		}
	}

	// Set default prompt template if not provided
	if config.PromptTemplate == "" {
		config.PromptTemplate = p.getDefaultPromptTemplate(config.NeedReference)
	}

	// Validate prompt template
	if !strings.Contains(config.PromptTemplate, "{search_results}") ||
		!strings.Contains(config.PromptTemplate, "{question}") {
		return errors.New("invalid prompt template")
	}

	return nil
}

// getDefaultPromptTemplate returns the appropriate default prompt template based on configuration
func (p *WebSearch) getDefaultPromptTemplate(needReference bool) string {
	if needReference {
		return `# 以下内容是基于用户发送的消息的搜索结果:
{search_results}
在我给你的搜索结果中，每个结果都是[webpage X begin]...[webpage X end]格式的，X代表每篇文章的数字索引。请在适当的情况下在句子末尾引用上下文。请按照引用编号[X]的格式在答案中对应部分引用上下文。如果一句话源自多个上下文，请列出所有相关的引用编号，例如[3][5]，切记不要将引用集中在最后返回引用编号，而是在答案对应部分列出。
在回答时，请注意以下几点：
- 今天是北京时间：{cur_date}。
- 并非搜索结果的所有内容都与用户的问题密切相关，你需要结合问题，对搜索结果进行甄别、筛选。
- 对于列举类的问题（如列举所有航班信息），尽量将答案控制在10个要点以内，并告诉用户可以查看搜索来源、获得完整信息。优先提供信息完整、最相关的列举项；如非必要，不要主动告诉用户搜索结果未提供的内容。
- 对于创作类的问题（如写论文），请务必在正文的段落中引用对应的参考编号，例如[3][5]，不能只在文章末尾引用。你需要解读并概括用户的题目要求，选择合适的格式，充分利用搜索结果并抽取重要信息，生成符合用户要求、极具思想深度、富有创造力与专业性的答案。你的创作篇幅需要尽可能延长，对于每一个要点的论述要推测用户的意图，给出尽可能多角度的回答要点，且务必信息量大、论述详尽。
- 如果回答很长，请尽量结构化、分段落总结。如果需要分点作答，尽量控制在5个点以内，并合并相关的内容。
- 对于客观类的问答，如果问题的答案非常简短，可以适当补充一到两句相关信息，以丰富内容。
- 你需要根据用户要求和回答内容选择合适、美观的回答格式，确保可读性强。
- 你的回答应该综合多个相关网页来回答，不能重复引用一个网页。
- 除非用户要求，否则你回答的语言需要和用户提问的语言保持一致。

# 用户消息为：
{question}`
	}

	return `# 以下内容是基于用户发送的消息的搜索结果:
{search_results}
在我给你的搜索结果中，每个结果都是[webpage begin]...[webpage end]格式的。
在回答时，请注意以下几点：
- 今天是北京时间：{cur_date}。
- 并非搜索结果的所有内容都与用户的问题密切相关，你需要结合问题，对搜索结果进行甄别、筛选。
- 对于列举类的问题（如列举所有航班信息），尽量将答案控制在10个要点以内。如非必要，不要主动告诉用户搜索结果未提供的内容。
- 对于创作类的问题（如写论文），你需要解读并概括用户的题目要求，选择合适的格式，充分利用搜索结果并抽取重要信息，生成符合用户要求、极具思想深度、富有创造力与专业性的答案。你的创作篇幅需要尽可能延长，对于每一个要点的论述要推测用户的意图，给出尽可能多角度的回答要点，且务必信息量大、论述详尽。
- 如果回答很长，请尽量结构化、分段落总结。如果需要分点作答，尽量控制在5个点以内，并合并相关的内容。
- 对于客观类的问答，如果问题的答案非常简短，可以适当补充一到两句相关信息，以丰富内容。
- 你需要根据用户要求和回答内容选择合适、美观的回答格式，确保可读性强。
- 你的回答应该综合多个相关网页来回答，但回答中不要给出网页的引用来源。
- 除非用户要求，否则你回答的语言需要和用户提问的语言保持一致。

# 用户消息为：
{question}`
}

// initializeSearchEngines creates search engine instances based on configuration
func (p *WebSearch) initializeSearchEngines(configs []EngineConfig) ([]engine.Engine, bool, error) {
	var (
		engines     []engine.Engine
		arxivExists bool
	)

	for _, e := range configs {
		switch e.Type {
		case "bing":
			var spec BingSpec
			if err := e.LoadSpec(&spec); err != nil {
				return nil, false, err
			}

			engines = append(engines, engine.NewBingEngine(spec.APIKey, spec.BaseURL))
		case "bingcn":
			engines = append(engines, engine.NewBingCNEngine())
		case "google":
			var spec GoogleSpec
			if err := e.LoadSpec(&spec); err != nil {
				return nil, false, err
			}

			engines = append(engines, engine.NewGoogleEngine(spec.APIKey, spec.CX, spec.BaseURL))
		case "arxiv":
			engines = append(engines, engine.NewArxivEngine())
			arxivExists = true
		case "searchxng":
			var spec SearchXNGSpec
			if err := e.LoadSpec(&spec); err != nil {
				return nil, false, err
			}

			engines = append(engines, engine.NewSearchXNGEngine(spec.BaseURL))
		default:
			return nil, false, fmt.Errorf("unsupported engine type: %s", e.Type)
		}
	}

	return engines, arxivExists, nil
}

// parseSearchBody validates the request body and parses it in a single scan.
// The validated search stops after the first JSON value and accepts anything
// behind it, so content other than JSON whitespace is rejected here, as a full
// decode would reject it.
func parseSearchBody(body []byte) (ast.Node, error) {
	root, err := sonic.GetWithOptions(body, ast.SearchOptions{ValidateJSON: true})
	if err != nil {
		return ast.Node{}, err
	}

	if root.TypeSafe() != ast.V_OBJECT {
		return ast.Node{}, errNotJSONObject
	}

	raw, err := root.Raw()
	if err != nil {
		return ast.Node{}, err
	}

	end := len(body)
	for end > 0 && isJSONSpace(body[end-1]) {
		end--
	}

	start := 0
	for start < end && isJSONSpace(body[start]) {
		start++
	}

	if start+len(raw) != end {
		return ast.Node{}, common.ErrInvalidJSONBody
	}

	return root, nil
}

var errNotJSONObject = errors.New("request body must be a JSON object")

func isJSONSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// searchTarget decides whether the request is searched and which message holds
// the query. reason is non-empty when the request must fall back instead.
func searchTarget(root *ast.Node, forceSearch bool) (queryIndex int, query, reason string) {
	options := root.Get("web_search_options")
	if !forceSearch && !isJSONObject(options) {
		return 0, "", "no web_search_options and forceSearch=false"
	}

	if enable := options.Get("enable"); isJSONBool(enable) {
		if enabled, _ := enable.Bool(); !enabled {
			return 0, "", "web_search_options.enable=false"
		}
	}

	messages := root.Get("messages")
	if !isJSONArray(messages) {
		return 0, "", "no messages in request"
	}

	// A raw node reports its length only once its members are loaded, and
	// indexing it unloaded rescans the array from the start on every step.
	if err := messages.LoadAll(); err != nil {
		return 0, "", "no messages in request"
	}

	if n, err := messages.Len(); err != nil || n == 0 {
		return 0, "", "no messages in request"
	}

	queryIndex, query = extractUserQuery(messages)
	if query == "" {
		return queryIndex, "", "empty user query"
	}

	return queryIndex, query, ""
}

func isJSONObject(node *ast.Node) bool {
	return node != nil && node.TypeSafe() == ast.V_OBJECT
}

func isJSONArray(node *ast.Node) bool {
	return node != nil && node.TypeSafe() == ast.V_ARRAY
}

func isJSONBool(node *ast.Node) bool {
	if node == nil {
		return false
	}

	switch node.TypeSafe() {
	case ast.V_TRUE, ast.V_FALSE:
		return true
	default:
		return false
	}
}

// extractUserQuery finds the last user message in the conversation
func extractUserQuery(messages *ast.Node) (int, string) {
	n, err := messages.Len()
	if err != nil {
		return -1, ""
	}

	for i := n - 1; i >= 0; i-- {
		msg := messages.Index(i)
		if !isJSONObject(msg) {
			continue
		}

		if role := msg.Get("role"); role.TypeSafe() == ast.V_STRING {
			if r, err := role.String(); err != nil || r != "user" {
				continue
			}
		} else {
			continue
		}

		content := msg.Get("content")
		if content.TypeSafe() != ast.V_STRING {
			return i, ""
		}

		c, _ := content.String()

		return i, c
	}

	return -1, ""
}

// prepareSearchRewritePrompt prepares the prompt for search query rewriting
func (p *WebSearch) prepareSearchRewritePrompt(
	searchRewrite SearchRewrite,
	arxivExists bool,
	root *ast.Node,
) string {
	if !searchRewrite.Enable {
		return ""
	}

	// Select appropriate prompt template
	var searchRewritePromptTemplate string
	if arxivExists {
		searchRewritePromptTemplate = arxivSearchPrompts
	} else {
		searchRewritePromptTemplate = internetSearchPrompts
	}

	// Adjust max count based on search context size if specified
	maxCount := searchRewrite.MaxCount
	if size := root.Get("web_search_options").Get("search_context_size"); size.TypeSafe() ==
		ast.V_STRING {
		if searchContextSize, err := size.String(); err == nil {
			switch searchContextSize {
			case "low":
				maxCount = 1
			case "medium":
				maxCount = 3
			case "high":
				maxCount = 5
			}
		}
	}

	// Replace placeholder with actual max count
	return strings.ReplaceAll(searchRewritePromptTemplate, "{max_count}", strconv.Itoa(maxCount))
}

// generateSearchContexts creates search contexts based on the user query
func (p *WebSearch) generateSearchContexts(
	m *meta.Meta,
	store adaptor.Store,
	config Config,
	query, searchRewritePrompt string,
) ([]engine.SearchQuery, error) {
	if searchRewritePrompt == "" {
		return []engine.SearchQuery{{
			Queries:  []string{query},
			Language: config.DefaultLanguage,
		}}, nil
	}

	// Prepare request for query rewriting
	rewriteBody, err := sonic.Marshal(map[string]any{
		"stream":     false,
		"max_tokens": 4096,
		"model":      config.SearchRewrite.ModelName,
		"messages": []map[string]any{
			{
				"role":    "user",
				"content": strings.ReplaceAll(searchRewritePrompt, "{question}", query),
			},
		},
	})
	if err != nil {
		return nil, err
	}

	// Set up test context for rewrite request
	w := httptest.NewRecorder()
	newc, _ := gin.CreateTestContext(w)
	newc.Request = &http.Request{
		URL:    &url.URL{},
		Body:   io.NopCloser(bytes.NewReader(rewriteBody)),
		Header: make(http.Header),
	}
	middleware.SetRequestID(newc, "web-search-rewrite")

	// Set up metadata for rewrite request
	modelName := config.SearchRewrite.ModelName
	if modelName == "" {
		modelName = m.OriginModel
	}

	newMeta := meta.NewMeta(
		nil,
		mode.ChatCompletions,
		modelName,
		model.ModelConfig{
			Model: modelName,
			Type:  mode.ChatCompletions,
		},
		meta.WithRequestID("web-search-rewrite"),
	)

	// Set appropriate channel
	if config.SearchRewrite.ModelName == "" {
		newMeta.CopyChannelFromMeta(m)
	} else {
		channel, err := p.GetChannel(config.SearchRewrite.ModelName)
		if err != nil {
			return nil, err
		}

		newMeta.SetChannel(channel)
	}

	// Get adaptor and handle request
	adaptor, ok := adaptors.GetAdaptor(newMeta.Channel.Type)
	if !ok {
		return nil, errors.New("adaptor not found")
	}

	result := controller.Handle(adaptor, newc, newMeta, store)
	if result.Error != nil {
		return nil, result.Error
	}

	setRewriteUsage(m, result.Usage)

	// Extract content from response
	contentNode, err := common.GetJSONNodeNoCopy(w.Body.Bytes(), "choices", 0, "message", "content")
	if err != nil {
		return nil, err
	}

	content, err := contentNode.String()
	if err != nil || content == "" {
		return nil, err
	}

	if strings.Contains(content, "none") {
		return nil, nil
	}

	// Parse search queries from LLM response
	return p.parseSearchContexts(config.DefaultLanguage, content), nil
}

// parseSearchContexts extracts search queries from LLM response
func (p *WebSearch) parseSearchContexts(defaultLanguage, content string) []engine.SearchQuery {
	var searchContexts []engine.SearchQuery
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}

		engineType := strings.TrimSpace(parts[0])
		queryStr := strings.TrimSpace(parts[1])

		var ctx engine.SearchQuery

		ctx.Language = defaultLanguage

		switch engineType {
		case "internet":
			ctx.Queries = []string{queryStr}
		default:
			// Arxiv category
			ctx.ArxivCategory = engineType

			ctx.Queries = strings.Split(queryStr, ",")
			for i := range ctx.Queries {
				ctx.Queries[i] = strings.TrimSpace(ctx.Queries[i])
			}
		}

		if len(ctx.Queries) > 0 {
			searchContexts = append(searchContexts, ctx)
			if ctx.ArxivCategory != "" {
				// Conduct inquiries in all areas to increase recall.
				backupCtx := ctx
				backupCtx.ArxivCategory = ""
				searchContexts = append(searchContexts, backupCtx)
			}
		}
	}

	return searchContexts
}

// Search result structure
type searchResult struct {
	Results []engine.SearchResult
	Count   int
}

// executeSearches performs searches using all configured engines
func (p *WebSearch) executeSearches(
	log *logrus.Entry,
	ctx context.Context,
	engines []engine.Engine,
	searchContexts []engine.SearchQuery,
) *searchResult {
	var (
		allResults []engine.SearchResult
		mu         sync.Mutex
	)

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var g errgroup.Group

	for _, eng := range engines {
		for _, searchCtx := range searchContexts {
			g.Go(func() error {
				results, err := eng.Search(ctx, engine.SearchQuery{
					Queries:       searchCtx.Queries,
					MaxResults:    10,
					Language:      searchCtx.Language,
					ArxivCategory: searchCtx.ArxivCategory,
				})
				if err != nil {
					log.Errorf("web-search: search error with engine %T: %v", eng, err)
					// Return nil to allow other searches to continue
					return nil
				}

				mu.Lock()

				allResults = append(allResults, results...)

				mu.Unlock()

				return nil
			})
		}
	}

	_ = g.Wait()

	seen := make(map[string]bool)

	var uniqueResults []engine.SearchResult
	for _, result := range allResults {
		if !seen[result.Link] {
			seen[result.Link] = true
			uniqueResults = append(uniqueResults, result)
		}
	}

	return &searchResult{
		Results: uniqueResults,
		Count:   len(engines) * len(searchContexts),
	}
}

// formatSearchResults formats search results for the prompt
func (p *WebSearch) formatSearchResults(
	query string,
	searchResults []engine.SearchResult,
	config Config,
) string {
	var formattedResults []string

	for i, result := range searchResults {
		if config.NeedReference {
			formattedResults = append(formattedResults,
				fmt.Sprintf("[webpage %d begin]\n%s\n[webpage %d end]", i+1, result.Content, i+1))
		} else {
			formattedResults = append(formattedResults,
				fmt.Sprintf("[webpage begin]\n%s\n[webpage end]", result.Content))
		}
	}

	// Fill template
	curDate := time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006年1月2日")
	searchResultsStr := strings.Join(formattedResults, "\n")

	prompt := strings.Replace(config.PromptTemplate, "{search_results}", searchResultsStr, 1)
	prompt = strings.Replace(prompt, "{question}", query, 1)

	return strings.Replace(prompt, "{cur_date}", curDate, 1)
}

// rewriteSearchBody replaces the content of messages[queryIndex] with the
// search prompt and removes web_search_options on the parsed body, so the rest
// of it is emitted exactly as the client ordered it.
func rewriteSearchBody(root *ast.Node, queryIndex int, prompt string) ([]byte, error) {
	message := root.Get("messages").Index(queryIndex)
	if message == nil || message.TypeSafe() != ast.V_OBJECT {
		return nil, fmt.Errorf("message %d is not an object", queryIndex)
	}

	if _, err := message.Set("content", ast.NewString(prompt)); err != nil {
		return nil, err
	}

	_, _ = root.Unset("web_search_options")

	return sonic.Marshal(root)
}

// Custom response writer to handle metadata and references
type responseWriter struct {
	gin.ResponseWriter
	refWritten          bool
	referenceFormat     string
	references          []engine.SearchResult
	referencesLocation  string
	webSearchCount      int
	rewriteUsage        *model.Usage
	rewriteUsageWritten bool
	rewriteUsageField   string
	isStream            bool
}

// Write overrides the standard Write method to inject metadata
func (rw *responseWriter) Write(b []byte) (int, error) {
	if rw.isStream || utils.IsStreamResponseWithHeader(rw.Header()) {
		rw.isStream = true
	}

	node, err := common.GetJSONNodeNoCopy(b)
	if err != nil || !node.Valid() {
		return rw.ResponseWriter.Write(b)
	}

	// Process the response node
	rw.processRewriteUsage(&node)
	rw.processWebSearchCount(&node)
	rw.processReferences(&node)

	// Marshal the modified node
	nb, err := sonic.Marshal(&node)
	if err != nil {
		return rw.ResponseWriter.Write(b)
	}

	if !rw.isStream {
		if rw.ResponseWriter.Header().Get("Content-Length") != "" {
			rw.ResponseWriter.Header().Set("Content-Length", strconv.Itoa(len(nb)))
		}
	}

	return rw.ResponseWriter.Write(nb)
}

// processRewriteUsage adds rewrite usage information to the response
func (rw *responseWriter) processRewriteUsage(node *ast.Node) {
	if rw.rewriteUsage != nil && !rw.rewriteUsageWritten {
		field := rw.rewriteUsageField
		if field == "" {
			field = "rewrite_usage"
		}

		_, _ = node.SetAny(field, rw.rewriteUsage)
		rw.rewriteUsageWritten = true
	}
}

// processWebSearchCount adds or increments web search count in usage statistics
func (rw *responseWriter) processWebSearchCount(node *ast.Node) {
	if rw.webSearchCount <= 0 {
		return
	}

	usageNode := node.Get("usage")
	if usageNode == nil || !usageNode.Valid() {
		return
	}

	// Check if web_search_count already exists
	existingCount := usageNode.Get("web_search_count")
	if existingCount != nil && existingCount.Valid() {
		// If exists, add to the existing value
		currentCount, _ := existingCount.Int64()
		_, _ = usageNode.Set(
			"web_search_count",
			ast.NewNumber(strconv.FormatInt(currentCount+int64(rw.webSearchCount), 10)),
		)
	} else {
		// If not exists, set the value
		_, _ = usageNode.Set(
			"web_search_count",
			ast.NewNumber(strconv.FormatInt(int64(rw.webSearchCount), 10)),
		)
	}
}

func buildReferenceContent(searchResults []engine.SearchResult) string {
	formattedReferences := make([]string, len(searchResults))
	for i, result := range searchResults {
		formattedReferences[i] = fmt.Sprintf("[%d] [%s](%s)", i+1, result.Title, result.Link)
	}

	return strings.Join(formattedReferences, "\n\n")
}

// processReferences adds reference information to the content
func (rw *responseWriter) processReferences(node *ast.Node) {
	if rw.refWritten || len(rw.references) == 0 {
		return
	}

	rw.refWritten = true

	if rw.referencesLocation == "" || rw.referencesLocation == "content" {
		var contentNode *ast.Node
		if rw.isStream {
			contentNode = node.GetByPath("choices", 0, "delta", "content")
		} else {
			contentNode = node.GetByPath("choices", 0, "message", "content")
		}

		if contentNode != nil && contentNode.Valid() {
			content, err := contentNode.String()
			if err == nil {
				format := rw.referenceFormat
				if format == "" {
					format = "**References:**\n%s"
				}

				ref := fmt.Sprintf(format, buildReferenceContent(rw.references))
				refContent := fmt.Sprintf("%s\n\n%s", ref, content)
				*contentNode = ast.NewString(refContent)
			}
		}
	} else {
		var outterLocation *ast.Node
		if rw.isStream {
			outterLocation = node.GetByPath("choices", 0, "delta")
		} else {
			outterLocation = node.GetByPath("choices", 0, "message")
		}

		if outterLocation != nil && outterLocation.Valid() {
			_, _ = outterLocation.SetAny(rw.referencesLocation, rw.references)
		}
	}
}

// WriteString implements the WriteString method for the custom response writer
func (rw *responseWriter) WriteString(s string) (int, error) {
	return rw.Write(conv.StringToBytes(s))
}

// DoResponse handles response modification for references
func (p *WebSearch) DoResponse(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
	do adaptor.DoResponse,
) (adaptor.DoResponseResult, adaptor.Error) {
	if meta.Mode != mode.ChatCompletions {
		return do.DoResponse(meta, store, c, resp)
	}

	var references []engine.SearchResult

	referencesI, ok := meta.Get("references")
	if ok {
		references, ok = referencesI.([]engine.SearchResult)
		if !ok {
			panic(fmt.Sprintf("references type %T is not a []engine.SearchResult", referencesI))
		}
	}

	count := getSearchCount(meta)

	var rewriteUsage *model.Usage

	rewriteUsageField := ""
	pluginConfig, _ := p.getConfig(meta)

	if pluginConfig.SearchRewrite.AddRewriteUsage {
		rewriteUsage = getRewriteUsage(meta)
		rewriteUsageField = pluginConfig.SearchRewrite.RewriteUsageField
	}

	// Check if we need to wrap the response writer
	if len(references) > 0 || rewriteUsage != nil || count > 0 {
		rw := &responseWriter{
			ResponseWriter:      c.Writer,
			webSearchCount:      count,
			rewriteUsageWritten: false,
			rewriteUsage:        rewriteUsage,
			rewriteUsageField:   rewriteUsageField,
			references:          references,
			referencesLocation:  pluginConfig.ReferenceLocation,
			referenceFormat:     pluginConfig.ReferenceFormat,
		}

		c.Writer = rw
		defer func() {
			c.Writer = rw.ResponseWriter
		}()
	}

	return p.doResponseWithCount(meta, store, c, resp, do, count)
}

// doResponseWithCount adds search count to usage statistics
func (p *WebSearch) doResponseWithCount(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
	do adaptor.DoResponse,
	count int,
) (adaptor.DoResponseResult, adaptor.Error) {
	result, err := do.DoResponse(meta, store, c, resp)
	if err != nil {
		return adaptor.DoResponseResult{}, err
	}

	result.Usage.WebSearchCount += model.ZeroNullInt64(int64(count))

	return result, nil
}
