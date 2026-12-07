package openai

import (
	"strings"

	"github.com/labring/aiproxy/core/common"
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

func ChatCompletionID() string {
	return "chatcmpl-" + common.ShortUUID()
}

func CallID() string {
	return "call_" + common.ShortUUID()
}
