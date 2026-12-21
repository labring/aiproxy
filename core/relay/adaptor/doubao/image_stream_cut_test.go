package doubao_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor/doubao"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type errReader struct {
	data string
	read bool
	err  error
}

func (r *errReader) Read(p []byte) (int, error) {
	if !r.read {
		r.read = true
		n := copy(p, r.data)

		return n, nil
	}

	return 0, r.err
}

func TestImageStreamHandlerCleanEOFAndReadError(t *testing.T) {
	gin.SetMode(gin.TestMode)

	partialEvent := strings.Join([]string{
		"event: image_generation.partial_succeeded",
		`data: {"type":"image_generation.partial_succeeded","image_index":0,"url":"https://example.com/one.png","size":"2048x2048"}`,
		"",
	}, "\n")

	t.Run("cut_mid_stream_clean_eof", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			"/v1/images/generations",
			nil,
		)

		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(partialEvent)),
		}

		_, err := doubao.ImageStreamHandler(&meta.Meta{Mode: mode.ImagesGenerations}, ctx, resp)
		require.Nil(t, err)

		body := recorder.Body.String()
		assert.Contains(t, body, "event: "+relaymodel.ImageStreamEventPartialImage+"\n")
		assert.Contains(t, body, "event: error\n")
		assert.Contains(t, body, `"type":"upstream_error"`)
		assert.Contains(t, body, `"code":"stream_read_error"`)
	})

	t.Run("cut_mid_stream_read_error", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			"/v1/images/generations",
			nil,
		)

		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body: io.NopCloser(&errReader{
				data: partialEvent,
				err:  errors.New("connection reset by peer"),
			}),
		}

		_, err := doubao.ImageStreamHandler(&meta.Meta{Mode: mode.ImagesGenerations}, ctx, resp)
		require.Nil(t, err)

		body := recorder.Body.String()
		assert.Contains(t, body, "event: "+relaymodel.ImageStreamEventPartialImage+"\n")
		assert.Contains(t, body, "event: error\n")
		assert.Contains(t, body, `"type":"upstream_error"`)
		assert.Contains(t, body, "connection reset by peer")
	})

	t.Run("unparsable_frame_counts_as_written", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			"/v1/images/generations",
			nil,
		)

		frame := `{"type":"image_generation.completed","created":"x"}`
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader(
				"data: " + frame + "\n\ndata: [DONE]\n\n",
			)),
		}

		_, err := doubao.ImageStreamHandler(&meta.Meta{Mode: mode.ImagesGenerations}, ctx, resp)
		require.Nil(t, err)

		body := recorder.Body.String()
		assert.Contains(t, body, frame)
		assert.NotContains(t, body, "event: error\n")
	})

	t.Run("empty_stream_returns_error", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			"/v1/images/generations",
			nil,
		)

		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}

		_, err := doubao.ImageStreamHandler(&meta.Meta{Mode: mode.ImagesGenerations}, ctx, resp)
		require.NotNil(t, err)
	})

	t.Run("completed_without_done_succeeds", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			"/v1/images/generations",
			nil,
		)

		stream := partialEvent + strings.Join([]string{
			"event: " + relaymodel.ImageStreamEventCompleted,
			`data: {"type":"` + relaymodel.ImageStreamEventCompleted + `"}`,
			"",
		}, "\n")

		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(stream)),
		}

		_, err := doubao.ImageStreamHandler(&meta.Meta{Mode: mode.ImagesGenerations}, ctx, resp)
		require.Nil(t, err)

		body := recorder.Body.String()
		assert.Contains(t, body, "event: "+relaymodel.ImageStreamEventCompleted+"\n")
		assert.NotContains(t, body, "event: error\n")
	})

	t.Run("done_without_completed_succeeds", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			"/v1/images/generations",
			nil,
		)

		stream := partialEvent + "data: [DONE]\n\n"

		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(stream)),
		}

		_, err := doubao.ImageStreamHandler(&meta.Meta{Mode: mode.ImagesGenerations}, ctx, resp)
		require.Nil(t, err)

		body := recorder.Body.String()
		assert.Contains(t, body, "event: "+relaymodel.ImageStreamEventPartialImage+"\n")
		assert.NotContains(t, body, "event: error\n")
	})

	completedEvent := strings.Join([]string{
		"event: " + relaymodel.ImageStreamEventCompleted,
		`data: {"type":"` + relaymodel.ImageStreamEventCompleted + `"}`,
		"",
	}, "\n")

	run := func(t *testing.T, body io.Reader) string {
		t.Helper()

		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequestWithContext(
			context.Background(),
			http.MethodPost,
			"/v1/images/generations",
			nil,
		)

		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       io.NopCloser(body),
		}

		_, err := doubao.ImageStreamHandler(&meta.Meta{Mode: mode.ImagesGenerations}, ctx, resp)
		require.Nil(t, err)

		return recorder.Body.String()
	}

	t.Run("partial_failed_then_clean_eof", func(t *testing.T) {
		body := run(t, strings.NewReader(
			`data: {"type":"image_generation.partial_failed","image_index":0,"error":{"code":"OutputImageSensitiveContentDetected","message":"blocked"}}`+
				"\n\n",
		))

		assert.Contains(t, body, `"code":"stream_read_error"`)
	})

	t.Run("read_error_after_completed_succeeds", func(t *testing.T) {
		body := run(t, &errReader{
			data: partialEvent + completedEvent,
			err:  errors.New("connection reset by peer"),
		})

		assert.Contains(t, body, "event: "+relaymodel.ImageStreamEventCompleted+"\n")
		assert.NotContains(t, body, "event: error\n")
	})
}
