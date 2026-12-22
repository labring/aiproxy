package openai

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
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
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
	"github.com/labring/aiproxy/core/relay/utils"
)

// ConvertSTTRequest converts multipart form request for STT
func ConvertSTTRequest(
	meta *meta.Meta,
	request *http.Request,
) (adaptor.ConvertResult, error) {
	if err := common.ParseMultipartFormWithLimit(request); err != nil {
		return adaptor.ConvertResult{}, utils.ConvertRequestError(
			meta,
			fmt.Sprintf("parse multipart form: %s", err),
		)
	}

	multipartBody := &bytes.Buffer{}
	multipartWriter := multipart.NewWriter(multipartBody)

	// Process form values
	if err := processFormValues(multipartWriter, request.MultipartForm.Value, meta); err != nil {
		return adaptor.ConvertResult{}, fmt.Errorf("process form values: %w", err)
	}

	// Process form files
	if err := processFormFiles(multipartWriter, request.MultipartForm.File); err != nil {
		return adaptor.ConvertResult{}, fmt.Errorf("process form files: %w", err)
	}

	multipartWriter.Close()

	return adaptor.ConvertResult{
		Header: http.Header{
			"Content-Type": {multipartWriter.FormDataContentType()},
		},
		Body: multipartBody,
	}, nil
}

// processFormValues processes form values and handles special cases
func processFormValues(
	writer *multipart.Writer,
	formValues map[string][]string,
	meta *meta.Meta,
) error {
	for key, values := range formValues {
		if len(values) == 0 {
			continue
		}

		switch key {
		case "model":
			if err := writer.WriteField(key, meta.ActualModel); err != nil {
				return fmt.Errorf("write model field: %w", err)
			}

			continue
		case "response_format":
			// also needed locally to parse the upstream response
			meta.Set(MetaResponseFormat, values[0])
		}

		// array fields such as timestamp_granularities[] repeat the key
		for _, value := range values {
			if err := writer.WriteField(key, value); err != nil {
				return fmt.Errorf("write field %s: %w", key, err)
			}
		}
	}

	return nil
}

// processFormFiles processes form files
func processFormFiles(
	writer *multipart.Writer,
	formFiles map[string][]*multipart.FileHeader,
) error {
	for key, files := range formFiles {
		if len(files) == 0 {
			continue
		}

		fileHeader := files[0]
		if err := copyFileToWriter(writer, key, fileHeader); err != nil {
			return fmt.Errorf("copy file %s: %w", key, err)
		}
	}

	return nil
}

// copyFileToWriter copies a file to multipart writer
func copyFileToWriter(
	writer *multipart.Writer,
	key string,
	fileHeader *multipart.FileHeader,
) error {
	file, err := fileHeader.Open()
	if err != nil {
		return fmt.Errorf("open file: %w", err)
	}
	defer file.Close()

	w, err := writer.CreateFormFile(key, fileHeader.Filename)
	if err != nil {
		return fmt.Errorf("create form file: %w", err)
	}

	if _, err := io.Copy(w, file); err != nil {
		return fmt.Errorf("copy file content: %w", err)
	}

	return nil
}

// STTHandler handles STT response
func STTHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	if utils.IsStreamResponse(resp) {
		return handleSTTStream(meta, c, resp)
	}

	return handleSTTNonStream(meta, c, resp)
}

// handleSTTNonStream handles non-streaming STT response
func handleSTTNonStream(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	defer resp.Body.Close()

	responseBody, err := common.GetResponseBody(resp)
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"read_response_body_failed",
			http.StatusInternalServerError,
		)
	}

	text, err := extractTextFromResponse(responseBody, meta.GetString(MetaResponseFormat))
	if err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"extract_text_failed",
			http.StatusInternalServerError,
		)
	}

	usage := calculateSTTUsage(text, meta)

	// Handle JSON response with usage injection
	if strings.Contains(resp.Header.Get("Content-Type"), "json") {
		node, err := common.GetJSONNodeNoCopy(responseBody)
		if err != nil {
			responseErr := relaymodel.WrapperOpenAIError(
				err,
				"get_node_from_body_err",
				http.StatusInternalServerError,
			)

			return adaptor.DoResponseResult{
				Usage: usage.ToModelUsage(),
			}, responseErr
		}

		// Some channels report a failure with HTTP 200, as an error body in the
		// place of the transcript.
		if textNode := node.Get("text"); textNode == nil || !textNode.Exists() {
			if upstreamErr := upstreamErrorFromNode(&node); upstreamErr != nil {
				return adaptor.DoResponseResult{}, upstreamErr
			}
		}

		usageNode := node.Get("usage")
		if usageNode != nil && usageNode.Exists() {
			usageStr, err := usageNode.Raw()
			if err != nil {
				responseErr := relaymodel.WrapperOpenAIError(
					err,
					"unmarshal_response_err",
					http.StatusInternalServerError,
				)

				return adaptor.DoResponseResult{
					Usage: usage.ToModelUsage(),
				}, responseErr
			}

			err = sonic.UnmarshalString(usageStr, usage)
			if err != nil {
				responseErr := relaymodel.WrapperOpenAIError(
					err,
					"unmarshal_response_err",
					http.StatusInternalServerError,
				)

				return adaptor.DoResponseResult{
					Usage: usage.ToModelUsage(),
				}, responseErr
			}
		} else {
			responseBody, err = injectUsageIntoJSON(&node, usage)
			if err != nil {
				responseErr := relaymodel.WrapperOpenAIError(
					err,
					"inject_usage_failed",
					http.StatusInternalServerError,
				)

				return adaptor.DoResponseResult{
					Usage: usage.ToModelUsage(),
				}, responseErr
			}
		}

		c.Writer.Header().Set("Content-Type", "application/json")
	}

	log := common.GetLogger(c)
	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(responseBody)))

	if _, err := c.Writer.Write(responseBody); err != nil {
		log.Warnf("write response body failed: %v", err)
	}

	return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, nil
}

// handleSTTStream handles streaming STT response
func handleSTTStream(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	defer resp.Body.Close()

	scanner := utils.NewScanner(resp.Body)

	usage, sent, finished := processSTTStreamChunks(scanner, c, meta)

	// A stream that sent nothing to the client is reported as failed, so the
	// relay can retry the request: it could not be read, or the upstream ended
	// it without a single event.
	if !sent {
		return adaptor.DoResponseResult{}, relaymodel.UnwrittenStreamError(meta.Mode, scanner.Err())
	}

	// A read failure must not be reported to the client as a completed stream:
	// the upstream failed mid-stream, so the error is passed on instead of
	// ending the stream as a success. A stream whose transcript is done is
	// complete.
	if err := scanner.Err(); err != nil && !finished {
		common.GetLogger(c).Error("error reading STT stream: " + err.Error())

		_ = render.OpenaiObjectData(c, streamReadError(meta, err))

		return adaptor.DoResponseResult{Usage: usage}, nil
	}

	// A clean EOF before the transcript is done is a stream the upstream cut.
	// The [DONE] that would end it is left out, the way the upstream left it
	// out, and no error the upstream did not send is added either: the cut
	// goes to the log.
	if !finished {
		common.GetLogger(c).Error("STT stream ended before the transcript was done")

		return adaptor.DoResponseResult{Usage: usage}, nil
	}

	render.OpenaiDone(c)

	return adaptor.DoResponseResult{Usage: usage}, nil
}

// processSTTStreamChunks processes streaming chunks and returns the final
// usage, whether an event was sent to the client, and whether the transcript
// is done
func processSTTStreamChunks(
	scanner *bufio.Scanner,
	c *gin.Context,
	meta *meta.Meta,
) (model.Usage, bool, bool) {
	log := common.GetLogger(c)

	var (
		usage    *relaymodel.SttUsage
		fullText strings.Builder
	)

	sent, finished := false, false

	for scanner.Scan() {
		data := scanner.Bytes()
		if !render.IsValidSSEData(data) {
			continue
		}

		data = render.ExtractSSEData(data)
		if render.IsSSEDone(data) {
			finished = true
			break
		}

		var sseResponse relaymodel.SttSSEResponse

		// The event leaves within its own iteration: the delta is copied
		// into the text of the answer, and the usage carries only numbers,
		// so the decoded strings can refer to the buffer of the scanner.
		if err := sonic.UnmarshalString(conv.BytesToString(data), &sseResponse); err != nil {
			log.Error("error unmarshalling STT stream response: " + err.Error())
			continue
		}

		data, totalUsage := processSSEResponse(sseResponse, &fullText, meta, data)
		if totalUsage != nil {
			usage = totalUsage
		}

		finished = finished ||
			sseResponse.Type == relaymodel.SttSSEResponseTypeTranscriptTextDone

		render.OpenaiBytesData(c, data)

		sent = true
	}

	if usage == nil {
		usage = calculateSTTUsage(fullText.String(), meta)
	}

	return usage.ToModelUsage(), sent, finished
}

// processSSEResponse processes individual SSE response and returns usage if complete
func processSSEResponse(
	sseResponse relaymodel.SttSSEResponse,
	fullText *strings.Builder,
	meta *meta.Meta,
	data []byte,
) ([]byte, *relaymodel.SttUsage) {
	switch sseResponse.Type {
	case relaymodel.SttSSEResponseTypeTranscriptTextDelta:
		if sseResponse.Delta != "" {
			fullText.WriteString(sseResponse.Delta)
		}
		return data, nil

	case relaymodel.SttSSEResponseTypeTranscriptTextDone:
		if sseResponse.Usage != nil {
			fullText.Reset()
			return data, sseResponse.Usage
		}

		text := getTextFromResponse(sseResponse, fullText)
		usage := calculateSTTUsage(text, meta)

		return injectUsageIntoSSE(data, usage), usage

	default:
		return data, nil
	}
}

// getTextFromResponse extracts text from SSE response or builder
func getTextFromResponse(sseResponse relaymodel.SttSSEResponse, fullText *strings.Builder) string {
	if sseResponse.Text != "" {
		return sseResponse.Text
	}

	text := fullText.String()
	fullText.Reset()

	return text
}

// calculateSTTUsage calculates usage for STT
func calculateSTTUsage(text string, meta *meta.Meta) *relaymodel.SttUsage {
	outputTokens := CountTokenText(text, meta.ActualModel)

	return &relaymodel.SttUsage{
		Type:         relaymodel.SttUsageTypeTokens,
		Seconds:      int64(meta.RequestUsage.AudioInputTokens),
		InputTokens:  int64(meta.RequestUsage.InputTokens),
		OutputTokens: outputTokens,
		InputTokenDetails: &relaymodel.SttUsageInputTokenDetails{
			TextTokens:  int64(meta.RequestUsage.InputTokens - meta.RequestUsage.AudioInputTokens),
			AudioTokens: int64(meta.RequestUsage.AudioInputTokens),
		},
		TotalTokens: int64(meta.RequestUsage.InputTokens) + outputTokens,
	}
}

// injectUsageIntoJSON injects usage into JSON response
func injectUsageIntoJSON(node *ast.Node, usage *relaymodel.SttUsage) ([]byte, error) {
	_, err := node.SetAny("usage", usage)
	if err != nil {
		return nil, fmt.Errorf("set usage: %w", err)
	}

	return node.MarshalJSON()
}

// injectUsageIntoSSE injects usage into SSE response data
func injectUsageIntoSSE(data []byte, usage *relaymodel.SttUsage) []byte {
	node, err := common.GetJSONNodeNoCopy(data)
	if err != nil {
		return nil
	}

	_, err = node.SetAny("usage", usage)
	if err != nil {
		return nil
	}

	result, err := node.MarshalJSON()
	if err != nil {
		return nil
	}

	return result
}

// extractTextFromResponse extracts text based on response format
func extractTextFromResponse(body []byte, responseFormat string) (string, error) {
	switch responseFormat {
	case "text":
		return getTextFromText(body), nil
	case "srt":
		return getTextFromSRT(body)
	case "verbose_json":
		return getTextFromVerboseJSON(body)
	case "vtt":
		return getTextFromVTT(body)
	case "json":
		fallthrough
	default:
		return getTextFromJSON(body)
	}
}

// Text extraction functions (unchanged)
func getTextFromVTT(body []byte) (string, error) {
	return getTextFromSRT(body)
}

func getTextFromVerboseJSON(body []byte) (string, error) {
	var whisperResponse relaymodel.SttVerboseJSONResponse
	if err := sonic.UnmarshalString(conv.BytesToString(body), &whisperResponse); err != nil {
		return "", fmt.Errorf("unmarshal verbose JSON: %w", err)
	}

	return whisperResponse.Text, nil
}

func getTextFromSRT(body []byte) (string, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))

	var (
		builder  strings.Builder
		textLine bool
	)

	for scanner.Scan() {
		line := scanner.Text()
		if textLine {
			builder.WriteString(line)

			textLine = false
		} else if strings.Contains(line, "-->") {
			textLine = true
		}
	}

	return builder.String(), scanner.Err()
}

func getTextFromText(body []byte) string {
	return strings.TrimSuffix(conv.BytesToString(body), "\n")
}

func getTextFromJSON(body []byte) (string, error) {
	var whisperResponse relaymodel.SttJSONResponse
	if err := sonic.UnmarshalString(conv.BytesToString(body), &whisperResponse); err != nil {
		return "", fmt.Errorf("unmarshal JSON: %w", err)
	}

	return whisperResponse.Text, nil
}
