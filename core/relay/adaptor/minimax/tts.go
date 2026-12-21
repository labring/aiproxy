package minimax

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
	"github.com/labring/aiproxy/core/relay/utils"
)

func ConvertTTSRequest(meta *meta.Meta, req *http.Request) (adaptor.ConvertResult, error) {
	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	meta.Set("stream_format", stringFromTTSNode(node.Get("stream_format")))

	responseFormat, err := patchTTSRequestNode(&node, meta.ActualModel)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	meta.Set("audio_format", responseFormat)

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

func patchTTSRequestNode(node *ast.Node, actualModel string) (string, error) {
	if err := patchTTSModelAndText(node, actualModel); err != nil {
		return "", err
	}

	if err := patchTTSVoice(node); err != nil {
		return "", err
	}

	responseFormat, err := patchTTSAudio(node)
	if err != nil {
		return "", err
	}

	if err := patchTTSStreamOptions(node, responseFormat); err != nil {
		return "", err
	}

	if _, err := node.Set("language_boost", ast.NewString("auto")); err != nil {
		return "", err
	}

	return responseFormat, nil
}

func patchTTSModelAndText(node *ast.Node, actualModel string) error {
	if _, err := node.Set("model", ast.NewString(actualModel)); err != nil {
		return err
	}

	inputNode := node.Get("input")
	if inputNode.Exists() {
		if _, err := node.Set("text", *inputNode); err != nil {
			return err
		}
	} else if _, err := node.Set("text", ast.NewNull()); err != nil {
		return err
	}

	if _, err := node.Unset("input"); err != nil {
		return err
	}

	return nil
}

func patchTTSVoice(node *ast.Node) error {
	voice := stringFromTTSNode(node.Get("voice"))

	if _, err := node.Unset("voice"); err != nil {
		return err
	}

	if voice == "" {
		voice = "male-qn-qingse"
	}

	voiceSetting, err := ttsObjectNode(node, "voice_setting")
	if err != nil {
		return err
	}

	timberWeightsNode := node.Get("timber_weights")
	if !timberWeightsNode.Exists() || timberWeightsNode.TypeSafe() != ast.V_ARRAY ||
		ttsArrayLen(timberWeightsNode) == 0 {
		if _, err := voiceSetting.Set("voice_id", ast.NewString(voice)); err != nil {
			return err
		}
	}

	speed, ok := floatFromTTSNode(node.Get("speed"))
	if ok && !math.IsNaN(speed) && !math.IsInf(speed, 0) {
		if _, err := voiceSetting.Set(
			"speed",
			ast.NewNumber(strconv.FormatFloat(speed, 'f', -1, 64)),
		); err != nil {
			return err
		}
	}

	if _, err := node.Unset("speed"); err != nil {
		return err
	}

	return nil
}

func patchTTSAudio(node *ast.Node) (string, error) {
	audioSetting, err := ttsObjectNode(node, "audio_setting")
	if err != nil {
		return "", err
	}

	responseFormat := stringFromTTSNode(node.Get("response_format"))
	if responseFormat == "" {
		responseFormat = stringFromTTSNode(node.Get("format"))
	}

	if responseFormat == "" {
		responseFormat = "mp3"
	}

	if _, err := audioSetting.Set("format", ast.NewString(responseFormat)); err != nil {
		return "", err
	}

	if _, err := node.Unset("response_format"); err != nil {
		return "", err
	}

	if sampleRate, ok := floatFromTTSNode(node.Get("sample_rate")); ok {
		if _, err := audioSetting.Set(
			"sample_rate",
			ast.NewNumber(strconv.Itoa(int(sampleRate))),
		); err != nil {
			return "", err
		}
	}

	if _, err := node.Unset("sample_rate"); err != nil {
		return "", err
	}

	return responseFormat, nil
}

func patchTTSStreamOptions(node *ast.Node, responseFormat string) error {
	if responseFormat == "wav" {
		if _, err := node.Set("stream", ast.NewBool(false)); err != nil {
			return err
		}
	} else {
		if _, err := node.Set("stream", ast.NewBool(true)); err != nil {
			return err
		}

		if _, err := node.Set("stream_options", ast.NewObject([]ast.Pair{
			ast.NewPair("exclude_aggregated_audio", ast.NewBool(true)),
		})); err != nil {
			return err
		}
	}

	return nil
}

func ttsObjectNode(node *ast.Node, key string) (*ast.Node, error) {
	value := node.Get(key)
	if value.Exists() && value.TypeSafe() == ast.V_OBJECT {
		return value, nil
	}

	if _, err := node.Set(key, ast.NewObject(nil)); err != nil {
		return nil, err
	}

	return node.Get(key), nil
}

func stringFromTTSNode(node *ast.Node) string {
	if node == nil || !node.Exists() || node.TypeSafe() != ast.V_STRING {
		return ""
	}

	value, err := node.String()
	if err != nil {
		return ""
	}

	return strings.TrimSpace(value)
}

func floatFromTTSNode(node *ast.Node) (float64, bool) {
	if node == nil || !node.Exists() || node.TypeSafe() == ast.V_NULL {
		return 0, false
	}

	if node.TypeSafe() == ast.V_STRING {
		value, err := node.String()
		if err != nil {
			return 0, false
		}

		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return 0, false
		}

		return parsed, true
	}

	value, err := node.Float64()
	if err != nil {
		return 0, false
	}

	return value, true
}

func ttsArrayLen(node *ast.Node) int {
	count := 0
	_ = node.ForEach(func(_ ast.Sequence, _ *ast.Node) bool {
		count++
		return true
	})

	return count
}

type TTSExtraInfo struct {
	AudioFormat     string `json:"audio_format"`
	UsageCharacters int64  `json:"usage_characters"`
}

type TTSData struct {
	Audio  string `json:"audio"`
	Status int    `json:"status"`
}

type TTSResponse struct {
	BaseResp  *BaseResp    `json:"base_resp,omitempty"`
	ExtraInfo TTSExtraInfo `json:"extra_info"`
	Data      TTSData      `json:"data"`
}

func TTSHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, statusErrorHandler(meta, resp)
	}

	if utils.IsStreamResponse(resp) {
		return ttsStreamHandler(meta, c, resp)
	}

	if err := TryErrorHandler(meta, resp); err != nil {
		return adaptor.DoResponseResult{}, err
	}

	defer resp.Body.Close()

	audioFormat := meta.GetString("audio_format")

	log := common.GetLogger(c)

	var result TTSResponse
	if err := common.UnmarshalResponse(resp, &result); err != nil {
		return adaptor.DoResponseResult{}, relaymodel.WrapperOpenAIError(
			err,
			"TTS_ERROR",
			http.StatusInternalServerError,
		)
	}

	usageCharacters := int64(meta.RequestUsage.InputTokens)
	if result.ExtraInfo.UsageCharacters > 0 {
		usageCharacters = result.ExtraInfo.UsageCharacters
	}

	ttsUsage := relaymodel.TextToSpeechUsage{
		InputTokens: usageCharacters,
		TotalTokens: usageCharacters,
	}
	usage := ttsUsage.ToModelUsage()

	audioBytes, err := hex.DecodeString(result.Data.Audio)
	if err != nil {
		return adaptor.DoResponseResult{Usage: usage}, relaymodel.WrapperOpenAIError(
			err,
			"TTS_ERROR",
			http.StatusInternalServerError,
		)
	}

	if meta.GetString("stream_format") == "sse" {
		if len(audioBytes) > 0 {
			render.OpenaiAudioData(c, base64.StdEncoding.EncodeToString(audioBytes))
		}

		render.OpenaiAudioDone(c, ttsUsage)

		return adaptor.DoResponseResult{Usage: usage}, nil
	}

	if result.ExtraInfo.AudioFormat != "" {
		audioFormat = result.ExtraInfo.AudioFormat
	}

	if audioFormat == "" {
		c.Writer.Header().Set("Content-Type", http.DetectContentType(audioBytes))
	} else {
		c.Writer.Header().Set("Content-Type", "audio/"+audioFormat)
	}

	c.Writer.Header().Set("Content-Length", strconv.Itoa(len(audioBytes)))

	_, err = c.Writer.Write(audioBytes)
	if err != nil {
		log.Warnf("write response body failed: %v", err)
	}

	return adaptor.DoResponseResult{Usage: usage}, nil
}

const ttsStatusCompleted = 2

func ttsStreamCutError(readErr error, finished bool) error {
	if finished {
		return nil
	}

	if readErr != nil {
		return readErr
	}

	return io.ErrUnexpectedEOF
}

func ttsStreamHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	sseFormat := meta.GetString("stream_format") == "sse"
	audioFormat := meta.GetString("audio_format")

	defer resp.Body.Close()

	contextTypeWritten := false
	written := false
	finished := false
	failed := false

	log := common.GetLogger(c)

	// The audio of a speech answer arrives as one line of hex characters
	// that grows with the length of the speech, whatever the name of the
	// model is.
	scanner := utils.NewMultimodalStreamScanner(resp.Body)

	usageCharacters := int64(meta.RequestUsage.InputTokens)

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

		var result TTSResponse
		if err := sonic.Unmarshal(data, &result); err != nil {
			log.Error("unmarshal tts response failed: " + err.Error())
			continue
		}

		if streamErr := errorOfBaseResp(meta, result.BaseResp); streamErr != nil {
			if !written {
				return adaptor.DoResponseResult{}, streamErr
			}

			log.Error("response stream failed after data was sent: " + result.BaseResp.StatusMsg)

			if sseFormat {
				_ = render.OpenaiObjectData(c, streamErr)
			}

			failed = true

			break
		}

		if result.Data.Status == ttsStatusCompleted {
			finished = true
		}

		if result.ExtraInfo.UsageCharacters > 0 {
			usageCharacters = result.ExtraInfo.UsageCharacters
		}

		if result.Data.Audio == "" {
			continue
		}

		audioBytes, err := hex.DecodeString(result.Data.Audio)
		if err != nil {
			log.Error("decode audio failed: " + err.Error())
			continue
		}

		if sseFormat {
			render.OpenaiAudioData(c, base64.StdEncoding.EncodeToString(audioBytes))

			written = true

			continue
		}

		// do not write content type for sse format
		if !contextTypeWritten {
			if audioFormat == "" {
				c.Writer.Header().Set("Content-Type", http.DetectContentType(audioBytes))
			} else {
				c.Writer.Header().Set("Content-Type", "audio/"+audioFormat)
			}

			contextTypeWritten = true
		}

		_, err = c.Writer.Write(audioBytes)
		if err != nil {
			log.Warnf("write response body failed: %v", err)
		}

		written = true

		c.Writer.Flush()
	}

	if err := ttsStreamCutError(scanner.Err(), finished); err != nil && !failed {
		// A read failure or clean EOF before the stream finishes must not end
		// the stream as a completed one.
		log.Error("error reading tts stream: " + err.Error())

		if !written {
			return adaptor.DoResponseResult{}, readError(meta, http.StatusBadGateway, err)
		}

		if sseFormat {
			_ = render.OpenaiObjectData(c, readError(meta, http.StatusBadGateway, err))
		}

		failed = true
	}

	usage := relaymodel.TextToSpeechUsage{
		InputTokens: usageCharacters,
		TotalTokens: usageCharacters,
	}

	if sseFormat && !failed {
		render.OpenaiAudioDone(c, usage)
	}

	return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, nil
}
