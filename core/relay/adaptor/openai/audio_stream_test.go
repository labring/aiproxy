package openai_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/adaptor/openai"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// audioStream holds the events of a speech or a transcription stream.
type audioStream struct {
	// delta is the event that carries a piece of output.
	delta string
	// done is the event that ends the answer.
	done string
	// sentDone marks the done event the client receives.
	sentDone string
	// output is what the delta carries.
	output string
	// doneUsage is the usage the stream is counted for once it is done, and
	// cutUsage the one it is counted for when it is cut after its delta.
	doneUsage model.Usage
	cutUsage  model.Usage
}

// transcriptionUsage is the usage a transcript of the delta is counted for:
// the request and the text.
var transcriptionUsage = func() model.Usage {
	tokens := model.ZeroNullInt64(openai.CountTokenText("Hel", "m"))

	return model.Usage{InputTokens: 7, OutputTokens: tokens, TotalTokens: 7 + tokens}
}()

var audioStreams = struct {
	speech        audioStream
	transcription audioStream
}{
	speech: audioStream{
		delta:    "data: {\"type\":\"speech.audio.delta\",\"audio\":\"QUJD\"}\n\n",
		done:     "data: {\"type\":\"speech.audio.done\",\"usage\":{\"input_tokens\":3,\"output_tokens\":0,\"total_tokens\":3}}\n\n",
		sentDone: `"type":"speech.audio.done"`,
		output:   "QUJD",

		// Speech is counted for its input only: the one the upstream reports,
		// or else the one counted from the request.
		doneUsage: model.Usage{InputTokens: 3, TotalTokens: 3},
		cutUsage:  model.Usage{InputTokens: 7, TotalTokens: 7},
	},
	transcription: audioStream{
		delta:     "data: {\"type\":\"transcript.text.delta\",\"delta\":\"Hel\"}\n\n",
		done:      "data: {\"type\":\"transcript.text.done\",\"text\":\"Hel\"}\n\n",
		sentDone:  `"type":"transcript.text.done"`,
		output:    "Hel",
		doneUsage: transcriptionUsage,
		cutUsage:  transcriptionUsage,
	},
}

// audioStreamHandlers holds the handlers of a speech stream and of a
// transcription stream.
var audioStreamHandlers = []struct {
	name    string
	handler openAIStreamHandler
	m       mode.Mode
	stream  audioStream
}{
	{
		name:    "speech",
		handler: openai.TTSHandler,
		m:       mode.AudioSpeech,
		stream:  audioStreams.speech,
	},
	{
		name:    "transcription",
		handler: openai.STTHandler,
		m:       mode.AudioTranscription,
		stream:  audioStreams.transcription,
	},
}

// runAudioStream answers a stream request like an upstream that sends the body
// and then fails with readErr, when it is set.
func runAudioStream(
	t *testing.T,
	handler openAIStreamHandler,
	m mode.Mode,
	body string,
	readErr error,
) (*httptest.ResponseRecorder, adaptor.DoResponseResult, adaptor.Error) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	var reader io.Reader = strings.NewReader(body)
	if readErr != nil {
		reader = io.MultiReader(reader, iotest.ErrReader(readErr))
	}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/audio", nil)

	result, err := handler(&meta.Meta{
		Mode:         m,
		OriginModel:  "m",
		ActualModel:  "m",
		RequestUsage: model.Usage{InputTokens: 7},
	}, c, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}},
		Body:       io.NopCloser(reader),
	})

	return w, result, err
}

func TestAudioStreamHandlersReturnErrorForStreamWithoutEvent(t *testing.T) {
	for _, h := range audioStreamHandlers {
		for _, tc := range streamsWithoutEvent {
			t.Run(h.name+" "+tc.name, func(t *testing.T) {
				w, _, err := runAudioStream(t, h.handler, h.m, tc.body, nil)
				require.Error(t, err)
				assert.Equal(t, http.StatusBadGateway, err.StatusCode())
				assert.Contains(t, err.Error(), "upstream returned an empty stream")
				assert.Empty(t, w.Body.String())
			})
		}

		t.Run(h.name+" read error before any event", func(t *testing.T) {
			w, _, err := runAudioStream(t, h.handler, h.m, "", io.ErrUnexpectedEOF)
			require.Error(t, err)
			assert.Equal(t, http.StatusBadGateway, err.StatusCode())
			assert.Contains(t, err.Error(), io.ErrUnexpectedEOF.Error())
			assert.Empty(t, w.Body.String())
		})
	}
}

func TestAudioStreamHandlersForwardReadErrorAfterOutput(t *testing.T) {
	for _, h := range audioStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			w, result, err := runAudioStream(
				t, h.handler, h.m, h.stream.delta, io.ErrUnexpectedEOF,
			)
			require.NoError(t, err)

			out := w.Body.String()
			assert.Contains(t, out, h.stream.output)
			assert.Contains(t, out, `"error"`)
			assert.Contains(t, out, io.ErrUnexpectedEOF.Error())

			// The stream is not ended as a success.
			assert.NotContains(t, out, h.stream.sentDone)
			assert.NotContains(t, out, "[DONE]")

			// The speech or the transcript received is counted.
			assert.Equal(t, h.stream.cutUsage, result.Usage)
		})
	}
}

func TestAudioStreamHandlersIgnoreReadErrorAfterDone(t *testing.T) {
	for _, h := range audioStreamHandlers {
		t.Run(h.name, func(t *testing.T) {
			w, result, err := runAudioStream(
				t, h.handler, h.m, h.stream.delta+h.stream.done, io.ErrUnexpectedEOF,
			)
			require.NoError(t, err)

			out := w.Body.String()
			assert.Contains(t, out, h.stream.output)
			assert.Contains(t, out, h.stream.sentDone)
			assert.Contains(t, out, "[DONE]")
			assert.NotContains(t, out, io.ErrUnexpectedEOF.Error())

			assert.Equal(t, h.stream.doneUsage, result.Usage)
		})
	}
}

func TestAudioStreamHandlersCleanEOF(t *testing.T) {
	for _, h := range audioStreamHandlers {
		for _, tc := range []struct {
			name     string
			body     string
			complete bool
			wantDone bool
			usage    model.Usage
		}{
			{
				name:  "cut mid answer",
				body:  h.stream.delta,
				usage: h.stream.cutUsage,
			},
			{
				name:     "done event without [DONE]",
				body:     h.stream.delta + h.stream.done,
				complete: true,
				wantDone: true,
				usage:    h.stream.doneUsage,
			},
			{
				name:     "[DONE] without done event",
				body:     h.stream.delta + "data: [DONE]\n\n",
				complete: true,
				usage:    h.stream.cutUsage,
			},
		} {
			t.Run(h.name+" "+tc.name, func(t *testing.T) {
				w, result, err := runAudioStream(t, h.handler, h.m, tc.body, nil)
				require.NoError(t, err)

				out := w.Body.String()
				assert.Contains(t, out, h.stream.output)
				assert.Equal(t, tc.usage, result.Usage)

				if tc.complete {
					assert.Contains(t, out, "data: [DONE]")
					assert.NotContains(t, out, `"error"`)

					if tc.wantDone {
						assert.Contains(t, out, h.stream.sentDone)
					}
				} else {
					// The stream ends the way the upstream ended it: with no
					// completion event, and with no error the upstream did not
					// send.
					assert.NotContains(t, out, `"error"`)
					assert.NotContains(t, out, h.stream.sentDone)
					assert.NotContains(t, out, "data: [DONE]")
				}
			})
		}
	}
}
