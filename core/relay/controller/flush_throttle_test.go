//nolint:testpackage
package controller

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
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

// A burst of flushes leaves in one write: the first passes and the ones that
// follow within the interval are held back. Once the interval has passed, the
// next flush passes again.
func TestFlushThrottle(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := &flushThrottle{ResponseWriter: recorder}

	w.Flush()
	w.Flush()
	w.Flush()
	assert.Equal(t, 1, recorder.flushes)

	// The held-back flushes leave when their interval is over.
	time.Sleep(flushInterval + 10*time.Millisecond)
	assert.Equal(t, 2, recorder.flushes)

	time.Sleep(flushInterval)

	w.Flush()
	assert.Equal(t, 3, recorder.flushes)
}

// Every response gets a throttle of its own, so one response never holds the
// flush of another back.
func TestFlushThrottlePerResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := &flushThrottle{ResponseWriter: recorder}

	w.Flush()

	other := &flushThrottle{ResponseWriter: recorder}
	other.Flush()

	assert.Equal(t, 2, recorder.flushes)
}

// Whatever a held-back flush left in the buffer leaves no later than the
// interval after it was written, even when no event follows it.
func TestFlushThrottleFlushesPendingWithoutFurtherEvents(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := &flushThrottle{ResponseWriter: recorder}

	w.Flush()
	assert.Equal(t, 1, recorder.flushes)

	w.Flush()
	assert.Equal(t, 1, recorder.flushes)

	time.Sleep(flushInterval + 10*time.Millisecond)
	assert.Equal(t, 2, recorder.flushes)
}

// The handler of the request cancels the scheduled flush when it returns.
func TestFlushThrottleStop(t *testing.T) {
	gin.SetMode(gin.TestMode)

	recorder := newFlushRecorder()
	w := &flushThrottle{ResponseWriter: recorder}

	w.Flush()
	w.Flush()

	w.stop()

	time.Sleep(flushInterval + 10*time.Millisecond)
	assert.Equal(t, 1, recorder.flushes)
}
