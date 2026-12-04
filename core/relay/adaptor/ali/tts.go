package ali

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
)

const (
	ttsDefaultFormat      = "wav"
	ttsMaxContinueRunes   = 2000
	ttsMetaKeyDuplex      = "tts_duplex"
	ttsMetaKeyTaskID      = "tts_task_id"
	ttsMetaKeyInput       = "tts_input"
	ttsMetaKeyAudioFormat = "audio_format"
)

type TTSMessage struct {
	Header  TTSHeader  `json:"header"`
	Payload TTSPayload `json:"payload"`
}

type TTSHeader struct {
	Attributes   map[string]any `json:"attributes,omitempty"`
	Action       string         `json:"action,omitempty"`
	TaskID       string         `json:"task_id"`
	Streaming    string         `json:"streaming,omitempty"`
	Event        string         `json:"event,omitempty"`
	ErrorCode    string         `json:"error_code,omitempty"`
	ErrorMessage string         `json:"error_message,omitempty"`
}

type TTSPayload struct {
	Model      string         `json:"model,omitempty"`
	TaskGroup  string         `json:"task_group,omitempty"`
	Task       string         `json:"task,omitempty"`
	Function   string         `json:"function,omitempty"`
	Input      *TTSInput      `json:"input,omitempty"`
	Output     *TTSOutput     `json:"output,omitempty"`
	Parameters *TTSParameters `json:"parameters,omitempty"`
	Usage      *TTSUsage      `json:"usage,omitempty"`
}

type TTSInput struct {
	Text string `json:"text,omitempty"`
}

type TTSParameters struct {
	TextType                string  `json:"text_type"`
	Voice                   string  `json:"voice,omitempty"`
	Format                  string  `json:"format"`
	SampleRate              int     `json:"sample_rate,omitempty"`
	Volume                  int     `json:"volume"`
	Rate                    float64 `json:"rate"`
	Pitch                   float64 `json:"pitch"`
	Instruction             string  `json:"instruction,omitempty"`
	WordTimestampEnabled    bool    `json:"word_timestamp_enabled,omitempty"`
	PhonemeTimestampEnabled bool    `json:"phoneme_timestamp_enabled,omitempty"`
}

type TTSOutput struct {
	Sentence TTSSentence `json:"sentence"`
}

type TTSSentence struct {
	Words     []TTSWord `json:"words"`
	BeginTime int       `json:"begin_time"`
	EndTime   int       `json:"end_time"`
}

type TTSWord struct {
	Text      string       `json:"text"`
	Phonemes  []TTSPhoneme `json:"phonemes"`
	BeginTime int          `json:"begin_time"`
	EndTime   int          `json:"end_time"`
}

type TTSPhoneme struct {
	Text      string `json:"text"`
	BeginTime int    `json:"begin_time"`
	EndTime   int    `json:"end_time"`
	Tone      int    `json:"tone"`
}

type TTSUsage struct {
	Characters   int64 `json:"characters,omitempty"`
	InputTokens  int64 `json:"input_tokens,omitempty"`
	OutputTokens int64 `json:"output_tokens,omitempty"`
	TotalTokens  int64 `json:"total_tokens,omitempty"`
}

var (
	ttsSambertFormats = map[string]struct{}{
		"pcm": {},
		"wav": {},
		"mp3": {},
	}
	ttsDuplexFormats = map[string]struct{}{
		"pcm":  {},
		"wav":  {},
		"mp3":  {},
		"opus": {},
	}
)

func isSambertTTSModel(modelName string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(modelName)), "sambert-")
}

func resolveTTSFormat(responseFormat string, sambert bool) string {
	format := strings.ToLower(strings.TrimSpace(responseFormat))
	if sambert {
		if _, ok := ttsSambertFormats[format]; ok {
			return format
		}

		return ttsDefaultFormat
	}

	if _, ok := ttsDuplexFormats[format]; ok {
		return format
	}

	return ttsDefaultFormat
}

func resolveDuplexTTSVoice(requestVoice string, meta *meta.Meta) string {
	if voice := strings.TrimSpace(requestVoice); voice != "" {
		return voice
	}

	if meta == nil {
		return ""
	}

	if voices, ok := meta.ModelConfig.SupportVoices(); ok {
		for _, voice := range voices {
			if trimmed := strings.TrimSpace(voice); trimmed != "" {
				return trimmed
			}
		}
	}

	return ""
}

func clampTTSRate(speed float64) float64 {
	if speed < 0.5 {
		return 0.5
	}

	if speed > 2 {
		return 2
	}

	return speed
}

func ConvertTTSRequest(meta *meta.Meta, req *http.Request) (adaptor.ConvertResult, error) {
	request := relaymodel.TextToSpeechRequest{Speed: 1.0}
	if err := common.UnmarshalRequestReusable(req, &request); err != nil {
		return adaptor.ConvertResult{}, err
	}

	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	var sampleRate int
	if sampleRateNode := node.Get("sample_rate"); sampleRateNode.Exists() {
		sampleRate, _ = intFromTTSNode(sampleRateNode)
	}

	sambert := isSambertTTSModel(meta.ActualModel)
	format := resolveTTSFormat(request.ResponseFormat, sambert)
	taskID := uuid.NewString()

	instruction := ""
	if !sambert {
		instruction = firstNonEmpty(
			stringFromTTSNode(node.Get("instruction")),
			stringFromTTSNode(node.Get("instructions")),
		)
	}

	ttsRequest := buildTTSRunTaskMessage(
		meta,
		request,
		taskID,
		format,
		sampleRate,
		instruction,
		sambert,
	)

	meta.Set("stream_format", request.StreamFormat)
	meta.Set(ttsMetaKeyAudioFormat, format)
	meta.Set(ttsMetaKeyDuplex, !sambert)

	if !sambert {
		meta.Set(ttsMetaKeyTaskID, taskID)
		meta.Set(ttsMetaKeyInput, request.Input)
	}

	data, err := sonic.Marshal(ttsRequest)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	header := make(http.Header)
	header.Set("X-Dashscope-Datainspection", "enable")

	return adaptor.ConvertResult{
		Header: header,
		Body:   bytes.NewReader(data),
	}, nil
}

func buildTTSRunTaskMessage(
	meta *meta.Meta,
	request relaymodel.TextToSpeechRequest,
	taskID, format string,
	sampleRate int,
	instruction string,
	sambert bool,
) TTSMessage {
	modelName := meta.ActualModel
	params := &TTSParameters{
		TextType:   "PlainText",
		Format:     format,
		SampleRate: sampleRate,
		Volume:     50,
		Rate:       clampTTSRate(request.Speed),
		Pitch:      1.0,
	}

	if sambert {
		if strings.HasPrefix(modelName, "sambert-v") {
			voice := strings.TrimSpace(request.Voice)
			if voice == "" {
				voice = "zhinan"
			}

			modelName = fmt.Sprintf(
				"sambert-%s-v%s",
				voice,
				strings.TrimPrefix(modelName, "sambert-v"),
			)
		}

		params.WordTimestampEnabled = true
		params.PhonemeTimestampEnabled = true

		return TTSMessage{
			Header: TTSHeader{
				Action:    "run-task",
				Streaming: "out",
				TaskID:    taskID,
			},
			Payload: TTSPayload{
				Model:      modelName,
				Task:       "tts",
				TaskGroup:  "audio",
				Function:   "SpeechSynthesizer",
				Input:      &TTSInput{Text: request.Input},
				Parameters: params,
			},
		}
	}

	// Non-Sambert DashScope SpeechSynthesizer models (e.g. cosyvoice-*,
	// qwen-audio-3.1-tts-*) require duplex streaming: run-task carries voice
	// and an empty input object {}, while text is sent in continue-task frames
	// after task-started and closed with finish-task.
	params.Voice = resolveDuplexTTSVoice(request.Voice, meta)
	params.Instruction = instruction

	return TTSMessage{
		Header: TTSHeader{
			Action:    "run-task",
			Streaming: "duplex",
			TaskID:    taskID,
		},
		Payload: TTSPayload{
			Model:      modelName,
			Task:       "tts",
			TaskGroup:  "audio",
			Function:   "SpeechSynthesizer",
			Input:      &TTSInput{},
			Parameters: params,
		},
	}
}

func intFromTTSNode(node *ast.Node) (int, bool) {
	if node == nil || !node.Exists() || node.TypeSafe() == ast.V_NULL {
		return 0, false
	}

	if node.TypeSafe() == ast.V_STRING {
		value, err := node.String()
		if err != nil {
			return 0, false
		}

		parsed, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return 0, false
		}

		return parsed, true
	}

	value, err := node.Int64()
	if err != nil {
		return 0, false
	}

	return int(value), true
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

func TTSDoRequest(meta *meta.Meta, req *http.Request) (*http.Response, error) {
	return doDashScopeWSRequest(meta, req)
}

type ttsUsageTracker struct {
	characters   int64
	inputTokens  int64
	outputTokens int64
	totalTokens  int64
}

// observe retains cumulative maximums across DashScope events so repeated
// result-generated / sentence-end payloads are never double-counted.
func (u *ttsUsageTracker) observe(usage *TTSUsage) {
	if usage == nil {
		return
	}

	if usage.Characters > u.characters {
		u.characters = usage.Characters
	}

	if usage.InputTokens > u.inputTokens {
		u.inputTokens = usage.InputTokens
	}

	if usage.OutputTokens > u.outputTokens {
		u.outputTokens = usage.OutputTokens
	}

	if usage.TotalTokens > u.totalTokens {
		u.totalTokens = usage.TotalTokens
	}
}

func isTokenBilledTTSModel(mt *meta.Meta) bool {
	if mt == nil {
		return false
	}

	if mt.ModelConfig.Price.OutputPrice > 0 || mt.ModelConfig.Price.AudioOutputPrice > 0 {
		return true
	}

	modelName := strings.ToLower(strings.TrimSpace(mt.ActualModel))
	if modelName == "" {
		modelName = strings.ToLower(strings.TrimSpace(mt.OriginModel))
	}

	return matchesTTSModelPrefix(modelName, "qwen-audio-3.1-tts-flash") ||
		matchesTTSModelPrefix(modelName, "qwen-audio-3.1-tts-next")
}

func matchesTTSModelPrefix(modelName, prefix string) bool {
	return modelName == prefix || strings.HasPrefix(modelName, prefix+"-")
}

func (u *ttsUsageTracker) toTTSUsage(
	preferTokens bool,
	fallbackChars int64,
) relaymodel.TextToSpeechUsage {
	hasTokens := u.inputTokens > 0 || u.outputTokens > 0 || u.totalTokens > 0
	if hasTokens && (preferTokens || u.characters == 0) {
		total := u.totalTokens
		if sum := u.inputTokens + u.outputTokens; sum > total {
			total = sum
		}

		return relaymodel.TextToSpeechUsage{
			Type:         relaymodel.TextToSpeechUsageTypeTokens,
			InputTokens:  u.inputTokens,
			OutputTokens: u.outputTokens,
			TotalTokens:  total,
		}
	}

	if u.characters > 0 {
		return relaymodel.TextToSpeechUsage{
			Type:       relaymodel.TextToSpeechUsageTypeCharacters,
			Characters: u.characters,
		}
	}

	if fallbackChars > 0 {
		return relaymodel.TextToSpeechUsage{
			Type:       relaymodel.TextToSpeechUsageTypeCharacters,
			Characters: fallbackChars,
		}
	}

	if preferTokens {
		return relaymodel.TextToSpeechUsage{
			Type: relaymodel.TextToSpeechUsageTypeTokens,
		}
	}

	return relaymodel.TextToSpeechUsage{
		Type: relaymodel.TextToSpeechUsageTypeCharacters,
	}
}

func TTSDoResponse(
	meta *meta.Meta,
	c *gin.Context,
	_ *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	conn, ok := meta.MustGet("ws_conn").(*websocket.Conn)
	if !ok {
		panic(fmt.Sprintf("ws conn type error: %T, %v", conn, conn))
	}

	var writerDone chan struct{}
	defer func() {
		if writerDone != nil {
			<-writerDone
		}
	}()
	defer conn.Close()

	stop := context.AfterFunc(c.Request.Context(), func() { _ = conn.Close() })
	defer stop()

	state := &ttsResponseState{
		meta:         meta,
		c:            c,
		conn:         conn,
		sseFormat:    meta.GetString("stream_format") == "sse",
		preferTokens: isTokenBilledTTSModel(meta),
		audioFormat:  meta.GetString(ttsMetaKeyAudioFormat),
		duplex:       meta.GetBool(ttsMetaKeyDuplex),
		taskID:       meta.GetString(ttsMetaKeyTaskID),
		inputText:    meta.GetString(ttsMetaKeyInput),
	}

	for {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			partialUsage := state.usage.toTTSUsage(state.preferTokens, 0)

			return adaptor.DoResponseResult{
					Usage: partialUsage.ToModelUsage(),
				}, relaymodel.WrapperOpenAIErrorWithMessage(
					"ali_wss_read_msg_failed",
					nil,
					http.StatusInternalServerError,
				)
		}

		switch messageType {
		case websocket.TextMessage:
			done, result, respErr := state.handleTextMessage(data, &writerDone)
			if done {
				return result, respErr
			}
		case websocket.BinaryMessage:
			state.writeAudioChunk(data)
		}
	}
}

type ttsResponseState struct {
	meta               *meta.Meta
	c                  *gin.Context
	conn               *websocket.Conn
	sseFormat          bool
	preferTokens       bool
	audioFormat        string
	duplex             bool
	taskID             string
	inputText          string
	started            bool
	wroteAudio         bool
	contentTypeWritten bool
	usage              ttsUsageTracker
}

func (s *ttsResponseState) handleTextMessage(
	data []byte,
	writerDone *chan struct{},
) (bool, adaptor.DoResponseResult, adaptor.Error) {
	var msg TTSMessage
	if err := sonic.Unmarshal(data, &msg); err != nil {
		partialUsage := s.usage.toTTSUsage(s.preferTokens, 0)

		return true, adaptor.DoResponseResult{
				Usage: partialUsage.ToModelUsage(),
			}, relaymodel.WrapperOpenAIErrorWithMessage(
				"ali_wss_read_msg_failed",
				nil,
				http.StatusInternalServerError,
			)
	}

	s.usage.observe(msg.Payload.Usage)

	switch msg.Header.Event {
	case "task-started":
		if s.duplex && !s.started {
			s.started = true
			doneCh := make(chan struct{})
			*writerDone = doneCh

			// Write continue-task + finish-task concurrently while reading
			// binary audio so upstream buffers cannot stall on long text.
			go func() {
				defer close(doneCh)

				if err := sendTTSText(s.conn, s.taskID, s.inputText); err != nil {
					_ = s.conn.Close()
				}
			}()
		}

		return false, adaptor.DoResponseResult{}, nil
	case "result-generated":
		return false, adaptor.DoResponseResult{}, nil
	case "task-finished":
		finalUsage := s.usage.toTTSUsage(s.preferTokens, int64(s.meta.RequestUsage.InputTokens))
		if s.sseFormat {
			render.OpenaiAudioDone(s.c, finalUsage)
		}

		return true, adaptor.DoResponseResult{Usage: finalUsage.ToModelUsage()}, nil
	case "task-failed":
		partialUsage := s.usage.toTTSUsage(s.preferTokens, 0)
		if s.sseFormat && s.wroteAudio {
			render.OpenaiAudioDone(s.c, partialUsage)
			return true, adaptor.DoResponseResult{Usage: partialUsage.ToModelUsage()}, nil
		}

		errMsg := firstNonEmpty(
			msg.Header.ErrorMessage,
			msg.Header.ErrorCode,
			"ali tts task failed",
		)
		errCode := firstNonEmpty(msg.Header.ErrorCode, "ali_tts_task_failed")

		return true, adaptor.DoResponseResult{
				Usage: partialUsage.ToModelUsage(),
			}, relaymodel.WrapperOpenAIErrorWithMessage(
				errMsg,
				errCode,
				ttsTaskFailedStatusCode(msg.Header.ErrorCode),
			)
	default:
		return false, adaptor.DoResponseResult{}, nil
	}
}

func (s *ttsResponseState) writeAudioChunk(data []byte) {
	if len(data) == 0 {
		return
	}

	s.wroteAudio = true

	if s.sseFormat {
		render.OpenaiAudioData(s.c, base64.StdEncoding.EncodeToString(data))
		return
	}

	if !s.contentTypeWritten {
		if contentType := ttsContentType(s.audioFormat); contentType != "" {
			s.c.Writer.Header().Set("Content-Type", contentType)
		}

		s.contentTypeWritten = true
	}

	_, writeErr := s.c.Writer.Write(data)
	if writeErr != nil {
		common.GetLogger(s.c).Error("write tts response chunk failed: " + writeErr.Error())
		return
	}

	s.c.Writer.Flush()
}

func ttsContentType(audioFormat string) string {
	switch audioFormat {
	case "mp3":
		return "audio/mpeg"
	case "wav":
		return "audio/wav"
	case "opus":
		return "audio/opus"
	case "pcm":
		return "audio/pcm"
	default:
		return ""
	}
}

func ttsTaskFailedStatusCode(errorCode string) int {
	switch {
	case errorCode == "InvalidParameter" || strings.HasPrefix(errorCode, "InvalidParameter."):
		return http.StatusBadRequest
	case errorCode == "Throttling" || strings.HasPrefix(errorCode, "Throttling."):
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

// sendTTSText has exclusive ownership of WebSocket writes after run-task.
// Closing the connection on reader exit unblocks any pending write.
func sendTTSText(conn *websocket.Conn, taskID, text string) error {
	for _, chunk := range splitTTSTextChunks(text, ttsMaxContinueRunes) {
		payload, err := sonic.Marshal(TTSMessage{
			Header: TTSHeader{
				Action:    "continue-task",
				TaskID:    taskID,
				Streaming: "duplex",
			},
			Payload: TTSPayload{
				Input: &TTSInput{
					Text: chunk,
				},
			},
		})
		if err != nil {
			return err
		}

		if err := conn.WriteMessage(websocket.TextMessage, payload); err != nil {
			return err
		}
	}

	finishPayload, err := sonic.Marshal(TTSMessage{
		Header: TTSHeader{
			Action:    "finish-task",
			TaskID:    taskID,
			Streaming: "duplex",
		},
		Payload: TTSPayload{
			Input: &TTSInput{},
		},
	})
	if err != nil {
		return err
	}

	return conn.WriteMessage(websocket.TextMessage, finishPayload)
}

func splitTTSTextChunks(text string, maxRunes int) []string {
	if text == "" {
		return nil
	}

	runeCount := utf8.RuneCountInString(text)
	if maxRunes <= 0 || runeCount <= maxRunes {
		return []string{text}
	}

	chunks := make([]string, 0, (runeCount+maxRunes-1)/maxRunes)
	start := 0
	count := 0

	for i := range text {
		if count == maxRunes {
			chunks = append(chunks, text[start:i])
			start = i
			count = 0
		}

		count++
	}

	if start < len(text) {
		chunks = append(chunks, text[start:])
	}

	return chunks
}
