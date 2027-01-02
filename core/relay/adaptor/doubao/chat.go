package doubao

import (
	"net/http"
	"strings"

	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/utils"
)

func ConvertChatCompletionsRequest(
	meta *meta.Meta,
	req *http.Request,
) (adaptor.ConvertResult, error) {
	if flash := arkFlashModel(meta); flash != "" {
		return openai.ConvertChatCompletionsRequest(meta, req, false, flash.patch(meta))
	}

	callbacks := []func(node *ast.Node) (bool, error){
		func(node *ast.Node) (bool, error) {
			reasoning, err := utils.ParseOpenAIReasoningFromNode(node)
			if err != nil {
				return false, err
			}

			return utils.ApplyReasoningToDoubaoNode(node, reasoning)
		},
	}

	if utils.FirstMatchingModelName(
		func(modelName string) bool {
			return strings.HasPrefix(strings.ToLower(modelName), "deepseek-reasoner")
		},
		meta.OriginModel,
		meta.ActualModel,
	) != "" {
		callbacks = append(callbacks, patchDeepseekReasonerSystemPrompt)
	}

	return openai.ConvertChatCompletionsRequest(
		meta,
		req,
		false,
		callbacks...,
	)
}

func patchDeepseekReasonerSystemPrompt(node *ast.Node) (bool, error) {
	messagesNode := node.Get("messages")
	if messagesNode.Check() != nil {
		return false, nil
	}

	sysMessage := ast.NewObject([]ast.Pair{
		ast.NewPair("role", ast.NewString("system")),
		ast.NewPair("content", ast.NewString("回答前，都先用 <think></think> 输出你的思考过程。")),
	})

	nodes, err := messagesNode.ArrayUseNode()
	if err != nil {
		return false, err
	}

	newMessages := make([]ast.Node, 0, len(nodes)+1)
	newMessages = append(newMessages, sysMessage)
	newMessages = append(newMessages, nodes...)

	*messagesNode = ast.NewArray(newMessages)

	return true, nil
}

func newHandlerPreHandler(websearchCount *int64) func(_ *meta.Meta, node *ast.Node) (bool, error) {
	return func(meta *meta.Meta, node *ast.Node) (bool, error) {
		return handlerPreHandler(meta, node, websearchCount)
	}
}

// copy bot_usage.model_usage to usage
func handlerPreHandler(meta *meta.Meta, node *ast.Node, websearchCount *int64) (bool, error) {
	if !strings.HasPrefix(strings.ToLower(featureModel(meta)), "bot-") {
		return false, nil
	}

	botUsageNode := node.Get("bot_usage")
	if botUsageNode.Check() != nil {
		return false, nil
	}

	modelUsageNode := botUsageNode.Get("model_usage").Index(0)
	if modelUsageNode.Check() != nil {
		return false, nil
	}

	// A chunk is read lazily, and a lookup that meets a syntax error returns an
	// error node. Adding usage to such a chunk would crash, so it is reported.
	if usageNode := node.Get("usage"); usageNode != nil && !usageNode.Valid() {
		return false, usageNode
	}

	_, err := node.SetAny("usage", modelUsageNode)
	if err != nil {
		return false, err
	}

	actionUsageNodes := botUsageNode.Get("action_usage")
	if actionUsageNodes.Check() != nil {
		return true, nil
	}

	return true, actionUsageNodes.ForEach(func(_ ast.Sequence, node *ast.Node) bool {
		if node.Check() != nil {
			return true
		}

		count, err := node.Get("count").Int64()
		if err != nil {
			return true
		}

		*websearchCount += count

		return true
	})
}
