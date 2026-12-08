package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/common"
	"github.com/labring/aiproxy/core/common/conv"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	relaymodel "github.com/labring/aiproxy/core/relay/model"
	log "github.com/sirupsen/logrus"
)

const (
	// 0.5MB
	maxBufferSize = 512 * 1024
)

type responseWriter struct {
	gin.ResponseWriter
	body        *bytes.Buffer
	bodyLimit   int
	firstByteAt time.Time
}

func (rw *responseWriter) Write(b []byte) (int, error) {
	if rw.firstByteAt.IsZero() {
		rw.firstByteAt = time.Now()
	}

	if rw.body != nil && rw.bodyLimit > rw.body.Len() {
		remain := min(rw.bodyLimit-rw.body.Len(), len(b))

		if remain > 0 {
			rw.body.Write(b[:remain])
		}
	}

	return rw.ResponseWriter.Write(b)
}

func (rw *responseWriter) WriteString(s string) (int, error) {
	return rw.Write(conv.StringToBytes(s))
}

var bufferPool = sync.Pool{
	New: func() any {
		return new(bytes.Buffer)
	},
}

// getBuffer returns a buffer that holds size bytes without growing.
func getBuffer(size int) *bytes.Buffer {
	v, ok := bufferPool.Get().(*bytes.Buffer)
	if !ok {
		panic(fmt.Sprintf("buffer type error: %T, %v", v, v))
	}

	if v.Cap() < size {
		return bytes.NewBuffer(make([]byte, 0, size))
	}

	return v
}

func putBuffer(buf *bytes.Buffer) {
	buf.Reset()

	if buf.Cap() > maxBufferSize {
		return
	}

	bufferPool.Put(buf)
}

type BodyDetail struct {
	RequestBody  string
	ResponseBody string
	FirstByteAt  time.Time
}

type BodyDetailOption struct {
	IncludeRequestBody  bool
	IncludeResponseBody bool
	MaxRequestBodySize  int64
	MaxResponseBodySize int64
}

func DoHelper(
	a adaptor.Adaptor,
	c *gin.Context,
	meta *meta.Meta,
	store adaptor.Store,
	opts ...BodyDetailOption,
) (
	adaptor.DoResponseResult,
	*BodyDetail,
	adaptor.Error,
) {
	detail := BodyDetail{}
	detailOption := mergeBodyDetailOptions(opts...)

	if requestBody, err := requestBodyDetail(c, detailOption); err != nil {
		common.GetLogger(c).Warnf("get request body detail failed: %v", err)
	} else {
		detail.RequestBody = requestBody
	}

	// donot use c.Request.Context() because it will be canceled by the client
	ctx := context.Background()

	resp, err := prepareAndDoRequest(ctx, a, c, meta, store)
	if err != nil {
		return adaptor.DoResponseResult{}, &detail, err
	}

	if resp == nil {
		relayErr := relaymodel.WrapperErrorWithMessage(
			meta.Mode,
			http.StatusInternalServerError,
			"response is nil",
		)
		respBody, _ := relayErr.MarshalJSON()
		detail.ResponseBody = conv.BytesToString(respBody)

		return adaptor.DoResponseResult{}, &detail, relayErr
	}

	if resp.Body != nil {
		defer resp.Body.Close()
	}

	result, relayErr := handleResponse(a, c, meta, store, resp, &detail, detailOption)
	if relayErr != nil {
		return adaptor.DoResponseResult{}, &detail, relayErr
	}

	log := common.GetLogger(c)
	updateUsageMetrics(result, log)

	if result.UpstreamID != "" {
		log.Data["upstream_id"] = result.UpstreamID
	}

	if !detail.FirstByteAt.IsZero() {
		ttfb := detail.FirstByteAt.Sub(meta.RequestAt)
		log.Data["ttfb"] = common.TruncateDuration(ttfb).String()
	}

	return result, &detail, nil
}

func prepareAndDoRequest(
	ctx context.Context,
	a adaptor.Adaptor,
	c *gin.Context,
	meta *meta.Meta,
	store adaptor.Store,
) (*http.Response, adaptor.Error) {
	log := common.GetLogger(c)

	convertResult, err := a.ConvertRequest(meta, store, c.Request)
	if err != nil {
		return nil, mapRequestError(meta, err, http.StatusBadRequest, "convert request failed")
	}

	var req *http.Request
	defer func() {
		if req != nil {
			if req.Body != nil {
				_ = req.Body.Close()
				req.Body = http.NoBody
			}

			req.GetBody = nil

			return
		}

		closeRequestReader(convertResult.Body)
	}()

	if meta.Channel.BaseURL == "" {
		meta.Channel.BaseURL = a.DefaultBaseURL()
	}

	fullRequestURL, err := a.GetRequestURL(meta, store, c)
	if err != nil {
		return nil, relaymodel.WrapperErrorWithMessage(
			meta.Mode,
			http.StatusBadRequest,
			"get request url failed: "+err.Error(),
		)
	}

	log.Debugf("request url: %s %s", fullRequestURL.Method, fullRequestURL.URL)

	req, err = http.NewRequestWithContext(
		ctx,
		fullRequestURL.Method,
		fullRequestURL.URL,
		convertResult.Body,
	)
	if err != nil {
		return nil, relaymodel.WrapperErrorWithMessage(
			meta.Mode,
			http.StatusBadRequest,
			"new request failed: "+err.Error(),
		)
	}

	if err := setupRequestHeader(a, c, meta, store, req, convertResult.Header); err != nil {
		return nil, err
	}

	return doRequest(a, c, meta, store, req)
}

func closeRequestReader(r io.Reader) {
	if closer, ok := r.(io.Closer); ok {
		_ = closer.Close()
	}
}

func mapRequestError(
	meta *meta.Meta,
	err error,
	fallbackStatusCode int,
	fallbackMessage string,
) adaptor.Error {
	if adaptorErr, ok := errors.AsType[adaptor.Error](err); ok {
		return adaptorErr
	}

	if errors.Is(err, context.Canceled) {
		return relaymodel.WrapperErrorWithMessage(
			meta.Mode,
			http.StatusBadRequest,
			"request canceled by client: "+err.Error(),
		)
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return relaymodel.WrapperErrorWithMessage(
			meta.Mode,
			http.StatusRequestTimeout,
			"timeout with deadline exceeded: "+err.Error(),
		)
	}

	if errors.Is(err, io.EOF) {
		return relaymodel.WrapperErrorWithMessage(
			meta.Mode,
			http.StatusServiceUnavailable,
			"request eof: "+err.Error(),
		)
	}

	if errors.Is(err, io.ErrUnexpectedEOF) {
		return relaymodel.WrapperErrorWithMessage(
			meta.Mode,
			http.StatusInternalServerError,
			"request unexpected eof: "+err.Error(),
		)
	}

	if strings.Contains(err.Error(), "timeout awaiting response headers") {
		return relaymodel.WrapperErrorWithMessage(
			meta.Mode,
			http.StatusRequestTimeout,
			"request timeout: "+err.Error(),
		)
	}

	return relaymodel.WrapperErrorWithMessage(
		meta.Mode,
		fallbackStatusCode,
		fallbackMessage+": "+err.Error(),
	)
}

func setupRequestHeader(
	a adaptor.Adaptor,
	c *gin.Context,
	meta *meta.Meta,
	store adaptor.Store,
	req *http.Request,
	header http.Header,
) adaptor.Error {
	maps.Copy(req.Header, header)

	if err := a.SetupRequestHeader(meta, store, c, req); err != nil {
		return relaymodel.WrapperErrorWithMessage(
			meta.Mode,
			http.StatusInternalServerError,
			"setup request header failed: "+err.Error(),
		)
	}

	return nil
}

func doRequest(
	a adaptor.Adaptor,
	c *gin.Context,
	meta *meta.Meta,
	store adaptor.Store,
	req *http.Request,
) (*http.Response, adaptor.Error) {
	resp, err := a.DoRequest(meta, store, c, req)
	if err != nil {
		return nil, mapRequestError(meta, err, http.StatusInternalServerError, "request error")
	}

	return resp, nil
}

func handleResponse(
	a adaptor.Adaptor,
	c *gin.Context,
	meta *meta.Meta,
	store adaptor.Store,
	resp *http.Response,
	detail *BodyDetail,
	opt BodyDetailOption,
) (adaptor.DoResponseResult, adaptor.Error) {
	var (
		buf       *bytes.Buffer
		bodyLimit int
	)

	bodyLimit = responseBodyCaptureLimit(opt)

	if bodyLimit > 0 {
		buf = getBuffer(bodyLimit)
		defer putBuffer(buf)
	}

	// flushThrottle drops a Flush that arrives within the interval of the
	// previous one. The render helpers flush after every event of a stream,
	// and a burst of events would otherwise cost a write syscall each; a
	// dropped flush leaves its data in the buffer of the server, which sends
	// it with the next flush or when the handler returns. The first flush of
	// a response always passes, so the first token is never held back.
	rawWriter := c.Writer
	throttle := &flushThrottle{ResponseWriter: rawWriter}
	rw := &responseWriter{
		ResponseWriter: throttle,
		body:           buf,
		bodyLimit:      bodyLimit,
	}

	defer func() {
		throttle.stop()

		c.Writer = rawWriter
		detail.FirstByteAt = rw.firstByteAt
	}()

	c.Writer = rw

	result, relayErr := a.DoResponse(meta, store, c, resp)
	if relayErr != nil && opt.IncludeResponseBody && opt.MaxResponseBodySize >= 0 {
		respBody, _ := relayErr.MarshalJSON()
		detail.ResponseBody = responseBodyDetail(respBody, opt.MaxResponseBodySize)
	} else if rw.body != nil {
		detail.ResponseBody = capturedResponseBodyDetail(rw.body.Bytes(), opt.MaxResponseBodySize)
	}

	if result.UpstreamID == "" && resp != nil && resp.Header != nil &&
		resp.Header.Get("X-Request-ID") != "" {
		result.UpstreamID = resp.Header.Get("X-Request-ID")
	}

	return result, relayErr
}

func mergeBodyDetailOptions(opts ...BodyDetailOption) BodyDetailOption {
	if len(opts) == 0 {
		return BodyDetailOption{}
	}

	return opts[0]
}

func requestBodyDetail(c *gin.Context, opt BodyDetailOption) (string, error) {
	if !opt.IncludeRequestBody ||
		opt.MaxRequestBodySize < 0 ||
		c == nil ||
		c.Request == nil ||
		!common.IsJSONContentType(c.GetHeader("Content-Type")) {
		return "", nil
	}

	body, err := common.GetRequestBodyReusable(c.Request)
	if err != nil {
		return "", err
	}

	return bodyDetailFromBytes(body, opt.MaxRequestBodySize), nil
}

func bodyDetailFromBytes(body []byte, maxSize int64) string {
	if !utf8.Valid(body) {
		return ""
	}

	return limitBodyDetailString(string(limitBodyDetailBytes(body, maxSize)))
}

func responseBodyDetail(body []byte, maxSize int64) string {
	return bodyDetailFromBytes(body, maxSize)
}

func capturedResponseBodyDetail(body []byte, maxSize int64) string {
	if maxSize == 0 || int64(len(body)) <= maxSize {
		if !utf8.Valid(body) {
			return ""
		}

		return conv.BytesToString(body)
	}

	return limitBodyDetailString(conv.BytesToString(limitBodyDetailBytes(body, maxSize)))
}

func limitBodyDetailString(body string) string {
	for len(body) > 0 && !utf8.ValidString(body) {
		body = body[:len(body)-1]
	}

	return body
}

func limitBodyDetailBytes(body []byte, maxSize int64) []byte {
	if maxSize == 0 || int64(len(body)) <= maxSize {
		return body
	}

	return body[:min(len(body), int(maxSize)+1)]
}

func responseBodyCaptureLimit(opt BodyDetailOption) int {
	if !opt.IncludeResponseBody || opt.MaxResponseBodySize < 0 {
		return 0
	}

	if opt.MaxResponseBodySize == 0 {
		return maxBufferSize
	}

	if opt.MaxResponseBodySize >= int64(maxBufferSize) {
		return maxBufferSize
	}

	return int(opt.MaxResponseBodySize + 1)
}

func updateUsageMetrics(result adaptor.DoResponseResult, log *log.Entry) {
	usage := result.Usage
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	}

	usageContext := result.UsageContext
	if usageContext.Resolution != "" {
		log.Data["resolution"] = usageContext.Resolution
	}

	if usageContext.NativeResolution != "" {
		log.Data["native_resolution"] = usageContext.NativeResolution
	}

	if usageContext.Quality != "" {
		log.Data["quality"] = usageContext.Quality
	}

	if usageContext.ServiceTier != "" {
		log.Data["service_tier"] = usageContext.ServiceTier
	}

	if usage.InputTokens > 0 {
		log.Data["t_input"] = usage.InputTokens
	}

	if usage.ImageInputTokens > 0 {
		log.Data["t_image_input"] = usage.ImageInputTokens
	}

	if usage.AudioInputTokens > 0 {
		log.Data["t_audio_input"] = usage.AudioInputTokens
	}

	if usage.VideoInputTokens > 0 {
		log.Data["t_video_input"] = usage.VideoInputTokens
	}

	if usage.OutputTokens > 0 {
		log.Data["t_output"] = usage.OutputTokens
	}

	if usage.ImageOutputTokens > 0 {
		log.Data["t_image_output"] = usage.ImageOutputTokens
	}

	if usage.AudioOutputTokens > 0 {
		log.Data["t_audio_output"] = usage.AudioOutputTokens
	}

	if usage.TotalTokens > 0 {
		log.Data["t_total"] = usage.TotalTokens
	}

	if usage.CachedTokens > 0 {
		log.Data["t_cached"] = usage.CachedTokens
	}

	if usage.CacheCreationTokens > 0 {
		log.Data["t_cache_creation"] = usage.CacheCreationTokens
	}

	if usage.ReasoningTokens > 0 {
		log.Data["t_reason"] = usage.ReasoningTokens
	}

	if usage.WebSearchCount > 0 {
		log.Data["t_websearch"] = usage.WebSearchCount
	}

	if result.AsyncUsage {
		log.Data["async_usage"] = true
	}
}
