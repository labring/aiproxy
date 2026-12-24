package utils

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/bytedance/sonic/ast"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

var (
	claudeFamilyAfterVersionPattern = regexp.MustCompile(
		`^claude-(\d+)(?:-(\d+))?-(opus|sonnet|haiku)(?:-|$)`,
	)
	claudeFamilyBeforeVersionPattern = regexp.MustCompile(
		`^claude-(opus|sonnet|haiku)-(\d+)(?:-(\d+))?(?:-|$)`,
	)
)

func ParseOpenAIReasoning(req *relaymodel.GeneralOpenAIRequest) relaymodel.NormalizedReasoning {
	if req == nil {
		return relaymodel.NormalizedReasoning{}
	}

	if req.ReasoningEffort != nil {
		effort := relaymodel.NormalizeReasoningEffort(*req.ReasoningEffort)
		if effort != "" {
			return reasoningFromEffort(effort)
		}
	}

	return relaymodel.NormalizedReasoning{}
}

func ParseClaudeOpenAIReasoning(
	req *relaymodel.ClaudeOpenAIRequest,
) relaymodel.NormalizedReasoning {
	if req == nil || req.ReasoningEffort == nil {
		return relaymodel.NormalizedReasoning{}
	}

	effort := relaymodel.NormalizeReasoningEffort(*req.ReasoningEffort)
	if effort == "" {
		return relaymodel.NormalizedReasoning{}
	}

	return reasoningFromEffort(effort)
}

func ParseResponsesReasoning(
	req *relaymodel.CreateResponseRequest,
) relaymodel.NormalizedReasoning {
	if req == nil || req.Reasoning == nil || req.Reasoning.Effort == nil {
		return relaymodel.NormalizedReasoning{}
	}

	effort := relaymodel.NormalizeReasoningEffort(*req.Reasoning.Effort)
	if effort == "" {
		return relaymodel.NormalizedReasoning{}
	}

	return reasoningFromEffort(effort)
}

func ParseGeminiReasoning(
	config *relaymodel.GeminiThinkingConfig,
) relaymodel.NormalizedReasoning {
	if config == nil {
		return relaymodel.NormalizedReasoning{}
	}

	if config.ThinkingLevel != "" {
		effort := relaymodel.NormalizeReasoningEffort(config.ThinkingLevel)
		if effort != "" {
			return reasoningFromEffort(effort)
		}
	}

	if config.ThinkingBudget != nil {
		if *config.ThinkingBudget <= 0 {
			return relaymodel.NormalizedReasoning{
				Specified: true,
				Disabled:  true,
				Effort:    relaymodel.ReasoningEffortNone,
			}
		}

		budget := *config.ThinkingBudget

		return relaymodel.NormalizedReasoning{
			Specified:    true,
			Effort:       BudgetToEffort(budget),
			BudgetTokens: &budget,
		}
	}

	if config.IncludeThoughts {
		return relaymodel.NormalizedReasoning{
			Specified: true,
			Effort:    relaymodel.ReasoningEffortMedium,
		}
	}

	return relaymodel.NormalizedReasoning{
		Specified: true,
		Disabled:  true,
		Effort:    relaymodel.ReasoningEffortNone,
	}
}

func ParseClaudeReasoning(
	thinking *relaymodel.ClaudeThinking,
	outputConfig *relaymodel.ClaudeOutputConfig,
) relaymodel.NormalizedReasoning {
	if thinking == nil {
		if outputConfig != nil && outputConfig.Effort != nil {
			effort := relaymodel.NormalizeReasoningEffort(*outputConfig.Effort)
			if effort != "" {
				return reasoningFromEffort(effort)
			}
		}

		return relaymodel.NormalizedReasoning{}
	}

	switch thinking.Type {
	case relaymodel.ClaudeThinkingTypeDisabled:
		return relaymodel.NormalizedReasoning{
			Specified: true,
			Disabled:  true,
			Effort:    relaymodel.ReasoningEffortNone,
		}
	case relaymodel.ClaudeThinkingTypeEnabled, relaymodel.ClaudeThinkingTypeAdaptive:
		reasoning := relaymodel.NormalizedReasoning{
			Specified: true,
		}
		if outputConfig != nil && outputConfig.Effort != nil {
			effort := relaymodel.NormalizeReasoningEffort(*outputConfig.Effort)
			if effort != "" {
				reasoning.Effort = effort
			}
		}

		if thinking.BudgetTokens > 0 {
			budget := thinking.BudgetTokens

			reasoning.BudgetTokens = &budget
			if reasoning.Effort == "" {
				reasoning.Effort = BudgetToEffort(budget)
			}
		}

		if reasoning.Effort == "" {
			reasoning.Effort = relaymodel.ReasoningEffortMedium
		}

		return reasoning
	default:
		return relaymodel.NormalizedReasoning{}
	}
}

func ParseOpenAIReasoningFromNode(
	node *ast.Node,
) (relaymodel.NormalizedReasoning, error) {
	if node == nil {
		return relaymodel.NormalizedReasoning{}, nil
	}

	if reasoningEffortNode := node.Get("reasoning_effort"); reasoningEffortNode.Exists() {
		reasoningEffort, err := reasoningEffortNode.String()
		if err == nil {
			effort := relaymodel.NormalizeReasoningEffort(reasoningEffort)
			if effort != "" {
				return reasoningFromEffort(effort), nil
			}
		}
	}

	return relaymodel.NormalizedReasoning{}, nil
}

func ApplyReasoningToOpenAIRequest(
	req *relaymodel.GeneralOpenAIRequest,
	reasoning relaymodel.NormalizedReasoning,
) {
	if req == nil || !reasoning.Specified {
		return
	}

	effort := ReasoningToOpenAIEffort(reasoning)
	if effort == "" {
		return
	}

	effortString := effort
	req.ReasoningEffort = &effortString
	req.Thinking = nil
}

func ApplyReasoningToResponsesRequest(
	req *relaymodel.CreateResponseRequest,
	reasoning relaymodel.NormalizedReasoning,
) {
	if req == nil || !reasoning.Specified {
		return
	}

	effort := ReasoningToOpenAIEffort(reasoning)
	if effort == "" {
		return
	}

	effortString := effort
	req.Reasoning = &relaymodel.ResponseReasoning{
		Effort: &effortString,
	}
}

func ApplyReasoningToGeminiConfig(
	originModel string,
	actualModel string,
	config *relaymodel.GeminiChatGenerationConfig,
	reasoning relaymodel.NormalizedReasoning,
) {
	if config == nil || !reasoning.Specified {
		return
	}

	modelName := resolveGeminiModelName(originModel, actualModel)

	if GeminiUsesThinkingLevel(modelName) {
		if config.ThinkingConfig == nil {
			config.ThinkingConfig = &relaymodel.GeminiThinkingConfig{}
		}

		if reasoning.Disabled ||
			ReasoningToOpenAIEffort(reasoning) == relaymodel.ReasoningEffortNone {
			if GeminiSupportsDisableThinking(modelName) {
				zero := 0
				config.ThinkingConfig.ThinkingBudget = &zero
				config.ThinkingConfig.IncludeThoughts = false
				config.ThinkingConfig.ThinkingLevel = ""

				return
			}

			config.ThinkingConfig.ThinkingBudget = nil
			config.ThinkingConfig.IncludeThoughts = false
			config.ThinkingConfig.ThinkingLevel = GeminiMinimumThinkingLevel(modelName)

			return
		}

		config.ThinkingConfig.ThinkingBudget = nil
		config.ThinkingConfig.IncludeThoughts = false
		config.ThinkingConfig.ThinkingLevel = GeminiThinkingLevelForModel(modelName, reasoning)

		return
	}

	if config.ThinkingConfig == nil {
		config.ThinkingConfig = &relaymodel.GeminiThinkingConfig{}
	}

	minBudget, maxBudget, disableSupported, hasBudgetRange := GeminiThinkingBudgetRange(modelName)
	if reasoning.Disabled || ReasoningToOpenAIEffort(reasoning) == relaymodel.ReasoningEffortNone {
		config.ThinkingConfig.IncludeThoughts = false

		budget := 0
		if hasBudgetRange && !disableSupported {
			budget = minBudget
		}

		config.ThinkingConfig.ThinkingBudget = &budget
		config.ThinkingConfig.ThinkingLevel = ""

		return
	}

	budget := ReasoningToBudget(reasoning)
	if hasBudgetRange {
		if budget < minBudget {
			budget = minBudget
		}

		if maxBudget > 0 && budget > maxBudget {
			budget = maxBudget
		}
	}

	config.ThinkingConfig.IncludeThoughts = true
	if budget <= 0 {
		zero := 0
		config.ThinkingConfig.IncludeThoughts = false
		config.ThinkingConfig.ThinkingBudget = &zero
		config.ThinkingConfig.ThinkingLevel = ""

		return
	}

	config.ThinkingConfig.ThinkingBudget = &budget
	config.ThinkingConfig.ThinkingLevel = ""
}

func ApplyReasoningToClaudeRequest(
	modelName string,
	maxTokens *int,
	thinking **relaymodel.ClaudeThinking,
	outputConfig **relaymodel.ClaudeOutputConfig,
	reasoning relaymodel.NormalizedReasoning,
) {
	ClaudeCapabilitiesFor(modelName).ApplyReasoning(maxTokens, thinking, outputConfig, reasoning)
}

func (caps ClaudeCapabilities) ApplyReasoning(
	maxTokens *int,
	thinking **relaymodel.ClaudeThinking,
	outputConfig **relaymodel.ClaudeOutputConfig,
	reasoning relaymodel.NormalizedReasoning,
) {
	if thinking == nil || outputConfig == nil || !reasoning.Specified {
		return
	}

	if reasoning.Disabled || ReasoningToOpenAIEffort(reasoning) == relaymodel.ReasoningEffortNone {
		*outputConfig = nil
		*thinking = nil

		if !caps.AdaptiveOnly && !caps.mythosPreview {
			*thinking = &relaymodel.ClaudeThinking{Type: relaymodel.ClaudeThinkingTypeDisabled}
		}

		return
	}

	if caps.Adaptive {
		effortString := ClaudeOutputEffort(reasoning)
		*thinking = &relaymodel.ClaudeThinking{
			Type: relaymodel.ClaudeThinkingTypeAdaptive,
		}
		*outputConfig = &relaymodel.ClaudeOutputConfig{
			Effort: &effortString,
		}

		return
	}

	budget := ReasoningToBudget(reasoning)
	budget = ClampClaudeThinkingBudget(maxTokens, budget)
	*thinking = &relaymodel.ClaudeThinking{
		Type:         relaymodel.ClaudeThinkingTypeEnabled,
		BudgetTokens: budget,
	}
	*outputConfig = nil
}

func ApplyReasoningToAliNode(
	originModel string,
	actualModel string,
	node *ast.Node,
	reasoning relaymodel.NormalizedReasoning,
) (modified bool, err error) {
	if node == nil || !reasoning.Specified {
		return false, nil
	}

	// Everything below the guard rewrites the request.
	modelName := resolveAliModelName(originModel, actualModel)

	_, _ = node.Unset("reasoning_effort")
	_, _ = node.Unset("thinking")

	if reasoning.Disabled || ReasoningToOpenAIEffort(reasoning) == relaymodel.ReasoningEffortNone {
		if _, err := node.Set("enable_thinking", ast.NewBool(false)); err != nil {
			return false, err
		}

		_, _ = node.Unset("thinking_budget")

		return true, nil
	}

	if _, err := node.Set("enable_thinking", ast.NewBool(true)); err != nil {
		return false, err
	}

	if !AliSupportsThinkingBudget(modelName) {
		_, _ = node.Unset("thinking_budget")
		return true, nil
	}

	budget := ReasoningToBudget(reasoning)
	if budget <= 0 {
		_, _ = node.Unset("thinking_budget")
		return true, nil
	}

	if _, err := node.Set("thinking_budget", ast.NewNumber(strconv.Itoa(budget))); err != nil {
		return false, err
	}

	return true, nil
}

func ApplyReasoningToAliRequest(
	originModel string,
	actualModel string,
	req *relaymodel.GeneralOpenAIRequest,
	reasoning relaymodel.NormalizedReasoning,
) {
	if req == nil || !reasoning.Specified {
		return
	}

	modelName := resolveAliModelName(originModel, actualModel)

	req.ReasoningEffort = nil
	req.Thinking = nil
	req.ThinkingBudget = nil

	if reasoning.Disabled || ReasoningToOpenAIEffort(reasoning) == relaymodel.ReasoningEffortNone {
		enableThinking := false
		req.EnableThinking = &enableThinking
		return
	}

	enableThinking := true
	req.EnableThinking = &enableThinking

	if !AliSupportsThinkingBudget(modelName) {
		return
	}

	budget := ReasoningToBudget(reasoning)
	if budget <= 0 {
		return
	}

	req.ThinkingBudget = &budget
}

func ApplyReasoningToZhipuNode(
	node *ast.Node,
	reasoning relaymodel.NormalizedReasoning,
) (modified bool, err error) {
	return applyReasoningToThinkingNode(node, reasoning)
}

func ApplyReasoningToZhipuRequest(
	req *relaymodel.GeneralOpenAIRequest,
	reasoning relaymodel.NormalizedReasoning,
) {
	applyReasoningToThinkingRequest(req, reasoning)
}

func ApplyReasoningToDeepSeekNode(
	node *ast.Node,
	reasoning relaymodel.NormalizedReasoning,
) (modified bool, err error) {
	return applyReasoningToThinkingNode(node, reasoning)
}

func ApplyReasoningToDeepSeekRequest(
	req *relaymodel.GeneralOpenAIRequest,
	reasoning relaymodel.NormalizedReasoning,
) {
	applyReasoningToThinkingRequest(req, reasoning)
}

func ApplyReasoningToDoubaoNode(
	node *ast.Node,
	reasoning relaymodel.NormalizedReasoning,
) (modified bool, err error) {
	if node == nil || !reasoning.Specified {
		return false, nil
	}

	effort := doubaoReasoningEffort(reasoning)
	if effort == "" {
		return false, nil
	}

	thinkingType := relaymodel.ClaudeThinkingTypeEnabled
	if reasoning.Disabled || effort == "minimal" {
		thinkingType = relaymodel.ClaudeThinkingTypeDisabled
	}

	_, _ = node.Unset("thinking")

	if _, err := node.SetAny(
		"thinking",
		relaymodel.ClaudeThinking{Type: thinkingType},
	); err != nil {
		return false, err
	}

	if _, err := node.Set("reasoning_effort", ast.NewString(effort)); err != nil {
		return false, err
	}

	return true, nil
}

func ApplyReasoningToDoubaoRequest(
	req *relaymodel.GeneralOpenAIRequest,
	reasoning relaymodel.NormalizedReasoning,
) {
	if req == nil || !reasoning.Specified {
		return
	}

	effort := doubaoReasoningEffort(reasoning)
	if effort == "" {
		return
	}

	thinkingType := relaymodel.ClaudeThinkingTypeEnabled
	if reasoning.Disabled || effort == "minimal" {
		thinkingType = relaymodel.ClaudeThinkingTypeDisabled
	}

	req.Thinking = &relaymodel.GeneralThinking{Type: thinkingType}
	req.ReasoningEffort = &effort
}

func doubaoReasoningEffort(reasoning relaymodel.NormalizedReasoning) string {
	effort := ReasoningToOpenAIEffort(reasoning)
	switch effort {
	case relaymodel.ReasoningEffortNone, relaymodel.ReasoningEffortMinimal:
		return "minimal"
	case relaymodel.ReasoningEffortLow:
		return "low"
	case relaymodel.ReasoningEffortMedium:
		return "medium"
	case relaymodel.ReasoningEffortHigh, relaymodel.ReasoningEffortXHigh:
		return "high"
	default:
		return ""
	}
}

func applyReasoningToThinkingNode(
	node *ast.Node,
	reasoning relaymodel.NormalizedReasoning,
) (modified bool, err error) {
	if node == nil || !reasoning.Specified {
		return false, nil
	}

	_, _ = node.Unset("reasoning_effort")

	thinkingType := relaymodel.ClaudeThinkingTypeEnabled
	if reasoning.Disabled || ReasoningToOpenAIEffort(reasoning) == relaymodel.ReasoningEffortNone {
		thinkingType = relaymodel.ClaudeThinkingTypeDisabled
	}

	if _, err := node.SetAny(
		"thinking",
		relaymodel.ClaudeThinking{Type: thinkingType},
	); err != nil {
		return false, err
	}

	return true, nil
}

func applyReasoningToThinkingRequest(
	req *relaymodel.GeneralOpenAIRequest,
	reasoning relaymodel.NormalizedReasoning,
) {
	if req == nil || !reasoning.Specified {
		return
	}

	req.ReasoningEffort = nil

	thinkingType := relaymodel.ClaudeThinkingTypeEnabled
	if reasoning.Disabled || ReasoningToOpenAIEffort(reasoning) == relaymodel.ReasoningEffortNone {
		thinkingType = relaymodel.ClaudeThinkingTypeDisabled
	}

	req.Thinking = &relaymodel.ClaudeThinking{Type: thinkingType}
}

func ReasoningToOpenAIEffort(
	reasoning relaymodel.NormalizedReasoning,
) relaymodel.ReasoningEffort {
	if reasoning.Disabled {
		return relaymodel.ReasoningEffortNone
	}

	if reasoning.Effort != "" {
		return reasoning.Effort
	}

	if reasoning.BudgetTokens != nil {
		return BudgetToEffort(*reasoning.BudgetTokens)
	}

	if reasoning.Specified {
		return relaymodel.ReasoningEffortMedium
	}

	return ""
}

func ClaudeOutputEffort(reasoning relaymodel.NormalizedReasoning) string {
	switch ReasoningToOpenAIEffort(reasoning) {
	case relaymodel.ReasoningEffortXHigh:
		return "max"
	case relaymodel.ReasoningEffortNone, relaymodel.ReasoningEffortMinimal:
		return "low"
	case relaymodel.ReasoningEffortLow:
		return "low"
	case relaymodel.ReasoningEffortHigh:
		return "high"
	default:
		return "medium"
	}
}

func BudgetToEffort(budget int) relaymodel.ReasoningEffort {
	switch {
	case budget <= 0:
		return relaymodel.ReasoningEffortNone
	case budget <= 1024:
		return relaymodel.ReasoningEffortMinimal
	case budget <= 4096:
		return relaymodel.ReasoningEffortLow
	case budget <= 12288:
		return relaymodel.ReasoningEffortMedium
	case budget <= 24576:
		return relaymodel.ReasoningEffortHigh
	default:
		return relaymodel.ReasoningEffortXHigh
	}
}

func ReasoningToBudget(reasoning relaymodel.NormalizedReasoning) int {
	if reasoning.BudgetTokens != nil && *reasoning.BudgetTokens > 0 {
		return *reasoning.BudgetTokens
	}

	switch ReasoningToOpenAIEffort(reasoning) {
	case relaymodel.ReasoningEffortNone:
		return 0
	case relaymodel.ReasoningEffortMinimal:
		return 1024
	case relaymodel.ReasoningEffortLow:
		return 2048
	case relaymodel.ReasoningEffortHigh:
		return 16384
	case relaymodel.ReasoningEffortXHigh:
		return 32768
	default:
		return 8192
	}
}

func GeminiUsesThinkingLevel(modelName string) bool {
	modelName = strings.ToLower(modelName)

	return strings.Contains(modelName, "gemini-3") ||
		strings.Contains(modelName, "gemini-4") ||
		strings.Contains(modelName, "gemini-5") ||
		strings.Contains(modelName, "gemini-helium")
}

func GeminiSupportsDisableThinking(modelName string) bool {
	modelName = strings.ToLower(modelName)
	return strings.Contains(modelName, "2.5-flash") ||
		strings.Contains(modelName, "2.5-flash-lite")
}

func GeminiThinkingBudgetRange(
	modelName string,
) (minBudget, maxBudget int, disableSupported, ok bool) {
	modelName = strings.ToLower(modelName)

	switch {
	case strings.Contains(modelName, "2.5-pro"):
		return 128, 32768, false, true
	case strings.Contains(modelName, "2.5-flash-lite"):
		return 512, 24576, true, true
	case strings.Contains(modelName, "2.5-flash"):
		return 1, 24576, true, true
	default:
		return 0, 0, false, false
	}
}

func GeminiMinimumThinkingLevel(modelName string) string {
	modelName = strings.ToLower(modelName)
	if strings.Contains(modelName, "pro") {
		return "low"
	}

	return "minimal"
}

func GeminiThinkingLevelForModel(
	modelName string,
	reasoning relaymodel.NormalizedReasoning,
) string {
	effort := ReasoningToOpenAIEffort(reasoning)
	modelName = strings.ToLower(modelName)

	if strings.Contains(modelName, "gemini-helium") && effort != "" &&
		effort != relaymodel.ReasoningEffortNone {
		return effort
	}

	if strings.Contains(modelName, "pro") {
		switch effort {
		case relaymodel.ReasoningEffortHigh, relaymodel.ReasoningEffortXHigh:
			return "high"
		default:
			return "low"
		}
	}

	switch effort {
	case relaymodel.ReasoningEffortNone:
		return "minimal"
	case relaymodel.ReasoningEffortLow:
		return "low"
	case relaymodel.ReasoningEffortMedium:
		return "medium"
	case relaymodel.ReasoningEffortHigh, relaymodel.ReasoningEffortXHigh:
		return "high"
	default:
		return "minimal"
	}
}

func ParseClaudeFamilyVersion(model string) (family string, major, minor int, ok bool) {
	model = strings.ToLower(strings.TrimSpace(model))
	// Bedrock prefixes may include a region. Vertex revisions follow '@'.
	if _, id, found := strings.Cut(model, "anthropic."); found {
		model = id
	}

	model, _, _ = strings.Cut(model, "@")

	var majorText, minorText string

	if m := claudeFamilyBeforeVersionPattern.FindStringSubmatch(model); m != nil {
		family, majorText, minorText = m[1], m[2], m[3]
	} else if m := claudeFamilyAfterVersionPattern.FindStringSubmatch(model); m != nil {
		majorText, minorText, family = m[1], m[2], m[3]
	} else {
		return "", 0, 0, false
	}

	major, err := strconv.Atoi(majorText)
	if err != nil {
		return "", 0, 0, false
	}

	// In IDs such as claude-opus-4-20250514 the date follows the major directly.
	if minorText != "" && len(minorText) != 8 {
		minor, err = strconv.Atoi(minorText)
		if err != nil {
			return "", 0, 0, false
		}
	}

	return family, major, minor, true
}

type ClaudeCapabilities struct {
	DefaultMaxTokens         int
	Adaptive                 bool
	AdaptiveOnly             bool
	SupportsForcedToolChoice bool
	mythosPreview            bool
}

func ClaudeCapabilitiesFor(model string) ClaudeCapabilities {
	caps := ClaudeCapabilities{DefaultMaxTokens: 4096, SupportsForcedToolChoice: true}

	family, major, minor, ok := ParseClaudeFamilyVersion(model)
	if !ok {
		model = strings.ToLower(model)

		// Every Claude family since 4.6 uses adaptive thinking, so IDs of
		// families this parser does not know keep it. Other models served
		// through the Anthropic API expect the budget-based format.
		caps.Adaptive = strings.Contains(model, "claude") ||
			strings.Contains(model, "mythos")
		caps.mythosPreview = strings.Contains(model, "mythos-preview")

		return caps
	}

	caps.Adaptive = major > 4 || (major == 4 && minor >= 6)

	switch family {
	case "opus":
		caps.AdaptiveOnly = (major == 4 && minor >= 7) || (major == 5 && minor >= 5) || major > 5
	case "sonnet":
		caps.AdaptiveOnly = (major == 5 && minor >= 6) || major > 5
	}

	// Forced tool use is a separate restriction from adaptive-only thinking.
	switch {
	case major == 5 && minor == 6 && (family == "opus" || family == "sonnet"):
		caps.SupportsForcedToolChoice = false
		caps.DefaultMaxTokens = 64000
	case major == 4 && minor == 1:
		caps.DefaultMaxTokens = 204800
	case major == 4 && (family == "sonnet" || (family == "opus" && minor == 5)):
		caps.DefaultMaxTokens = 64000
	case major == 4 && family == "opus":
		caps.DefaultMaxTokens = 32768
	case major == 3 && minor == 7:
		caps.DefaultMaxTokens = 131072
	}

	return caps
}

func ClaudeUsesAdaptiveThinking(modelName string) bool {
	return ClaudeCapabilitiesFor(modelName).Adaptive
}

func AliSupportsThinkingBudget(modelName string) bool {
	modelName = strings.ToLower(modelName)

	return strings.HasPrefix(modelName, "qwen3-") ||
		strings.HasPrefix(modelName, "qwq-") ||
		strings.Contains(modelName, "glm") ||
		strings.Contains(modelName, "kimi")
}

func reasoningFromEffort(
	effort relaymodel.ReasoningEffort,
) relaymodel.NormalizedReasoning {
	return relaymodel.NormalizedReasoning{
		Specified: true,
		Disabled:  effort == relaymodel.ReasoningEffortNone,
		Effort:    effort,
	}
}

func PreferredModelName(originModel, actualModel string) string {
	if originModel != "" {
		return originModel
	}
	return actualModel
}

func FirstMatchingModelName(
	match func(string) bool,
	modelNames ...string,
) string {
	if match == nil {
		if len(modelNames) == 0 {
			return ""
		}

		for _, modelName := range modelNames {
			if modelName != "" {
				return modelName
			}
		}

		return ""
	}

	seen := map[string]struct{}{}
	for _, modelName := range modelNames {
		if modelName == "" {
			continue
		}

		if _, ok := seen[modelName]; ok {
			continue
		}

		seen[modelName] = struct{}{}
		if match(modelName) {
			return modelName
		}
	}

	return ""
}

func ClampClaudeThinkingBudget(maxTokens *int, budget int) int {
	if budget <= 0 {
		budget = 1024
	}

	if budget < 1024 {
		budget = 1024
	}

	if maxTokens == nil {
		return budget
	}

	requiredMaxTokens := max(budget+1, 2048)

	if *maxTokens < requiredMaxTokens {
		*maxTokens = requiredMaxTokens
	}

	if budget >= *maxTokens {
		return *maxTokens - 1
	}

	return budget
}

func ClampReasoningBudget(maxTokens *int, budget int) int {
	if maxTokens == nil || *maxTokens <= 0 || budget <= 0 {
		return budget
	}

	if budget < *maxTokens {
		return budget
	}

	if *maxTokens <= 1 {
		return 0
	}

	return *maxTokens - 1
}

func resolveGeminiModelName(originModel, actualModel string) string {
	if modelName := FirstMatchingModelName(func(modelName string) bool {
		return strings.Contains(strings.ToLower(modelName), "gemini")
	}, originModel, actualModel); modelName != "" {
		return modelName
	}

	return PreferredModelName(originModel, actualModel)
}

func resolveAliModelName(originModel, actualModel string) string {
	if modelName := FirstMatchingModelName(func(modelName string) bool {
		modelName = strings.ToLower(modelName)

		return strings.HasPrefix(modelName, "qwen") ||
			strings.HasPrefix(modelName, "qwq-") ||
			strings.Contains(modelName, "glm") ||
			strings.Contains(modelName, "kimi")
	}, originModel, actualModel); modelName != "" {
		return modelName
	}

	return PreferredModelName(originModel, actualModel)
}
