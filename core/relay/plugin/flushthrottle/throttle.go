// Package flushthrottle holds back the Flush calls of a stream response. The
// render helpers flush after every event of a stream, and the events of an
// answer often arrive in bursts: each flush would send them in a write of
// its own, while a dropped flush leaves its data in the buffer of the
// server, which sends it with the next flush that passes or when the
// interval is over. The first flush of a response always passes, so the
// first token is never held back.
package flushthrottle

import (
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/labring/aiproxy/core/relay/adaptor"
	"github.com/labring/aiproxy/core/relay/meta"
	"github.com/labring/aiproxy/core/relay/plugin"
	"github.com/labring/aiproxy/core/relay/plugin/noop"
	"github.com/labring/aiproxy/core/relay/utils"
)

// PluginName is the name the configuration of the plugin is stored under.
const PluginName = "flush-throttle"

const (
	// DefaultInterval is the interval a flush is held back for when the
	// configuration of a model doesn't name one.
	DefaultInterval = 60 * time.Millisecond

	// MinInterval and MaxInterval bound the interval a configuration asks
	// for. Below the minimum a response degrades into its events again;
	// above the maximum, the latency of a lone token gets noticeable.
	MinInterval = 10 * time.Millisecond
	MaxInterval = 1000 * time.Millisecond
)

// Config is the configuration of the plugin for one model. A model without
// a configuration has the plugin enabled with the default interval. Enable
// is a pointer so a configuration that leaves it out keeps the default,
// instead of turning the plugin off with the zero of the type.
type Config struct {
	Enable              *bool  `json:"enable"`
	IntervalMillisecond uint32 `json:"interval_millisecond"`
}

// intervalOf resolves the interval a configuration asks for: zero names the
// default, anything else is clamped into the range the plugin supports.
func intervalOf(cfg Config) time.Duration {
	if cfg.IntervalMillisecond == 0 {
		return DefaultInterval
	}

	interval := time.Duration(cfg.IntervalMillisecond) * time.Millisecond

	return min(max(interval, MinInterval), MaxInterval)
}

var _ plugin.Plugin = (*Throttle)(nil)

// Throttle implements the hold-back of Flush calls described in the package
// comment.
type Throttle struct {
	noop.Noop

	configCache utils.PluginConfigCache[Config]
}

// NewFlushThrottlePlugin creates the flush throttle plugin.
func NewFlushThrottlePlugin() plugin.Plugin {
	return &Throttle{}
}

func (t *Throttle) DoResponse(
	meta *meta.Meta,
	store adaptor.Store,
	c *gin.Context,
	resp *http.Response,
	do adaptor.DoResponse,
) (adaptor.DoResponseResult, adaptor.Error) {
	interval, enabled := t.intervalFor(meta)
	if !enabled {
		return do.DoResponse(meta, store, c, resp)
	}

	rawWriter := c.Writer

	throttle := &flushThrottle{
		ResponseWriter: rawWriter,
		interval:       interval,
	}

	c.Writer = throttle

	defer func() {
		throttle.stop()

		c.Writer = rawWriter
	}()

	return do.DoResponse(meta, store, c, resp)
}

// intervalFor resolves the interval of a request and whether the plugin is
// on for it. A model without a configuration, and a configuration that
// leaves the plugin out or cannot be read, have the plugin on with the
// default interval.
func (t *Throttle) intervalFor(meta *meta.Meta) (time.Duration, bool) {
	cfg, err := t.configCache.Load(meta, PluginName, Config{})
	if err != nil {
		return DefaultInterval, true
	}

	if cfg.Enable != nil && !*cfg.Enable {
		return 0, false
	}

	return intervalOf(cfg), true
}

// flushThrottle drops a Flush that arrives within the interval of the
// previous one, from the handler of the request or from the timer of a
// held-back flush. A flush that is held back schedules one for the end of the
// interval: when the events of a burst are followed by a long pause,
// whatever they wrote still leaves no later than the interval after it was
// written, not when the next event happens to arrive.
type flushThrottle struct {
	gin.ResponseWriter

	interval time.Duration

	// mu is held for every call to the writer underneath, from the handler
	// of the request or from the timer of a held-back flush: that writer
	// takes one call at a time, and a flush beside a write fails the
	// response with a short write or garbles what it sends.
	mu        sync.Mutex
	lastFlush time.Time
	pending   *time.Timer
	stopped   bool
}

func (w *flushThrottle) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()

	// The clock is read with the lock held, so the time is never older than
	// the last flush it is measured from: a Flush that waited for a
	// held-back flush in flight is held back from that flush on.
	now := time.Now()

	delay := w.interval - now.Sub(w.lastFlush)
	if delay <= 0 {
		w.passLocked(now)

		return
	}

	if w.pending == nil {
		w.pending = time.AfterFunc(delay, w.flushPending)
	}
}

// Write takes the lock a flush takes, so a write never comes up beside a
// flush that a held-back one runs from its timer.
func (w *flushThrottle) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.ResponseWriter.Write(b)
}

func (w *flushThrottle) WriteString(s string) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.ResponseWriter.WriteString(s)
}

// flushPending sends what a held-back flush left in the buffer. It runs from
// its own timer, while the handler of the request keeps writing, and takes
// the lock its writes take.
func (w *flushThrottle) flushPending() {
	w.mu.Lock()
	defer w.mu.Unlock()

	// The timer went off just before stop took the lock: the response is
	// over, and its writer may already serve another request.
	if w.stopped {
		return
	}

	// The timer goes off at the moment a Flush of the handler passes again,
	// so the two can come up together. A flush that just passed leaves
	// nothing for the timer to send: what was written after it is held back
	// from that flush on, and a Flush of the handler schedules the timer
	// that sends it.
	now := time.Now()
	if now.Sub(w.lastFlush) < w.interval {
		return
	}

	w.passLocked(now)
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
// request calls it when it returns; the server sends whatever is still in
// the buffer when a response ends.
func (w *flushThrottle) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.stopped = true

	if w.pending != nil {
		w.pending.Stop()
		w.pending = nil
	}
}
