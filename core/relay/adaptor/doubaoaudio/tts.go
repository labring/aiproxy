package doubaoaudio

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/bytedance/sonic/ast"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/labring/aiproxy/core/relay/render"
	"github.com/labring/aiproxy/core/relay/utils"
)

type DoubaoTTSRequest struct {
	Request RequestConfig `json:"request"`
	App     AppConfig     `json:"app"`
	User    UserConfig    `json:"user"`
	Audio   AudioConfig   `json:"audio"`
}

type AppConfig struct {
	AppID   string `json:"appid"`
	Token   string `json:"token"`
	Cluster string `json:"cluster"`
}

type UserConfig struct {
	UID string `json:"uid,omitempty"`
}

type AudioConfig struct {
	VoiceType   string  `json:"voice_type"`
	Encoding    string  `json:"encoding"`
	SpeedRatio  float64 `json:"speed_ratio,omitempty"`
	VolumeRatio float64 `json:"volume_ratio,omitempty"`
	PitchRatio  float64 `json:"pitch_ratio,omitempty"`
}

type RequestConfig struct {
	ReqID     string `json:"reqid"`
	Text      string `json:"text"`
	TextType  string `json:"text_type"`
	Operation string `json:"operation"`
}

// version: b0001 (4 bits)
// header size: b0001 (4 bits)
// message type: b0001 (Full client request) (4bits)
// message type specific flags: b0000 (none) (4bits)
// message serialization method: b0001 (JSON) (4 bits)
// message compression: b0001 (gzip) (4bits)
// reserved data: 0x00 (1 byte)
var defaultHeader = []byte{0x11, 0x10, 0x11, 0x00}

// ttsDefaultEncoding is used when the requested response_format is missing
// or has no Doubao counterpart.
const ttsDefaultEncoding = "pcm"

// ttsEncodings maps an OpenAI response_format to the encodings Doubao accepts;
// OpenAI's "opus" is Doubao's "ogg_opus".
var ttsEncodings = map[string]string{
	"pcm":      "pcm",
	"wav":      "wav",
	"mp3":      "mp3",
	"ogg_opus": "ogg_opus",
	"opus":     "ogg_opus",
}

//nolint:gosec
func ConvertTTSRequest(meta *meta.Meta, req *http.Request) (adaptor.ConvertResult, error) {
	request, err := utils.UnmarshalTTSRequest(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	meta.Set("stream_format", request.StreamFormat)

	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	appID, token, err := getAppIDAndToken(meta.Channel.Key)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	cluster := "volcano_tts"

	textType := "ssml"
	if strings.HasPrefix(request.Voice, "S_") {
		cluster = "volcano_mega"
		textType = "plain"
	}

	doubaoRequest := DoubaoTTSRequest{
		App: AppConfig{
			AppID:   appID,
			Token:   token,
			Cluster: cluster,
		},
		User: UserConfig{
			UID: meta.RequestID,
		},
		Audio: AudioConfig{
			SpeedRatio: request.Speed,
		},
		Request: RequestConfig{
			ReqID:     uuid.NewString(),
			Text:      request.Input,
			TextType:  textType,
			Operation: "submit",
		},
	}

	if request.Voice == "" {
		request.Voice = "zh_female_cancan_mars_bigtts"
	}

	doubaoRequest.Audio.VoiceType = request.Voice

	doubaoRequest.Audio.Encoding = resolveTTSEncoding(request.ResponseFormat)
	// the response declares this encoding, since the requested format may have
	// been replaced by one that Doubao supports
	meta.Set("audio_encoding", doubaoRequest.Audio.Encoding)

	if volumeRatio, ok := floatFromTTSNode(node.Get("volume_ratio")); ok {
		doubaoRequest.Audio.VolumeRatio = volumeRatio
	}

	if pitchRatio, ok := floatFromTTSNode(node.Get("pitch_ratio")); ok {
		doubaoRequest.Audio.PitchRatio = pitchRatio
	}

	data, err := sonic.Marshal(doubaoRequest)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	compressedData, err := gzipCompress(data)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	payloadArr := make([]byte, 4)
	binary.BigEndian.PutUint32(payloadArr, uint32(len(compressedData)))
	clientRequest := make([]byte, len(defaultHeader), len(defaultHeader)+4+len(compressedData))
	copy(clientRequest, defaultHeader)
	clientRequest = append(clientRequest, payloadArr...)
	clientRequest = append(clientRequest, compressedData...)

	return adaptor.ConvertResult{
		Body: bytes.NewReader(clientRequest),
	}, nil
}

func resolveTTSEncoding(responseFormat string) string {
	format := strings.ToLower(strings.TrimSpace(responseFormat))
	if encoding, ok := ttsEncodings[format]; ok {
		return encoding
	}

	return ttsDefaultEncoding
}

func ttsContentType(encoding string) string {
	switch encoding {
	case "mp3":
		return "audio/mpeg"
	case "wav":
		return "audio/wav"
	case "ogg_opus":
		return "audio/opus"
	case "pcm":
		return "audio/pcm"
	default:
		return ""
	}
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

func TTSDoRequest(meta *meta.Meta, req *http.Request) (*http.Response, error) {
	wsURL := req.URL
	wsURL.Scheme = "wss"

	conn, _, err := websocket.DefaultDialer.Dial(wsURL.String(), req.Header)
	if err != nil {
		return nil, err
	}

	meta.Set("ws_conn", conn)

	writer, err := conn.NextWriter(websocket.BinaryMessage)
	if err != nil {
		_ = conn.Close()

		return nil, err
	}
	defer writer.Close()

	_, err = io.Copy(writer, req.Body)
	if err != nil {
		_ = conn.Close()

		return nil, err
	}

	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(nil),
	}, nil
}

func TTSDoResponse(
	meta *meta.Meta,
	c *gin.Context,
	_ *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	log := common.GetLogger(c)

	conn, ok := meta.MustGet("ws_conn").(*websocket.Conn)
	if !ok {
		panic(fmt.Sprintf("ws conn type error: %T, %v", conn, conn))
	}
	defer conn.Close()

	sseFormat := meta.GetString("stream_format") == "sse"

	ttsUsage := relaymodel.TextToSpeechUsage{
		InputTokens: int64(meta.RequestUsage.InputTokens),
		TotalTokens: int64(meta.RequestUsage.InputTokens),
	}
	usage := ttsUsage.ToModelUsage()

	written := false

	for {
		_, message, err := conn.ReadMessage()
		if err != nil {
			relayErr := relaymodel.WrapperOpenAIError(
				err,
				"doubao_wss_read_msg_failed",
				http.StatusInternalServerError,
			)
			if !written {
				return adaptor.DoResponseResult{Usage: usage}, relayErr
			}

			log.Error("read tts websocket message failed after audio was sent: " + err.Error())

			if sseFormat {
				_ = render.OpenaiObjectData(c, relayErr)
			}

			return adaptor.DoResponseResult{Usage: usage}, nil
		}

		resp, err := parseResponse(message)
		if err != nil {
			relayErr := relaymodel.WrapperOpenAIError(
				err,
				"doubao_tts_parse_response_failed",
				http.StatusInternalServerError,
			)
			if !written {
				return adaptor.DoResponseResult{Usage: usage}, relayErr
			}

			log.Error("parse tts response failed after audio was sent: " + err.Error())

			if sseFormat {
				_ = render.OpenaiObjectData(c, relayErr)
			}

			return adaptor.DoResponseResult{Usage: usage}, nil
		}

		// ACK and other frames without audio must not commit the response,
		// so that a following error can still be returned.
		if len(resp.Audio) == 0 {
			if resp.IsLast {
				break
			}

			continue
		}

		if sseFormat {
			render.OpenaiAudioData(c, base64.StdEncoding.EncodeToString(resp.Audio))
		} else {
			if !written {
				if contentType := ttsContentType(
					meta.GetString("audio_encoding"),
				); contentType != "" {
					c.Writer.Header().Set("Content-Type", contentType)
				}
			}

			_, err = c.Writer.Write(resp.Audio)
			if err != nil {
				log.Error("write tts response chunk failed: " + err.Error())
			}
		}

		written = true

		if resp.IsLast {
			break
		}
	}

	if sseFormat {
		render.OpenaiAudioDone(c, ttsUsage)
	}

	return adaptor.DoResponseResult{Usage: usage}, nil
}

func gzipCompress(input []byte) ([]byte, error) {
	var b bytes.Buffer

	w := gzip.NewWriter(&b)

	_, err := w.Write(input)
	if err != nil {
		_ = w.Close()
		return nil, err
	}

	err = w.Close()
	if err != nil {
		return nil, err
	}

	return b.Bytes(), nil
}

func gzipDecompress(input []byte) ([]byte, error) {
	b := bytes.NewBuffer(input)

	r, err := gzip.NewReader(b)
	if err != nil {
		return nil, err
	}
	defer r.Close()

	out, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}

	return out, nil
}

type synResp struct {
	Audio  []byte
	IsLast bool
}

//nolint:gosec
func parseResponse(res []byte) (resp synResp, err error) {
	// The frame comes from the upstream, and any field of it is read by
	// position: a frame that is too short for its type is refused instead of
	// being read past its end.
	if len(res) < 4 {
		return resp, errors.New("message too short")
	}

	// protoVersion := res[0] >> 4
	headSize := int(res[0] & 0x0f)
	messageType := res[1] >> 4
	messageTypeSpecificFlags := res[1] & 0x0f
	// serializationMethod := res[2] >> 4
	messageCompression := res[2] & 0x0f
	// reserve := res[3]
	// headerExtensions := res[4 : headSize*4]

	if headSize*4 > len(res) {
		return resp, errors.New("message header exceeds its length")
	}

	payload := res[headSize*4:]

	// audio-only server response
	switch messageType {
	case 0xb:
		// no sequence number as ACK
		if messageTypeSpecificFlags != 0 {
			if len(payload) < 8 {
				return resp, errors.New("audio message too short")
			}

			sequenceNumber := int32(binary.BigEndian.Uint32(payload[0:4]))
			// payloadSize := int32(binary.BigEndian.Uint32(payload[4:8]))
			payload = payload[8:]

			resp.Audio = payload
			if sequenceNumber < 0 {
				resp.IsLast = true
			}
		}

		return resp, err
	case 0xf:
		// code := int32(binary.BigEndian.Uint32(payload[0:4]))
		if len(payload) < 8 {
			return resp, errors.New("error message too short")
		}

		errMsg := payload[8:]
		if messageCompression == 1 {
			errMsg, err = gzipDecompress(errMsg)
			if err != nil {
				return resp, err
			}
		}

		err = errors.New(conv.BytesToString(errMsg))

		return resp, err
	case 0xc:
		// msgSize = int32(binary.BigEndian.Uint32(payload[0:4]))
		// payload = payload[4:]
		// if messageCompression == 1 {
		// 	payload, err = gzipDecompress(payload)
		// 	if err != nil {
		// 		return
		// 	}
		// }
		return resp, err
	default:
		err = errors.New("wrong message type")
		return resp, err
	}
}
