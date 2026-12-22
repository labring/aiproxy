package openai

import (
	"bufio"
	"bytes"
	"errors"
	"io"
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

// jsonObjectStart is how a JSON object that names its fields begins. Speech
// does not begin that way.
const jsonObjectStart = `{"`

func ConvertTTSRequest(
	meta *meta.Meta,
	req *http.Request,
	defaultVoice string,
) (adaptor.ConvertResult, error) {
	node, err := common.UnmarshalRequest2ValidatedNode(req)
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	streamFormat, _ := node.Get("stream_format").String()
	meta.Set("stream_format", streamFormat)

	voice, err := node.Get("voice").String()
	if err != nil && !errors.Is(err, ast.ErrNotExist) {
		return adaptor.ConvertResult{}, err
	}

	if voice == "" && defaultVoice != "" {
		_, err = node.Set("voice", ast.NewString(defaultVoice))
		if err != nil {
			return adaptor.ConvertResult{}, err
		}
	}

	_, err = node.Set("model", ast.NewString(meta.ActualModel))
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	jsonData, err := node.MarshalJSON()
	if err != nil {
		return adaptor.ConvertResult{}, err
	}

	return adaptor.ConvertResult{
		Header: http.Header{
			"Content-Type":   {"application/json"},
			"Content-Length": {strconv.Itoa(len(jsonData))},
		},
		Body: bytes.NewReader(jsonData),
	}, nil
}

func TTSHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	if resp.StatusCode != http.StatusOK {
		return adaptor.DoResponseResult{}, ErrorHandler(resp)
	}

	if utils.IsStreamResponse(resp) {
		return ttsStreamHandler(meta, c, resp)
	}

	defer resp.Body.Close()

	sseFormat := meta.GetString("stream_format") == "sse"

	log := common.GetLogger(c)

	usage := relaymodel.TextToSpeechUsage{
		InputTokens: int64(meta.RequestUsage.InputTokens),
		TotalTokens: int64(meta.RequestUsage.InputTokens),
	}

	// Speech is answered as audio. Some channels report a failure with HTTP 200
	// as a JSON body instead, without naming JSON in the content type: the
	// first bytes of the body are looked at, and a body that starts as a JSON
	// object is read before any of it reaches the client. A JSON body that
	// carries no error is forwarded.
	reader := bufio.NewReader(resp.Body)

	jsonBody := strings.Contains(resp.Header.Get("Content-Type"), "json")

	head, err := reader.Peek(len(jsonObjectStart))
	switch {
	case err == nil:
		jsonBody = jsonBody || string(head) == jsonObjectStart
	case errors.Is(err, io.EOF):
		// The body is too short to carry an error.
	default:
		// Nothing reached the client, so the failure of the upstream is
		// reported and the relay can retry the request.
		return adaptor.DoResponseResult{}, streamReadError(meta, err)
	}

	if jsonBody {
		resp.Body = io.NopCloser(reader)

		responseBody, err := common.GetResponseBody(resp)
		if err != nil {
			return adaptor.DoResponseResult{}, streamReadError(meta, err)
		}

		if upstreamErr := upstreamErrorFromBytes(responseBody); upstreamErr != nil {
			return adaptor.DoResponseResult{}, upstreamErr
		}

		c.Writer.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		c.Writer.Header().Set("Content-Length", strconv.Itoa(len(responseBody)))

		if _, err := c.Writer.Write(responseBody); err != nil {
			log.Warnf("write response body failed: %v", err)
		}

		return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, nil
	}

	if sseFormat {
		_, err := io.Copy(render.NewOpenaiAudioDataWriter(c), reader)
		if err != nil {
			log.Error("error reading TTS stream: " + err.Error())

			_ = render.OpenaiObjectData(c, streamReadError(meta, err))

			return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, nil
		}

		render.OpenaiAudioDone(c, usage)

		return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, nil
	}

	c.Writer.Header().Set("Content-Type", resp.Header.Get("Content-Type"))

	if contentLength := resp.Header.Get("Content-Length"); contentLength != "" {
		c.Writer.Header().Set("Content-Length", contentLength)
	}

	_, err = io.Copy(c.Writer, reader)
	if err != nil {
		log.Warnf("write response body failed: %v", err)
	}

	return adaptor.DoResponseResult{Usage: usage.ToModelUsage()}, nil
}

func ttsStreamHandler(
	meta *meta.Meta,
	c *gin.Context,
	resp *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	defer resp.Body.Close()

	log := common.GetLogger(c)

	scanner := utils.NewScanner(resp.Body)

	var totalUsage *relaymodel.TextToSpeechUsage

	// sent tells whether an event reached the stream, finished whether the
	// done event of the upstream arrived, and doneSent whether the done event
	// was sent to the client.
	sent, finished, doneSent := false, false, false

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

		var sseResponse relaymodel.TextToSpeechSSEResponse

		err := sonic.Unmarshal(data, &sseResponse)
		if err != nil {
			log.Error("error unmarshalling TTS stream response: " + err.Error())
			continue
		}

		switch sseResponse.Type {
		case relaymodel.TextToSpeechSSEResponseTypeDelta:
			// Stream audio data
			if sseResponse.Audio != "" {
				render.OpenaiAudioData(c, sseResponse.Audio)

				sent = true
			}
		case relaymodel.TextToSpeechSSEResponseTypeDone:
			// The answer is complete
			sent = true
			finished = true

			if sseResponse.Usage != nil {
				normalized := sseResponse.Usage.Normalized()
				totalUsage = &normalized
				render.OpenaiAudioDone(c, normalized)

				doneSent = true
			}
		}
	}

	// A stream that sent nothing to the client is reported as failed, so the
	// relay can retry the request: it could not be read, or the upstream ended
	// it without a single event.
	if !sent {
		return adaptor.DoResponseResult{}, relaymodel.UnwrittenStreamError(meta.Mode, scanner.Err())
	}

	// A stream that reports no usage is counted from the request.
	if totalUsage == nil {
		totalUsage = &relaymodel.TextToSpeechUsage{
			InputTokens: int64(meta.RequestUsage.InputTokens),
			TotalTokens: int64(meta.RequestUsage.InputTokens),
		}
	}

	// A read failure must not be reported to the client as a completed stream:
	// the upstream failed mid-stream, so the error is passed on instead of
	// ending the stream as a success. A stream whose done event arrived is
	// complete.
	if err := scanner.Err(); err != nil && !finished {
		log.Error("error reading TTS stream: " + err.Error())

		_ = render.OpenaiObjectData(c, streamReadError(meta, err))

		return adaptor.DoResponseResult{Usage: totalUsage.ToModelUsage()}, nil
	}

	// A clean EOF before the done event is a stream the upstream cut. Neither
	// the done event nor the [DONE] that would end it is sent, and no error
	// the upstream did not send is added either: the cut goes to the log.
	if !finished {
		log.Error("TTS stream ended before the audio was done")

		return adaptor.DoResponseResult{Usage: totalUsage.ToModelUsage()}, nil
	}

	// A stream that reports no usage ends with the count, the way OpenAI
	// reports it.
	if !doneSent {
		render.OpenaiAudioDone(c, *totalUsage)
	}

	render.OpenaiDone(c)

	return adaptor.DoResponseResult{Usage: totalUsage.ToModelUsage()}, nil
}
