package model

import (
	"net/http"

	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/mode"
)

const (
	ErrorTypeAIPROXY     = "aiproxy_error"
	ErrorTypeUpstream    = "upstream_error"
	ErrorCodeBadResponse = "bad_response"
)

func WrapperError(
	m mode.Mode,
	statusCode int,
	err error,
	opts ...WrapperErrorOptionFunc,
) adaptor.Error {
	return WrapperErrorWithMessage(m, statusCode, err.Error(), opts...)
}

// EmptyStreamError reports an upstream that ended a stream without a single
// event, in the format of the client's request.
func EmptyStreamError(m mode.Mode) adaptor.Error {
	return WrapperErrorWithMessage(
		m,
		http.StatusBadGateway,
		"upstream returned an empty stream",
		WithType(ErrorTypeUpstream),
	)
}

// UnwrittenStreamError reports a stream that sent nothing to the client, in
// the format of the client's request: the failure to read it, or the absence
// of any event.
func UnwrittenStreamError(m mode.Mode, readErr error) adaptor.Error {
	if readErr == nil {
		return EmptyStreamError(m)
	}

	return WrapperError(m, http.StatusBadGateway, readErr, WithType(ErrorTypeUpstream))
}

type WrapperErrorOption struct {
	Type string
	Code any
}

type WrapperErrorOptionFunc func(o *WrapperErrorOption)

func WithType(typ string) WrapperErrorOptionFunc {
	return func(o *WrapperErrorOption) {
		o.Type = typ
	}
}

func WithCode(code any) WrapperErrorOptionFunc {
	return func(o *WrapperErrorOption) {
		o.Code = code
	}
}

func DefaultWrapperErrorOption() WrapperErrorOption {
	return WrapperErrorOption{
		Type: ErrorTypeAIPROXY,
	}
}

func WrapperErrorWithMessage(
	m mode.Mode,
	statusCode int,
	message string,
	opts ...WrapperErrorOptionFunc,
) adaptor.Error {
	opt := DefaultWrapperErrorOption()
	for _, o := range opts {
		if o == nil {
			continue
		}

		o(&opt)
	}

	switch m {
	case mode.Anthropic:
		return NewAnthropicError(statusCode, AnthropicError{
			Message: message,
			Type:    opt.Type,
		})
	case mode.VideoGenerationsJobs,
		mode.VideoGenerationsGetJobs,
		mode.VideoGenerationsContent,
		mode.Videos,
		mode.VideosGet,
		mode.VideosContent,
		mode.VideosDelete,
		mode.VideosRemix,
		mode.VideosEdits,
		mode.VideosExtensions:
		return NewOpenAIVideoError(statusCode, OpenAIVideoError{
			Detail: message,
		})
	case mode.SystemOne:
		return NewSystemOneError(statusCode, SystemOneError{
			Detail: message,
		})
	case mode.Gemini,
		mode.GeminiFiles,
		mode.GeminiVideo,
		mode.GeminiVideoOperations:
		return NewGeminiError(statusCode, GeminiError{
			Message: message,
			Status:  opt.Type,
			Code:    statusCode,
		})
	default:
		return NewOpenAIError(statusCode, OpenAIError{
			Message: message,
			Type:    opt.Type,
			Code:    opt.Code,
		})
	}
}
