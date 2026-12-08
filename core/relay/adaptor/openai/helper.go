package openai

import (
	"strings"

	"github.com/labring/aiproxy/core/common"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/model"
)

func ResponseText2Usage(responseText, modeName string, promptTokens int64) model.ChatUsage {
	usage := model.ChatUsage{
		PromptTokens:     promptTokens,
		CompletionTokens: CountTokenText(responseText, modeName),
	}
	usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens

	return usage
}

// ChoicesText joins the text of the choices of a response. A choice without
// text contributes the content of its message.
func ChoicesText(choices []*model.TextResponseChoice) string {
	var text strings.Builder

	for _, choice := range choices {
		if choice == nil {
			continue
		}

		if choice.Text != "" {
			text.WriteString(choice.Text)
		} else {
			text.WriteString(choice.Message.StringContent())
		}
	}

	return text.String()
}

// CompleteUsage returns the usage with the parts the upstream left out filled
// in. The prompt tokens are taken from the request, and the completion tokens
// are counted from the response text.
func CompleteUsage(
	usage *model.ChatUsage,
	requestTokens int64,
	responseText, modelName string,
) *model.ChatUsage {
	var completionTokens int64
	if usage == nil || (usage.CompletionTokens == 0 && usage.TotalTokens == 0) {
		completionTokens = CountTokenText(responseText, modelName)
	}

	return completeUsage(usage, requestTokens, completionTokens)
}

// CompleteStreamUsage returns the usage of a stream with the parts the upstream
// left out filled in, the same way as CompleteUsage does for a response. The
// completion tokens are counted from the output text collected while the
// stream reported no usage. A stream without output and usage is left as it is.
func CompleteStreamUsage(
	usage coremodel.Usage,
	requestTokens int64,
	outputText, modelName string,
) coremodel.Usage {
	if usage.InputTokens == 0 && usage.OutputTokens == 0 &&
		usage.TotalTokens == 0 && outputText == "" {
		return usage
	}

	completed := CompleteUsage(
		&model.ChatUsage{
			PromptTokens:     int64(usage.InputTokens),
			CompletionTokens: int64(usage.OutputTokens),
			TotalTokens:      int64(usage.TotalTokens),
		},
		requestTokens,
		outputText,
		modelName,
	)

	usage.InputTokens = coremodel.ZeroNullInt64(completed.PromptTokens)
	usage.OutputTokens = coremodel.ZeroNullInt64(completed.CompletionTokens)
	usage.TotalTokens = coremodel.ZeroNullInt64(completed.TotalTokens)

	return usage
}

func ChatCompletionID() string {
	return "chatcmpl-" + common.ShortUUID()
}

func CallID() string {
	return "call_" + common.ShortUUID()
}
