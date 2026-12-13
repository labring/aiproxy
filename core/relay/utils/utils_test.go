package utils_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/labring/aiproxy/core/relay/utils"
	"github.com/smartystreets/goconvey/convey"
)

func TestIsStreamResponseWithHeader(t *testing.T) {
	convey.Convey("IsStreamResponseWithHeader", t, func() {
		convey.Convey("should return true for text/event-stream", func() {
			header := http.Header{}
			header.Set("Content-Type", "text/event-stream")
			convey.So(utils.IsStreamResponseWithHeader(header), convey.ShouldBeTrue)
		})

		convey.Convey("should return true for application/x-ndjson", func() {
			header := http.Header{}
			header.Set("Content-Type", "application/x-ndjson")
			convey.So(utils.IsStreamResponseWithHeader(header), convey.ShouldBeTrue)
		})

		convey.Convey("should return false for application/json", func() {
			header := http.Header{}
			header.Set("Content-Type", "application/json")
			convey.So(utils.IsStreamResponseWithHeader(header), convey.ShouldBeFalse)
		})

		convey.Convey("should return false for empty content type", func() {
			header := http.Header{}
			convey.So(utils.IsStreamResponseWithHeader(header), convey.ShouldBeFalse)
		})
	})
}

// readSizer records the size of every buffer a scanner offers its reader.
type readSizer struct {
	io.Reader
	sizes []int
}

func (r *readSizer) Read(p []byte) (int, error) {
	r.sizes = append(r.sizes, len(p))

	return r.Reader.Read(p)
}

func TestNewStreamScannerBufferSize(t *testing.T) {
	newLine := func() *bytes.Reader {
		return bytes.NewReader(append(bytes.Repeat([]byte("x"), 100), '\n'))
	}

	convey.Convey("NewStreamScanner should start with a small buffer", t, func() {
		convey.Convey("regular models", func() {
			sizer := &readSizer{Reader: newLine()}
			scanner := utils.NewStreamScanner(sizer)

			convey.So(scanner.Scan(), convey.ShouldBeTrue)
			convey.So(sizer.sizes, convey.ShouldResemble, []int{utils.ScannerBufferSize})
		})

		convey.Convey("multimodal models", func() {
			sizer := &readSizer{Reader: newLine()}
			scanner := utils.NewStreamScanner(sizer, "gpt-image-1")

			convey.So(scanner.Scan(), convey.ShouldBeTrue)
			convey.So(sizer.sizes, convey.ShouldResemble, []int{utils.MultimodalScannerBufferSize})
		})
	})
}

func TestNewStreamScannerAllowsImageSizedLineForAnyMappedModel(t *testing.T) {
	convey.Convey(
		"NewStreamScanner should allow multimodal sized lines when origin or actual model is multimodal",
		t,
		func() {
			largeLine := bytes.Repeat([]byte("x"), utils.MaxScannerBufferSize+1)
			lineLength := len(largeLine)
			largeLine = append(largeLine, '\n')

			scanner := utils.NewStreamScanner(
				bytes.NewReader(largeLine),
				"gpt-image-1",
				"mapped-chat-model",
			)

			convey.So(scanner.Scan(), convey.ShouldBeTrue)
			convey.So(len(scanner.Bytes()), convey.ShouldEqual, lineLength)
			convey.So(scanner.Err(), convey.ShouldBeNil)
		},
	)
}

func TestNewScannerGrowsBufferForLongLines(t *testing.T) {
	convey.Convey("NewScanner should grow its buffer for long lines", t, func() {
		line := bytes.Repeat([]byte("x"), utils.ScannerBufferSize*64)
		lineLength := len(line)
		line = append(line, '\n')

		scanner := utils.NewScanner(bytes.NewReader(line))

		convey.So(scanner.Scan(), convey.ShouldBeTrue)
		convey.So(len(scanner.Bytes()), convey.ShouldEqual, lineLength)
		convey.So(scanner.Err(), convey.ShouldBeNil)
	})
}

func TestNewStreamScannerRejectsLineOverLimit(t *testing.T) {
	convey.Convey("NewStreamScanner should reject lines over the limit", t, func() {
		convey.Convey("regular models", func() {
			line := bytes.Repeat([]byte("x"), utils.MaxScannerBufferSize+1)
			line = append(line, '\n')

			scanner := utils.NewStreamScanner(bytes.NewReader(line))

			convey.So(scanner.Scan(), convey.ShouldBeFalse)
			convey.So(scanner.Err(), convey.ShouldBeError, bufio.ErrTooLong)
		})

		convey.Convey("multimodal models", func() {
			line := bytes.Repeat([]byte("x"), utils.MaxMultimodalScannerBufferSize+1)
			line = append(line, '\n')

			scanner := utils.NewStreamScanner(bytes.NewReader(line), "gpt-image-1")

			convey.So(scanner.Scan(), convey.ShouldBeFalse)
			convey.So(scanner.Err(), convey.ShouldBeError, bufio.ErrTooLong)
		})
	})
}

func TestDoRequest(t *testing.T) {
	convey.Convey("DoRequest", t, func() {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}))
		defer ts.Close()

		convey.Convey("should make request successfully", func() {
			req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, ts.URL, nil)
			resp, err := utils.DoRequest(req, time.Second)
			convey.So(err, convey.ShouldBeNil)

			defer resp.Body.Close()

			convey.So(resp.StatusCode, convey.ShouldEqual, http.StatusOK)
			body, _ := io.ReadAll(resp.Body)
			convey.So(string(body), convey.ShouldEqual, "ok")
		})
	})
}

func TestDoRequestResponseHeaderTimeout(t *testing.T) {
	convey.Convey("DoRequest should timeout while awaiting response headers", t, func() {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(1500 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}))
		defer ts.Close()

		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, ts.URL, nil)
		start := time.Now()

		resp, err := utils.DoRequest(req, time.Second)
		if resp != nil {
			defer resp.Body.Close()
		}

		elapsed := time.Since(start)

		convey.So(resp, convey.ShouldBeNil)
		convey.So(err, convey.ShouldNotBeNil)

		var urlErr *url.Error
		convey.So(errors.As(err, &urlErr), convey.ShouldBeTrue)
		convey.So(errors.Is(err, context.DeadlineExceeded), convey.ShouldBeTrue)
		convey.So(urlErr.Timeout(), convey.ShouldBeTrue)
		convey.So(
			urlErr.Err.Error(),
			convey.ShouldEqual,
			"net/http: timeout awaiting response headers",
		)

		convey.So(elapsed >= time.Second, convey.ShouldBeTrue)
		convey.So(elapsed < 1400*time.Millisecond, convey.ShouldBeTrue)
	})
}

func TestLoadHTTPClientReuse(t *testing.T) {
	// Compare identity: deep equality walks live transport connection pools
	// and races with requests started by other client tests.
	convey.Convey("LoadHTTPClient reuse", t, func() {
		client1, err := utils.LoadHTTPClientE(time.Second, "")
		convey.So(err, convey.ShouldBeNil)

		client2, err := utils.LoadHTTPClientE(time.Second, "")
		convey.So(err, convey.ShouldBeNil)
		convey.So(client1, convey.ShouldPointTo, client2)

		client3, err := utils.LoadHTTPClientE(time.Second, "http://127.0.0.1:7890")
		convey.So(err, convey.ShouldBeNil)
		convey.So(client3, convey.ShouldNotPointTo, client1)

		client4, err := utils.LoadHTTPClientE(time.Second, "http://127.0.0.1:7890")
		convey.So(err, convey.ShouldBeNil)
		convey.So(client4, convey.ShouldPointTo, client3)

		client5, err := utils.LoadHTTPClientWithTLSConfigE(time.Second, "", true)
		convey.So(err, convey.ShouldBeNil)
		convey.So(client5, convey.ShouldNotPointTo, client1)

		client6, err := utils.LoadHTTPClientWithTLSConfigE(time.Second, "", true)
		convey.So(err, convey.ShouldBeNil)
		convey.So(client6, convey.ShouldPointTo, client5)
	})
}

func TestUnmarshalGeneralOpenAIRequest(t *testing.T) {
	convey.Convey("UnmarshalGeneralOpenAIRequest", t, func() {
		convey.Convey("should unmarshal valid request", func() {
			reqBody := map[string]any{
				"model": "gpt-3.5-turbo",
				"messages": []map[string]string{
					{"role": "user", "content": "hello"},
				},
				"stream": true,
			}
			bodyBytes, err := json.Marshal(reqBody)
			convey.So(err, convey.ShouldBeNil)

			req, _ := http.NewRequestWithContext(
				context.Background(),
				http.MethodPost,
				"/",
				bytes.NewBuffer(bodyBytes),
			)
			req.Header.Set("Content-Type", "application/json")

			parsedReq, err := utils.UnmarshalGeneralOpenAIRequest(req)
			convey.So(err, convey.ShouldBeNil)
			convey.So(parsedReq.Model, convey.ShouldEqual, "gpt-3.5-turbo")
			convey.So(parsedReq.Stream, convey.ShouldBeTrue)
			convey.So(len(parsedReq.Messages), convey.ShouldEqual, 1)
			convey.So(parsedReq.Messages[0].Role, convey.ShouldEqual, "user")
		})
	})
}

func TestIsMultimodalModel(t *testing.T) {
	convey.Convey("IsMultimodalModel should match models whose stream carries payloads", t, func() {
		for _, name := range []string{
			"gpt-image-1",
			"imagen-3.0-generate-002",
			"gemini-2.5-flash-image",
			"a-video-generation-model",
			"gpt-4o-audio-preview",
			"qwen3-omni-flash",
			"gemini-2.5-flash-preview-tts",
		} {
			convey.So(utils.IsMultimodalModel(name), convey.ShouldBeTrue)
		}

		for _, name := range []string{
			"gpt-4o",
			"claude-sonnet-4",
			"deepseek-chat",
			"qwen-max",
			"whisper-1",
		} {
			convey.So(utils.IsMultimodalModel(name), convey.ShouldBeFalse)
		}
	})
}

func TestNewMultimodalStreamScanner(t *testing.T) {
	convey.Convey("NewMultimodalStreamScanner should start with the multimodal buffer", t, func() {
		sizer := &readSizer{
			Reader: bytes.NewReader(append(bytes.Repeat([]byte("x"), 100), '\n')),
		}
		scanner := utils.NewMultimodalStreamScanner(sizer)

		convey.So(scanner.Scan(), convey.ShouldBeTrue)
		convey.So(
			sizer.sizes,
			convey.ShouldResemble,
			[]int{utils.MultimodalScannerBufferSize},
		)
	})

	convey.Convey(
		"NewMultimodalStreamScanner should allow lines over the regular limit",
		t,
		func() {
			line := bytes.Repeat([]byte("x"), utils.MaxScannerBufferSize+1)
			lineLength := len(line)
			line = append(line, '\n')

			scanner := utils.NewMultimodalStreamScanner(bytes.NewReader(line))

			convey.So(scanner.Scan(), convey.ShouldBeTrue)
			convey.So(len(scanner.Bytes()), convey.ShouldEqual, lineLength)
			convey.So(scanner.Err(), convey.ShouldBeNil)
		},
	)
}
