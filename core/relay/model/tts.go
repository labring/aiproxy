package model

import "github.com/labring/aiproxy/core/model"

type TextToSpeechRequest struct {
	Model          string  `json:"model"           binding:"required"`
	Input          string  `json:"input"           binding:"required"`
	Voice          string  `json:"voice"           binding:"required"`
	ResponseFormat string  `json:"response_format"`
	Speed          float64 `json:"speed"`
	StreamFormat   string  `json:"stream_format"`
}

const (
	TextToSpeechSSEResponseTypeDelta = "speech.audio.delta"
	TextToSpeechSSEResponseTypeDone  = "speech.audio.done"
)

type TextToSpeechSSEResponse struct {
	Type  string             `json:"type"` // constant: TextToSpeechSSEResponseType
	Audio string             `json:"audio,omitempty"`
	Usage *TextToSpeechUsage `json:"usage,omitempty"`
}

type TextToSpeechUsageType = string

const (
	TextToSpeechUsageTypeTokens     TextToSpeechUsageType = "tokens"
	TextToSpeechUsageTypeCharacters TextToSpeechUsageType = "characters"
)

type TextToSpeechUsage struct {
	Type         TextToSpeechUsageType `json:"type,omitempty"`
	Characters   int64                 `json:"characters,omitempty"`
	InputTokens  int64                 `json:"input_tokens,omitempty"`
	OutputTokens int64                 `json:"output_tokens,omitempty"`
	TotalTokens  int64                 `json:"total_tokens,omitempty"`
}

func (u *TextToSpeechUsage) ToModelUsage() model.Usage {
	if u == nil {
		return model.Usage{}
	}

	switch u.Type {
	case TextToSpeechUsageTypeCharacters:
		return model.Usage{
			InputTokens: model.ZeroNullInt64(u.Characters),
			TotalTokens: model.ZeroNullInt64(u.Characters),
		}
	default:
		if u.Type == "" && u.Characters > 0 &&
			u.InputTokens == 0 && u.OutputTokens == 0 && u.TotalTokens == 0 {
			return model.Usage{
				InputTokens: model.ZeroNullInt64(u.Characters),
				TotalTokens: model.ZeroNullInt64(u.Characters),
			}
		}

		totalTokens := u.TotalTokens
		if sum := u.InputTokens + u.OutputTokens; sum > totalTokens {
			totalTokens = sum
		}

		return model.Usage{
			InputTokens:       model.ZeroNullInt64(u.InputTokens),
			OutputTokens:      model.ZeroNullInt64(u.OutputTokens),
			AudioOutputTokens: model.ZeroNullInt64(u.OutputTokens),
			TotalTokens:       model.ZeroNullInt64(totalTokens),
		}
	}
}
