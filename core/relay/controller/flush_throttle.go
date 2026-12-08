package controller

import (
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// flushInterval is how long a Flush of a stream response is held back after
// the previous one. Tokens of an answer often arrive in bursts of several
// events, and each Flush would send them in a write of its own; within this
// interval they leave in the one write of the next flush that passes, or
// when the interval is over. A token is delayed by at most the interval, far
// below what a client renders.
const flushInterval = 60 * time.Millisecond

// flushThrottle implements the hold-back of Flush described on
// flushInterval. A flush that is held back schedules one for the end of the
// interval: when the events of a burst are followed by a long pause, whatever
// they wrote still leaves no later than the interval after it was written,
// not when the next event happens to arrive.
type flushThrottle struct {
	gin.ResponseWriter

	mu        sync.Mutex
	lastFlush time.Time
	pending   *time.Timer
}

func (w *flushThrottle) Flush() {
	now := time.Now()

	w.mu.Lock()
	defer w.mu.Unlock()

	delay := flushInterval - now.Sub(w.lastFlush)
	if delay <= 0 {
		w.passLocked(now)

		return
	}

	if w.pending == nil {
		w.pending = time.AfterFunc(delay, w.flushPending)
	}
}

// flushPending sends what a held-back flush left in the buffer. It runs from
// its own timer, while the handler of the request keeps writing: the writer
// of the server serializes a flush against the writes beside it.
func (w *flushThrottle) flushPending() {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.passLocked(time.Now())
}

func (w *flushThrottle) passLocked(now time.Time) {
	if w.pending != nil {
		w.pending.Stop()
		w.pending = nil
	}

	w.lastFlush = now
	w.ResponseWriter.Flush()
}

// stop cancels the flush a held-back flush scheduled. The handler of the
// request calls it when it returns; the server sends whatever is still in the
// buffer when a response ends.
func (w *flushThrottle) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.pending != nil {
		w.pending.Stop()
		w.pending = nil
	}
}
