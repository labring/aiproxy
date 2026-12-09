//nolint:testpackage
package flushthrottle

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	coremodel "github.com/labring/aiproxy/core/model"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/mode"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type flushRecorder struct {
	gin.ResponseWriter

	flushes int
}

func (w *flushRecorder) Flush() { w.flushes++ }

func newFlushRecorder() *flushRecorder {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	return &flushRecorder{ResponseWriter: ctx.Writer}
}

func newThrottle(recorder *flushRecorder, interval time.Duration) *flushThrottle {
	return &flushThrottle{
		ResponseWriter: recorder,
		interval:       interval,
	}
}

// A burst of flushes leaves in one write: the first passes and the ones that
// follow within the interval are held back. Once the interval has passed,
// the next flush passes again.
func TestFlushThrottle(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := newThrottle(recorder, DefaultInterval)

	w.Flush()
	w.Flush()
	w.Flush()
	assert.Equal(t, 1, recorder.flushes)

	// The held-back flushes leave when their interval is over.
	time.Sleep(DefaultInterval + 10*time.Millisecond)
	assert.Equal(t, 2, recorder.flushes)

	time.Sleep(DefaultInterval)

	w.Flush()
	assert.Equal(t, 3, recorder.flushes)
}

// Every response gets a throttle of its own, so one response never holds
// the flush of another back.
func TestFlushThrottlePerResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := newThrottle(recorder, DefaultInterval)

	w.Flush()

	other := newThrottle(recorder, DefaultInterval)
	other.Flush()

	assert.Equal(t, 2, recorder.flushes)
}

// Whatever a held-back flush left in the buffer leaves no later than the
// interval after it was written, even when no event follows it.
func TestFlushThrottleFlushesPendingWithoutFurtherEvents(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := newThrottle(recorder, DefaultInterval)

	w.Flush()
	assert.Equal(t, 1, recorder.flushes)

	w.Flush()
	assert.Equal(t, 1, recorder.flushes)

	time.Sleep(DefaultInterval + 10*time.Millisecond)
	assert.Equal(t, 2, recorder.flushes)
}

// The handler of the request cancels the scheduled flush when it returns.
func TestFlushThrottleStop(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := newThrottle(recorder, DefaultInterval)

	w.Flush()
	w.Flush()

	w.stop()

	time.Sleep(DefaultInterval + 10*time.Millisecond)
	assert.Equal(t, 1, recorder.flushes)
}

// A held-back flush leaves at the interval of the throttle, not at the
// default one.
func TestFlushThrottleHoldsBackForItsInterval(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := newThrottle(recorder, MinInterval)

	w.Flush()
	w.Flush()

	time.Sleep(2 * MinInterval)
	assert.Equal(t, 2, recorder.flushes)
}

func TestIntervalOf(t *testing.T) {
	assert.Equal(t, DefaultInterval, intervalOf(Config{}))
	assert.Equal(
		t,
		77*time.Millisecond,
		intervalOf(Config{IntervalMillisecond: 77}),
	)
	assert.Equal(
		t,
		MinInterval,
		intervalOf(Config{IntervalMillisecond: uint32(MinInterval/time.Millisecond) - 1}),
	)
	assert.Equal(
		t,
		MaxInterval,
		intervalOf(Config{IntervalMillisecond: 10 * 1000}),
	)
}

type doResponseStub struct {
	writer gin.ResponseWriter
}

func (s *doResponseStub) DoResponse(
	_ *meta.Meta,
	_ adaptor.Store,
	c *gin.Context,
	_ *http.Response,
) (adaptor.DoResponseResult, adaptor.Error) {
	s.writer = c.Writer

	return adaptor.DoResponseResult{}, nil
}

func newDoResponseTestMeta(config map[string]map[string]any) *meta.Meta {
	return meta.NewMeta(
		nil,
		mode.ChatCompletions,
		"gpt-4.1",
		coremodel.ModelConfig{
			Model:  "gpt-4.1",
			Plugin: config,
		},
	)
}

// The plugin wraps the writer of the response for every request: a model
// without a configuration has the throttle on with the default interval.
func TestDoResponseThrottlesByDefault(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	rawWriter := c.Writer

	stub := &doResponseStub{}

	_, err := NewFlushThrottlePlugin().DoResponse(
		newDoResponseTestMeta(nil),
		nil,
		c,
		nil,
		stub,
	)
	require.NoError(t, err)

	throttle, ok := stub.writer.(*flushThrottle)
	require.True(t, ok)
	assert.Equal(t, DefaultInterval, throttle.interval)

	// The writer of the context is restored when the response is done.
	assert.Equal(t, rawWriter, c.Writer)
}

// A model that turns the plugin off writes its flushes straight through.
func TestDoResponseBypassesDisabledConfig(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	rawWriter := c.Writer

	stub := &doResponseStub{}

	_, err := NewFlushThrottlePlugin().DoResponse(
		newDoResponseTestMeta(map[string]map[string]any{
			PluginName: {"enable": false},
		}),
		nil,
		c,
		nil,
		stub,
	)
	require.NoError(t, err)

	assert.Equal(t, rawWriter, stub.writer)
}

// The interval of a model's configuration lands on the writer, clamped into
// the range the plugin supports.
func TestDoResponseUsesConfiguredInterval(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())

	stub := &doResponseStub{}

	_, err := NewFlushThrottlePlugin().DoResponse(
		newDoResponseTestMeta(map[string]map[string]any{
			PluginName: {"interval_millisecond": 200},
		}),
		nil,
		c,
		nil,
		stub,
	)
	require.NoError(t, err)

	throttle, ok := stub.writer.(*flushThrottle)
	require.True(t, ok)
	assert.Equal(t, 200*time.Millisecond, throttle.interval)
}
