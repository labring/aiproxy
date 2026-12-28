package model

import (
	"bytes"

	"github.com/bytedance/sonic"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/model"
)

type ClaudeOpenAIRequest struct {
	ToolChoice          any                    `json:"tool_choice,omitempty"`
	Stop                any                    `json:"stop,omitempty"`
	Temperature         *float64               `json:"temperature,omitempty"`
	TopP                *float64               `json:"top_p,omitempty"`
	ReasoningEffort     *string                `json:"reasoning_effort,omitempty"`
	Model               string                 `json:"model,omitempty"`
	Messages            []*ClaudeOpenaiMessage `json:"messages,omitempty"`
	Tools               []*ClaudeOpenaiTool    `json:"tools,omitempty"`
	Seed                float64                `json:"seed,omitempty"`
	MaxTokens           int                    `json:"max_tokens,omitempty"`
	MaxCompletionTokens int                    `json:"max_completion_tokens,omitempty"`
	TopK                int                    `json:"top_k,omitempty"`
	Stream              bool                   `json:"stream,omitempty"`
	ParallelToolCalls   *bool                  `json:"parallel_tool_calls,omitempty"`
}

// OutputTokenLimit returns the requested output token cap. OpenAI-format clients
// may send either max_tokens (legacy) or max_completion_tokens (newer models);
// the former takes precedence when both are set, matching the Responses
// conversion. Zero means unset.
func (r ClaudeOpenAIRequest) OutputTokenLimit() int {
	if r.MaxTokens > 0 {
		return r.MaxTokens
	}

	if r.MaxCompletionTokens > 0 {
		return r.MaxCompletionTokens
	}

	return 0
}

type ClaudeOpenaiMessage struct {
	Message
	CacheControl *ClaudeCacheControl `json:"cache_control,omitempty"`
}

type ClaudeOpenaiTool struct {
	Tool
	Name            string              `json:"name,omitempty"`
	DisplayWidthPx  int                 `json:"display_width_px,omitempty"`
	DisplayHeightPx int                 `json:"display_height_px,omitempty"`
	DisplayNumber   int                 `json:"display_number,omitempty"`
	CacheControl    *ClaudeCacheControl `json:"cache_control,omitempty"`

	// https://docs.anthropic.com/en/docs/agents-and-tools/tool-use/web-search-tool#tool-definition
	MaxUses        int                 `json:"max_uses,omitempty"`
	AllowedDomains []string            `json:"allowed_domains,omitempty"`
	BlockedDomains []string            `json:"blocked_domains,omitempty"`
	UserLocation   *ClaudeUserLocation `json:"user_location,omitempty"`
}

// https://docs.anthropic.com/claude/reference/messages_post

type ClaudeMetadata struct {
	UserID string `json:"user_id"`
}

type ClaudeImageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`
}

type ClaudeContent struct {
	Type         string              `json:"type"`
	Text         string              `json:"text,omitempty"`
	Thinking     string              `json:"thinking,omitempty"`
	Source       *ClaudeImageSource  `json:"source,omitempty"`
	ID           string              `json:"id,omitempty"`
	Name         string              `json:"name,omitempty"`
	Input        any                 `json:"input,omitempty"`
	Content      any                 `json:"content,omitempty"`
	ToolUseID    string              `json:"tool_use_id,omitempty"`
	CacheControl *ClaudeCacheControl `json:"cache_control,omitempty"`
	Signature    string              `json:"signature,omitempty"`
}

var claudeContentJSON = sonic.Config{UseNumber: true}.Froze()

// UnmarshalJSON preserves large integer precision in tool_use input payloads.
func (c *ClaudeContent) UnmarshalJSON(data []byte) error {
	type content ClaudeContent

	return claudeContentJSON.Unmarshal(data, (*content)(c))
}

// MarshalJSON retains required empty text/thinking fields in stream block starts.
// Tool inputs and result contents are Go maps, so their keys are sorted to keep
// identical requests byte-identical for the upstream prompt cache.
func (c ClaudeContent) MarshalJSON() ([]byte, error) {
	type content ClaudeContent

	switch c.Type {
	case ClaudeContentTypeText:
		return common.SortedRequestJSON.Marshal(struct {
			content
			Text string `json:"text"`
		}{content: content(c), Text: c.Text})
	case ClaudeContentTypeThinking:
		return common.SortedRequestJSON.Marshal(struct {
			content
			Thinking string `json:"thinking"`
		}{content: content(c), Thinking: c.Thinking})
	default:
		return common.SortedRequestJSON.Marshal(content(c))
	}
}

// ClaudeSystemPrompt normalizes string and content-block system prompts to blocks.
type ClaudeSystemPrompt []ClaudeContent

// UnmarshalJSON accepts both Anthropic system formats while preserving block metadata.
func (s *ClaudeSystemPrompt) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '"' {
		return sonic.Unmarshal(data, (*[]ClaudeContent)(s))
	}

	var text string
	if err := sonic.Unmarshal(data, &text); err != nil {
		return err
	}

	// Empty prompts should not produce an invalid empty text block upstream.
	*s = nil
	if text != "" {
		*s = ClaudeSystemPrompt{{Type: ClaudeContentTypeText, Text: text}}
	}

	return nil
}

type ClaudeAnyContentMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

// UnmarshalJSON preserves large integer precision in untyped content blocks.
func (m *ClaudeAnyContentMessage) UnmarshalJSON(data []byte) error {
	type message ClaudeAnyContentMessage

	return claudeContentJSON.Unmarshal(data, (*message)(m))
}

type ClaudeMessage struct {
	Role    string          `json:"role"`
	Content []ClaudeContent `json:"content"`
}

type ClaudeTool struct {
	InputSchema     *ClaudeInputSchema  `json:"input_schema,omitempty"`
	Name            string              `json:"name"`
	Description     string              `json:"description,omitempty"`
	Type            string              `json:"type,omitempty"`
	DisplayWidthPx  int                 `json:"display_width_px,omitempty"`
	DisplayHeightPx int                 `json:"display_height_px,omitempty"`
	DisplayNumber   int                 `json:"display_number,omitempty"`
	CacheControl    *ClaudeCacheControl `json:"cache_control,omitempty"`

	// https://docs.anthropic.com/en/docs/agents-and-tools/tool-use/web-search-tool#tool-definition
	MaxUses        int                 `json:"max_uses,omitempty"`
	AllowedDomains []string            `json:"allowed_domains,omitempty"`
	BlockedDomains []string            `json:"blocked_domains,omitempty"`
	UserLocation   *ClaudeUserLocation `json:"user_location,omitempty"`
}

type ClaudeUserLocation struct {
	Type     string `json:"type,omitempty"`
	City     string `json:"city,omitempty"`
	Region   string `json:"region,omitempty"`
	Country  string `json:"country,omitempty"`
	Timezone string `json:"timezone,omitempty"`
}

type ClaudeCacheControl struct {
	Type string `json:"type"`
	// "5m" | "1h"
	TTL string `json:"ttl,omitempty"`
}

func (cc *ClaudeCacheControl) ResetTTL() *ClaudeCacheControl {
	if cc == nil {
		return nil
	}

	cc.TTL = ""

	return cc
}

type ClaudeInputSchema struct {
	Properties any    `json:"properties,omitempty"`
	Required   any    `json:"required,omitempty"`
	Type       string `json:"type"`
}

type ClaudeThinkingType = string

const (
	ClaudeThinkingTypeEnabled  ClaudeThinkingType = "enabled"
	ClaudeThinkingTypeAdaptive ClaudeThinkingType = "adaptive"
	ClaudeThinkingTypeDisabled ClaudeThinkingType = "disabled"
)

type ClaudeThinking struct {
	Type ClaudeThinkingType `json:"type"`
	// when type is "disabled", this field must be 0
	BudgetTokens int `json:"budget_tokens,omitempty"`
}

type ClaudeOutputConfig struct {
	Effort *string             `json:"effort,omitempty"`
	Format *ClaudeOutputFormat `json:"format,omitempty"`
}

const ClaudeOutputFormatTypeJSONSchema = "json_schema"

// ClaudeOutputFormat is the structured output format of a Claude request
type ClaudeOutputFormat struct {
	Type   string         `json:"type"`
	Schema map[string]any `json:"schema,omitempty"`
}

type ClaudeRequest struct {
	ToolChoice    any                 `json:"tool_choice,omitempty"`
	Temperature   *float64            `json:"temperature,omitempty"`
	TopP          *float64            `json:"top_p,omitempty"`
	Model         string              `json:"model,omitempty"`
	System        ClaudeSystemPrompt  `json:"system,omitempty"`
	Messages      []ClaudeMessage     `json:"messages"`
	StopSequences []string            `json:"stop_sequences,omitempty"`
	Tools         []ClaudeTool        `json:"tools,omitempty"`
	MaxTokens     int                 `json:"max_tokens,omitempty"`
	TopK          int                 `json:"top_k,omitempty"`
	Stream        bool                `json:"stream,omitempty"`
	Thinking      *ClaudeThinking     `json:"thinking,omitempty"`
	OutputConfig  *ClaudeOutputConfig `json:"output_config,omitempty"`
}

type ClaudeAnyContentRequest struct {
	ToolChoice          any                       `json:"tool_choice,omitempty"`
	Temperature         *float64                  `json:"temperature,omitempty"`
	TopP                *float64                  `json:"top_p,omitempty"`
	Model               string                    `json:"model,omitempty"`
	System              ClaudeSystemPrompt        `json:"system,omitempty"`
	Messages            []ClaudeAnyContentMessage `json:"messages"`
	StopSequences       []string                  `json:"stop_sequences,omitempty"`
	Tools               []ClaudeTool              `json:"tools,omitempty"`
	MaxTokens           int                       `json:"max_tokens,omitempty"`
	MaxCompletionTokens int                       `json:"max_completion_tokens,omitempty"`
	TopK                int                       `json:"top_k,omitempty"`
	Stream              bool                      `json:"stream,omitempty"`
	Thinking            *ClaudeThinking           `json:"thinking,omitempty"`
	OutputConfig        *ClaudeOutputConfig       `json:"output_config,omitempty"`
}

type ClaudeUsage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`

	CacheCreationInputTokens int64                `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64                `json:"cache_read_input_tokens"`
	CacheCreation            *ClaudeCacheCreation `json:"cache_creation,omitempty"`
	ServerToolUse            *ClaudeServerToolUse `json:"server_tool_use,omitempty"`
}

// ClaudeStreamUsage carries partial, cumulative counters from a message_delta.
type ClaudeStreamUsage struct {
	InputTokens              *int64               `json:"input_tokens,omitempty"`
	OutputTokens             *int64               `json:"output_tokens,omitempty"`
	CacheCreationInputTokens *int64               `json:"cache_creation_input_tokens,omitempty"`
	CacheReadInputTokens     *int64               `json:"cache_read_input_tokens,omitempty"`
	CacheCreation            *ClaudeCacheCreation `json:"cache_creation,omitempty"`
	ServerToolUse            *ClaudeServerToolUse `json:"server_tool_use,omitempty"`
}

// ApplyStreamUsage updates only the counters present in the event, including explicit zeros.
func (u *ClaudeUsage) ApplyStreamUsage(delta *ClaudeStreamUsage) {
	if delta.InputTokens != nil {
		u.InputTokens = *delta.InputTokens
	}

	if delta.OutputTokens != nil {
		u.OutputTokens = *delta.OutputTokens
	}

	if delta.CacheCreationInputTokens != nil {
		u.CacheCreationInputTokens = *delta.CacheCreationInputTokens
	}

	if delta.CacheReadInputTokens != nil {
		u.CacheReadInputTokens = *delta.CacheReadInputTokens
	}

	if delta.CacheCreation != nil {
		u.CacheCreation = delta.CacheCreation
	}

	if delta.ServerToolUse != nil {
		u.ServerToolUse = delta.ServerToolUse
	}
}

// ToStreamUsage serializes a complete usage snapshot as a message_delta.
func (u ClaudeUsage) ToStreamUsage() *ClaudeStreamUsage {
	return &ClaudeStreamUsage{
		InputTokens:              &u.InputTokens,
		OutputTokens:             &u.OutputTokens,
		CacheCreationInputTokens: &u.CacheCreationInputTokens,
		CacheReadInputTokens:     &u.CacheReadInputTokens,
		CacheCreation:            u.CacheCreation,
		ServerToolUse:            u.ServerToolUse,
	}
}

type ClaudeServerToolUse struct {
	// https://docs.anthropic.com/en/docs/agents-and-tools/tool-use/web-search-tool
	WebSearchRequests int64 `json:"web_search_requests,omitempty"`
	// https://docs.anthropic.com/en/docs/agents-and-tools/tool-use/code-execution-tool
	ExecutionTimeSeconds float64 `json:"execution_time_seconds,omitempty"`
}

func (u *ClaudeUsage) ToOpenAIUsage() ChatUsage {
	usage := ChatUsage{
		PromptTokens:     u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens,
		CompletionTokens: u.OutputTokens,
		PromptTokensDetails: &PromptTokensDetails{
			CachedTokens:        u.CacheReadInputTokens,
			CacheCreationTokens: u.CacheCreationInputTokens,
		},
	}

	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	if u.ServerToolUse != nil {
		usage.WebSearchCount = u.ServerToolUse.WebSearchRequests
	}

	return usage
}

// ToResponseUsage converts ClaudeUsage to ResponseUsage (OpenAI Responses API format)
func (u *ClaudeUsage) ToResponseUsage() ResponseUsage {
	usage := ResponseUsage{
		InputTokens:  u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens,
		OutputTokens: u.OutputTokens,
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens

	if u.CacheReadInputTokens > 0 {
		usage.InputTokensDetails = &ResponseUsageDetails{
			CachedTokens: u.CacheReadInputTokens,
		}
	}

	return usage
}

// ToGeminiUsage converts ClaudeUsage to GeminiUsageMetadata (Google Gemini format)
func (u *ClaudeUsage) ToGeminiUsage() GeminiUsageMetadata {
	totalInput := u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
	usage := GeminiUsageMetadata{
		PromptTokenCount:     totalInput,
		CandidatesTokenCount: u.OutputTokens,
		TotalTokenCount:      totalInput + u.OutputTokens,
	}

	if u.CacheReadInputTokens > 0 {
		usage.CachedContentTokenCount = u.CacheReadInputTokens
	}

	return usage
}

func (u *ClaudeUsage) FromModelUsage(usage model.Usage) {
	u.OutputTokens = int64(usage.OutputTokens)
	u.CacheCreationInputTokens = int64(usage.CacheCreationTokens)
	u.CacheReadInputTokens = int64(usage.CachedTokens)
	u.InputTokens = uncachedInputTokens(
		int64(usage.InputTokens),
		u.CacheReadInputTokens,
		u.CacheCreationInputTokens,
	)

	if usage.WebSearchCount > 0 {
		u.ServerToolUse = &ClaudeServerToolUse{
			WebSearchRequests: int64(usage.WebSearchCount),
		}
	}
}

func ClaudeFromModelUsage(usage model.Usage) ClaudeUsage {
	u := ClaudeUsage{}
	u.FromModelUsage(usage)
	return u
}

// https://docs.anthropic.com/en/docs/build-with-claude/prompt-caching#1-hour-cache-duration-beta
type ClaudeCacheCreation struct {
	Ephemeral5mInputTokens int64 `json:"ephemeral_5m_input_tokens,omitempty"`
	Ephemeral1hInputTokens int64 `json:"ephemeral_1h_input_tokens,omitempty"`
}

type ClaudeResponse struct {
	StopReason   string          `json:"stop_reason,omitempty"`
	StopSequence *string         `json:"stop_sequence,omitempty"`
	ID           string          `json:"id"`
	Type         string          `json:"type"`
	Role         string          `json:"role"`
	Model        string          `json:"model"`
	Content      []ClaudeContent `json:"content"`
	Usage        ClaudeUsage     `json:"usage"`
}

type ClaudeDelta struct {
	StopReason   *string `json:"stop_reason,omitempty"`
	StopSequence *string `json:"stop_sequence,omitempty"`
	Type         string  `json:"type,omitempty"`
	Thinking     string  `json:"thinking,omitempty"`
	Signature    string  `json:"signature,omitempty"`
	Text         string  `json:"text,omitempty"`
	PartialJSON  string  `json:"partial_json,omitempty"`
}

type ClaudeStreamResponse struct {
	Message      *ClaudeResponse    `json:"message,omitempty"`
	ContentBlock *ClaudeContent     `json:"content_block,omitempty"`
	Delta        *ClaudeDelta       `json:"delta,omitempty"`
	Usage        *ClaudeStreamUsage `json:"usage,omitempty"`
	Type         string             `json:"type"`
	Index        int                `json:"index"`
}

// Claude StopReason constants
const (
	ClaudeStopReasonEndTurn      = "end_turn"
	ClaudeStopReasonMaxTokens    = "max_tokens"
	ClaudeStopReasonToolUse      = "tool_use"
	ClaudeStopReasonStopSequence = "stop_sequence"
	ClaudeStopReasonPauseTurn    = "pause_turn"
	ClaudeStopReasonRefusal      = "refusal"
	ClaudeStopReasonContextLimit = "model_context_window_exceeded"
)

// Claude Type constants
const (
	ClaudeTypeMessage = "message"
)

// Claude Content Type constants
const (
	ClaudeContentTypeText       = "text"
	ClaudeContentTypeThinking   = "thinking"
	ClaudeContentTypeToolUse    = "tool_use"
	ClaudeContentTypeToolResult = "tool_result"
	ClaudeContentTypeImage      = "image"
)

// Claude Stream Event Type constants
const (
	ClaudeStreamTypeMessageStart      = "message_start"
	ClaudeStreamTypeMessageDelta      = "message_delta"
	ClaudeStreamTypeMessageStop       = "message_stop"
	ClaudeStreamTypeContentBlockStart = "content_block_start"
	ClaudeStreamTypeContentBlockDelta = "content_block_delta"
	ClaudeStreamTypeContentBlockStop  = "content_block_stop"
	ClaudeStreamTypePing              = "ping"
)

// Claude Delta Type constants
const (
	ClaudeDeltaTypeTextDelta      = "text_delta"
	ClaudeDeltaTypeThinkingDelta  = "thinking_delta"
	ClaudeDeltaTypeInputJSONDelta = "input_json_delta"
)

// Claude Image Source Type constants
const (
	ClaudeImageSourceTypeBase64 = "base64"
	ClaudeImageSourceTypeURL    = "url"
)
