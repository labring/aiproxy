//nolint:testpackage
package flushthrottle

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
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

	// flushes is counted from the timer of a held-back flush, beside the
	// goroutine of the test.
	flushes atomic.Int64
}

func (w *flushRecorder) Flush() { w.flushes.Add(1) }

func (w *flushRecorder) flushCount() int {
	return int(w.flushes.Load())
}

func newFlushRecorder() *flushRecorder {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	return &flushRecorder{ResponseWriter: ctx.Writer}
}

func newThrottle(recorder gin.ResponseWriter, interval time.Duration) *flushThrottle {
	return &flushThrottle{
		ResponseWriter: recorder,
		interval:       interval,
	}
}

// flushGateRecorder holds its second flush open until it is released, and
// reports a write that comes up while that flush is open.
type flushGateRecorder struct {
	gin.ResponseWriter

	started chan struct{}
	release chan struct{}

	mu      sync.Mutex
	flushes int
	inFlush bool
	overlap bool
}

func newFlushGateRecorder() *flushGateRecorder {
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())

	return &flushGateRecorder{
		ResponseWriter: ctx.Writer,
		started:        make(chan struct{}),
		release:        make(chan struct{}),
	}
}

func (w *flushGateRecorder) setInFlush(inFlush bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.inFlush = inFlush
}

func (w *flushGateRecorder) Flush() {
	w.mu.Lock()
	w.flushes++
	gated := w.flushes == 2
	w.mu.Unlock()

	if !gated {
		return
	}

	w.setInFlush(true)
	close(w.started)
	<-w.release

	w.setInFlush(false)
}

func (w *flushGateRecorder) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.inFlush {
		w.overlap = true
	}

	return len(b), nil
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
	assert.Equal(t, 1, recorder.flushCount())

	// The held-back flushes leave when their interval is over.
	time.Sleep(DefaultInterval + 10*time.Millisecond)
	assert.Equal(t, 2, recorder.flushCount())

	time.Sleep(DefaultInterval)

	w.Flush()
	assert.Equal(t, 3, recorder.flushCount())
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

	assert.Equal(t, 2, recorder.flushCount())
}

// Whatever a held-back flush left in the buffer leaves no later than the
// interval after it was written, even when no event follows it.
func TestFlushThrottleFlushesPendingWithoutFurtherEvents(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := newThrottle(recorder, DefaultInterval)

	w.Flush()
	assert.Equal(t, 1, recorder.flushCount())

	w.Flush()
	assert.Equal(t, 1, recorder.flushCount())

	time.Sleep(DefaultInterval + 10*time.Millisecond)
	assert.Equal(t, 2, recorder.flushCount())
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
	assert.Equal(t, 1, recorder.flushCount())
}

// A flush whose timer goes off just before the handler returns cannot be
// cancelled any more. It finds the throttle stopped once it takes the lock,
// so nothing touches the writer after the response is over.
func TestFlushThrottleStopHoldsBackFiredTimer(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := newThrottle(recorder, DefaultInterval)

	w.Flush()
	w.Flush()
	w.stop()

	// Long enough after the last flush for the timer of a live throttle to
	// flush: only the stop holds it back.
	w.lastFlush = time.Now().Add(-DefaultInterval)

	w.flushPending()

	assert.Equal(t, 1, recorder.flushCount())
}

// The timer of a held-back flush goes off at the moment a Flush of the
// handler passes again, so the two can come up together. The timer then
// finds a flush that just passed and leaves the buffer to the flushes that
// follow, the way a Flush of the handler would.
func TestFlushThrottleTimerYieldsToAFlushThatJustPassed(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := newThrottle(recorder, DefaultInterval)

	w.Flush()
	w.Flush()

	// The interval is over, and a flush passes before the timer gets to run.
	w.lastFlush = time.Now().Add(-DefaultInterval)
	w.Flush()
	assert.Equal(t, 2, recorder.flushCount())

	w.flushPending()

	assert.Equal(t, 2, recorder.flushCount(), "the timer flushed right after the flush that passed")
}

// What is written after the flush the timer yielded to still leaves: the
// Flush of the handler schedules a timer of its own for it.
func TestFlushThrottleFlushAfterYieldedTimerStillLeaves(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := newThrottle(recorder, DefaultInterval)

	w.Flush()
	w.Flush()

	w.lastFlush = time.Now().Add(-DefaultInterval)
	w.Flush()
	w.flushPending()
	assert.Equal(t, 2, recorder.flushCount())

	_, err := w.WriteString("data: {}\n\n")
	require.NoError(t, err)
	w.Flush()

	time.Sleep(DefaultInterval + 20*time.Millisecond)
	assert.Equal(t, 3, recorder.flushCount())
}

// A held-back flush runs from its own timer, beside the writes of the
// handler. A write that comes up while that flush is in flight waits for it:
// beside it, the writer of the server fails the response with a short write.
func TestFlushThrottleWaitsForPendingFlush(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushGateRecorder()
	w := newThrottle(recorder, MinInterval)

	w.Flush()
	w.Flush()

	<-recorder.started

	type writeOutcome struct {
		n   int
		err error
	}

	written := make(chan writeOutcome, 1)

	const data = "data: {}\n\n"

	go func() {
		n, err := w.WriteString(data)
		written <- writeOutcome{n, err}
	}()

	select {
	case <-written:
		t.Fatal("a write ran while the held-back flush was in flight")
	case <-time.After(20 * time.Millisecond):
	}

	close(recorder.release)

	select {
	case outcome := <-written:
		assert.NoError(t, outcome.err)
		assert.Equal(t, len(data), outcome.n)
	case <-time.After(time.Second):
		t.Fatal("the write did not resume once the flush was over")
	}

	assert.False(t, recorder.overlap, "a write came up beside a flush")

	w.stop()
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
	assert.Equal(t, 2, recorder.flushCount())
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
