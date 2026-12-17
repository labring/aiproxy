package gemini

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
	"github.com/labring/aiproxy/core/relay/utils"
)

// https://ai.google.dev/docs/gemini_api_overview?hl=zh-cn

// Dummy thought signatures for skipping Gemini's validation when the actual signature is unavailable
// See: https://ai.google.dev/gemini-api/docs/thought-signatures#faqs
const (
	ThoughtSignatureDummySkipValidator = "skip_thought_signature_validator"
	ThoughtSignatureDummyContextEng    = "context_engineering_is_the_way_to_go"
)

func CleanFunctionResponseID(node *ast.Node) error {
	contents := node.Get("contents")
	if !contents.Exists() {
		return nil
	}

	return contents.ForEach(func(_ ast.Sequence, content *ast.Node) bool {
		parts := content.Get("parts")
		if !parts.Exists() {
			return true
		}

		_ = parts.ForEach(func(_ ast.Sequence, part *ast.Node) bool {
			functionResponse := part.Get("functionResponse")
			if functionResponse.Exists() {
				_, _ = functionResponse.Unset("id")
			}

			return true
		})

		return true
	})
}

func ensureThoughtSignature(node *ast.Node) error {
	contents := node.Get("contents")
	if !contents.Exists() {
		return nil
	}

	return contents.ForEach(func(_ ast.Sequence, content *ast.Node) bool {
		parts := content.Get("parts")
		if !parts.Exists() {
			return true
		}

		_ = parts.ForEach(func(_ ast.Sequence, part *ast.Node) bool {
			functionCall := part.Get("functionCall")
			if !functionCall.Exists() {
				return true
			}

			thoughtSignature := part.Get("thoughtSignature")
			if !thoughtSignature.Exists() {
				_, _ = part.Set(
					"thoughtSignature",
					ast.NewString(ThoughtSignatureDummySkipValidator),
				)
			} else {
				val, _ := thoughtSignature.String()
				if val == "" {
					_, _ = part.Set(
						"thoughtSignature",
						ast.NewString(ThoughtSignatureDummySkipValidator),
					)
				}
			}

			return true
		})

		return true
	})
}

func ensureRole(node *ast.Node) error {
	contents := node.Get("contents")
	if !contents.Exists() {
		return nil
	}

	return contents.ForEach(func(_ ast.Sequence, content *ast.Node) bool {
		role := content.Get("role")
		if !role.Exists() {
			_, _ = content.Set("role", ast.NewString("user"))
		} else {
			val, _ := role.String()
			if val == "" {
				_, _ = content.Set("role", ast.NewString("user"))
			}
		}

		return true
	})
}

func ensureGemini3RemoveToolConfigFunctionCallingAUTOModeConfig(node *ast.Node) error {
	toolConfig := node.Get("toolConfig")
	if !toolConfig.Exists() {
		return nil
	}

	return toolConfig.ForEach(func(_ ast.Sequence, config *ast.Node) bool {
		functionCallingConfig := config.Get("functionCallingConfig")
		if !functionCallingConfig.Exists() {
			return true
		}

		modeNode := functionCallingConfig.Get("mode")
		if !modeNode.Exists() {
			return true
		}

		modeStr, _ := modeNode.String()
		if modeStr == relaymodel.GeminiFunctionCallingModeAuto {
			_, _ = config.Unset("functionCallingConfig")
		}

		return true
	})
}

func NativeConvertRequest(
	meta *meta.Meta,
	req *http.Request,
	callback ...func(node *ast.Node) error,
) (adaptor.ConvertResult, error) {
	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	err = ensureThoughtSignature(&node)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	err = ensureRole(&node)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	err = ensureGemini3RemoveToolConfigFunctionCallingAUTOModeConfig(&node)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	for _, callback := range callback {
		if callback == nil {
			continue
		}

		err = callback(&node)
		if err != nil {
			return adaptor.ConvertResult{}, err
		}
	}

	body, err := node.MarshalJSON()
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return adaptor.ConvertResult{
		Header: http.Header{
			"Content-Type":   {"application/json"},
			"Content-Length": {strconv.Itoa(len(body))},
		},
		Body: bytes.NewReader(body),
	}, nil
}

// NativeHandler handles non-streaming responses in native Gemini format (passthrough)
func NativeHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	respBody, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperGeminiError(
			err,
			http.StatusInternalServerError,
		)
	}

	var geminiResponse relaymodel.GeminiChatResponse
	if err := sonic.UnmarshalString(conv.BytesToString(respBody), &geminiResponse); err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperGeminiError(
			err,
			http.StatusInternalServerError,
		)
	}

	// An error the upstream sends with HTTP 200 is reported as one, so that the
	// relay retries the request.
	if geminiResponse.Error != nil {
		statusCode, e := errorWithoutStatus(*geminiResponse.Error)

		return adaptor.DoResponseResult{}, GeminiError(statusCode, e)
	}

	// Calculate usage
	usage := responseUsage(meta, &geminiResponse)

	// Get web search count from grounding metadata
	usage.WebSearchCount = model.ZeroNullInt64(geminiResponse.GetWebSearchCount())

	// Pass through the response as-is. Encoding GeminiChatResponse would drop
	// the fields it does not declare, such as citations and grounding supports.
	c.Writer.Header().Set("Content-Type", "application/json")
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(respBody)))
	_, _ = c.Writer.Write(respBody)

	return adaptor.DoResponseResult{Usage: usage}, nil
}

// responseUsage returns the usage of a response. A usage the upstream leaves
// out is taken from the request and the text of the response. A response
// without output, such as an error sent with HTTP 200, is left as it is.
func responseUsage(meta *meta.Meta, response *relaymodel.GeminiChatResponse) model.Usage {
	switch {
	case response.UsageMetadata != nil:
		return response.UsageMetadata.ToModelUsage()
	case len(response.Candidates) == 0:
		return model.Usage{}
	}

	return openai.ResponseText2Usage(
		responseText(response),
		meta.ActualModel,
		int64(meta.RequestUsage.InputTokens),
	).ToModelUsage()
}

// responseText joins the text parts of the candidates of a response.
func responseText(response *relaymodel.GeminiChatResponse) string {
	var text strings.Builder

	writeResponseText(&text, response)

	return text.String()
}

// writeResponseText writes the text parts of the candidates of a response.
func writeResponseText(text *strings.Builder, response *relaymodel.GeminiChatResponse) {
	for _, candidate := range response.Candidates {
		if candidate == nil {
			continue
		}

		for _, part := range candidate.Content.Parts {
			if part != nil {
				text.WriteString(part.Text)
			}
		}
	}
}

// trackStreamUsage records the usage a chunk of a stream reports and collects
// the output of the stream for as long as it reports no usage with a total,
// so that a stream that reports none is still counted.
func trackStreamUsage(
	usage *model.Usage,
	outputText *strings.Builder,
	chunk *relaymodel.GeminiChatResponse,
) {
	if chunk.UsageMetadata != nil {
		*usage = chunk.UsageMetadata.ToModelUsage()
	}

	if usage.TotalTokens == 0 {
		writeResponseText(outputText, chunk)
	}
}

// NativeStreamHandler handles streaming responses in native Gemini format (passthrough)
func NativeStreamHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	defer resp.Body.Close()

	log := common.GetLogger(c)

	scanner := utils.NewStreamScanner(resp.Body, meta.ActualModel)

	usage := model.Usage{}
	outputText := strings.Builder{}
	webSearchQueries := map[string]struct{}{}
	webSearchGrounded := false
	webSearchGemini3 := isGemini3Meta(meta)
	writed := false
	finished := false
	failed := false

	for scanner.Scan() {
		data := scanner.Bytes()
		if !render.IsValidSSEData(data) {
			continue
		}

		data = render.ExtractSSEData(data)

		// Parse to extract usage metadata and web search count
		var geminiResp relaymodel.GeminiChatResponse
		if err := sonic.Unmarshal(data, &geminiResp); err == nil {
			// An error the upstream sends before any output is reported as one,
			// so that the relay can retry the request. Further on it is passed
			// on as it is, in the format of the client, and ends the answer.
			if geminiResp.Error != nil {
				if !writed {
					statusCode, e := errorWithoutStatus(*geminiResp.Error)

					return adaptor.DoResponseResult{}, GeminiError(statusCode, e)
				}

				failed = true
			}

			trackStreamUsage(&usage, &outputText, &geminiResp)

			if streamFinished(&geminiResp) || (!writed && geminiResp.IsPromptBlocked()) {
				finished = true
			}

			trackGeminiWebSearch(
				&geminiResp,
				webSearchQueries,
				&webSearchGrounded,
				&webSearchGemini3,
			)
		}

		// Pass through the data as-is
		render.GeminiBytesData(c, data)

		writed = true
	}

	// A read failure must not be reported to the client as a completed stream,
	// and neither must a clean EOF before the finishReason that ends the
	// answer. A stream that already failed or ended has nothing to report.
	if err := streamEndErr(scanner.Err(), writed, finished, failed); err != nil {
		log.Error("error reading stream: " + err.Error())

		streamErr := readError(meta, err)
		// before any output, return the error so the relay can retry
		if !writed {
			return adaptor.DoResponseResult{}, streamErr
		}

		_ = render.GeminiObjectData(c, streamErr)
	}

	// A stream without a single event is not an answer: report it as a failure
	// instead of ending an empty stream as a success.
	if !writed {
		return adaptor.DoResponseResult{}, relaymodel.EmptyStreamError(meta.Mode)
	}

	usage.WebSearchCount = model.ZeroNullInt64(
		geminiWebSearchCount(webSearchQueries, webSearchGrounded, webSearchGemini3),
	)

	usage = openai.CompleteStreamUsage(
		usage,
		int64(meta.RequestUsage.InputTokens),
		outputText.String(),
		meta.ActualModel,
	)

	return adaptor.DoResponseResult{Usage: usage}, nil
}

// streamEndErr returns the error that ended a stream which neither finished
// nor failed: a read failure, or a clean EOF after some output but before the
// finishReason that ends the answer. A stream that already failed reported its
// error, and a finished one is complete, so both have nothing to report.
func streamEndErr(scanErr error, writed, finished, failed bool) error {
	if finished || failed {
		return nil
	}

	if scanErr != nil {
		return scanErr
	}

	if writed {
		return errors.New("stream ended before finishReason")
	}

	return nil
}
