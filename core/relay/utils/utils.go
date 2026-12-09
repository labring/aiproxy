package utils

import (
	"bufio"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
)

func UnmarshalGeneralThinking(req *http.Request) (relaymodel.GeneralOpenAIThinkingRequest, error) {
	var request relaymodel.GeneralOpenAIThinkingRequest

	err := common.UnmarshalRequestReusable(req, &request)
	if err != nil {
		return request, err
	}

	return request, nil
}

func UnmarshalGeneralThinkingFromNode(
	node *ast.Node,
) (relaymodel.GeneralOpenAIThinkingRequest, error) {
	var request relaymodel.GeneralOpenAIThinkingRequest

	thinkingNode := node.Get("thinking")
	if thinkingNode == nil || !thinkingNode.Exists() || thinkingNode.TypeSafe() == ast.V_NULL {
		return request, nil
	}

	raw, err := thinkingNode.Raw()
	if err != nil {
		return request, err
	}

	request.Thinking = &relaymodel.ClaudeThinking{}

	err = sonic.UnmarshalString(raw, request.Thinking)
	if err != nil {
		return request, err
	}

	return request, nil
}

func UnmarshalAnthropicMessageRequest(
	req *http.Request,
) (*relaymodel.AnthropicMessageRequest, error) {
	var request relaymodel.AnthropicMessageRequest

	err := common.UnmarshalRequestReusable(req, &request)
	if err != nil {
		return nil, err
	}

	return &request, nil
}

func UnmarshalGeneralOpenAIRequest(req *http.Request) (*relaymodel.GeneralOpenAIRequest, error) {
	var request relaymodel.GeneralOpenAIRequest

	err := common.UnmarshalRequestReusable(req, &request)
	if err != nil {
		return nil, err
	}

	return &request, nil
}

func UnmarshalVideoGenerationJobRequest(
	req *http.Request,
) (*relaymodel.VideoGenerationJobRequest, error) {
	var request relaymodel.VideoGenerationJobRequest

	err := common.UnmarshalRequestReusable(req, &request)
	if err != nil {
		return nil, err
	}

	return &request, nil
}

func UnmarshalVideosRequest(req *http.Request) (*relaymodel.VideosRequest, error) {
	var request relaymodel.VideosRequest

	err := common.UnmarshalRequestReusable(req, &request)
	if err != nil {
		return nil, err
	}

	return &request, nil
}

func UnmarshalVideosRemixRequest(req *http.Request) (*relaymodel.VideosRemixRequest, error) {
	var request relaymodel.VideosRemixRequest

	err := common.UnmarshalRequestReusable(req, &request)
	if err != nil {
		return nil, err
	}

	return &request, nil
}

func UnmarshalImageRequest(req *http.Request) (*relaymodel.ImageRequest, error) {
	var request relaymodel.ImageRequest

	err := common.UnmarshalRequestReusable(req, &request)
	if err != nil {
		return nil, err
	}

	return &request, nil
}

func UnmarshalRerankRequest(req *http.Request) (*relaymodel.RerankRequest, error) {
	var request relaymodel.RerankRequest

	err := common.UnmarshalRequestReusable(req, &request)
	if err != nil {
		return nil, err
	}

	return &request, nil
}

func UnmarshalTTSRequest(req *http.Request) (*relaymodel.TextToSpeechRequest, error) {
	var request relaymodel.TextToSpeechRequest

	err := common.UnmarshalRequestReusable(req, &request)
	if err != nil {
		return nil, err
	}

	return &request, nil
}

func UnmarshalGeminiChatRequest(req *http.Request) (*relaymodel.GeminiChatRequest, error) {
	var request relaymodel.GeminiChatRequest

	err := common.UnmarshalRequestReusable(req, &request)
	if err != nil {
		return nil, err
	}

	return &request, nil
}

func UnmarshalMap(req *http.Request) (map[string]any, error) {
	var request map[string]any

	err := common.UnmarshalRequestReusable(req, &request)
	if err != nil {
		return nil, err
	}

	return request, nil
}

func DoRequest(req *http.Request, timeout time.Duration) (*http.Response, error) {
	client, err := LoadHTTPClientE(timeout, "")
	if err != nil {
		return nil, err
	}

	resp, err := client.Do(req) //nolint:gosec // request URL is from caller
	if err != nil {
		return nil, err
	}

	return resp, nil
}

func DoRequestWithMeta(req *http.Request, m *meta.Meta) (*http.Response, error) {
	if m == nil {
		return DoRequest(req, 0)
	}

	client, err := LoadHTTPClientWithTLSConfigE(
		m.RequestTimeout,
		m.Channel.ProxyURL,
		m.Channel.SkipTLSVerify,
	)
	if err != nil {
		return nil, err
	}

	resp, err := client.Do(req) //nolint:gosec // request URL is from caller
	if err != nil {
		return nil, err
	}

	return resp, nil
}

func IsStreamResponse(resp *http.Response) bool {
	return IsStreamResponseWithHeader(resp.Header)
}

func IsStreamResponseWithHeader(header http.Header) bool {
	contentType := header.Get("Content-Type")
	if contentType == "" {
		return false
	}

	return strings.Contains(contentType, "event-stream") ||
		strings.Contains(contentType, "x-ndjson")
}

const (
	// scannerBufferSize is the initial buffer of a stream scanner, which grows
	// on demand up to maxScannerBufferSize. The events of a text stream are
	// small, so four kilobytes hold several of them.
	scannerBufferSize    = 4 * 1024
	maxScannerBufferSize = 8 * 1024 * 1024

	// multimodalScannerBufferSize is the initial buffer of the scanner of a
	// multimodal generation stream, whose events carry whole images, videos,
	// or audio as base64 and are far larger than the events of a text
	// stream. It grows up to maxMultimodalScannerBufferSize.
	multimodalScannerBufferSize    = 16 * 1024
	maxMultimodalScannerBufferSize = 50 * 1024 * 1024
)

// IsMultimodalModel checks if the model name indicates a model whose stream
// carries multimodal payloads: the images or videos of a generation, or the
// audio of an audio, speech, or omni model. Names that carry no such marker
// can still stream multimodal payloads; the handlers that know better use
// NewMultimodalStreamScanner directly.
func IsMultimodalModel(modelName string) bool {
	return strings.Contains(modelName, "image") ||
		strings.Contains(modelName, "video") ||
		strings.Contains(modelName, "audio") ||
		strings.Contains(modelName, "tts") ||
		strings.Contains(modelName, "omni")
}

// NewStreamScanner creates a bufio.Scanner whose buffer grows on demand, up to
// the largest line allowed for the model type.
func NewStreamScanner(r io.Reader, modelNames ...string) *bufio.Scanner {
	scanner := bufio.NewScanner(r)

	if FirstMatchingModelName(IsMultimodalModel, modelNames...) != "" {
		scanner.Buffer(
			make([]byte, multimodalScannerBufferSize),
			maxMultimodalScannerBufferSize,
		)

		return scanner
	}

	scanner.Buffer(make([]byte, scannerBufferSize), maxScannerBufferSize)

	return scanner
}

// NewMultimodalStreamScanner creates a stream scanner for a stream that
// carries multimodal payloads, whatever the names of the model are.
func NewMultimodalStreamScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(
		make([]byte, multimodalScannerBufferSize),
		maxMultimodalScannerBufferSize,
	)

	return scanner
}

// NewScanner creates a bufio.Scanner whose buffer grows on demand, up to
// maxScannerBufferSize.
func NewScanner(r io.Reader) *bufio.Scanner {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, scannerBufferSize), maxScannerBufferSize)

	return scanner
}

// IsGeminiStreamRequest checks if the request path ends with :streamGenerateContent
func IsGeminiStreamRequest(path string) bool {
	return strings.HasSuffix(path, ":streamGenerateContent")
}

// ConvertRequestError reports a failure of the conversion of a request: the
// client asked for something the request cannot carry. Without a meta the
// format of the request is unknown, and the error is an OpenAI one.
func ConvertRequestError(m *meta.Meta, message string) adaptor.Error {
	if m == nil {
		return relaymodel.WrapperOpenAIErrorWithMessage(
			message,
			"invalid_request_error",
			http.StatusBadRequest,
		)
	}

	return relaymodel.WrapperErrorWithMessage(
		m.Mode,
		http.StatusBadRequest,
		message,
		relaymodel.WithCode("invalid_request_error"),
	)
}
