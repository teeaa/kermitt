package ui

import (
	"sync"

	"github.com/teeaa/kermitt/pkg/ipc"
)

// logHandler gets what one log stream sends, on the goroutine that reads it.
type logHandler struct {
	line   func(ipc.LogPayload)
	status func(status string)
	end    func(reason string)
	fail   func(message string)
}

// logRouter gives log events to the view that started their stream. It keeps those that arrive before the
// backend has said which ID the new stream has, so that no first lines are lost.
type logRouter struct {
	mu       sync.Mutex
	starting int
	early    map[string][]any
	active   map[string]logHandler
}

// start runs open, which starts a stream, and sends all its events to h.
func (r *logRouter) start(open func() (string, error), h logHandler) (string, error) {
	r.mu.Lock()
	r.starting++
	r.mu.Unlock()
	id, err := open()
	r.mu.Lock()
	defer r.mu.Unlock()
	ended := false
	// What comes meanwhile is kept too, until there is nothing left that must go before it
	for err == nil && len(r.early[id]) > 0 {
		events := r.early[id]
		delete(r.early, id)
		r.mu.Unlock()
		for _, event := range events {
			if !ended {
				ended = h.handle(event)
			}
		}
		r.mu.Lock()
	}
	if err == nil && !ended {
		if r.active == nil {
			r.active = map[string]logHandler{}
		}
		r.active[id] = h
	}
	if r.starting--; r.starting == 0 {
		r.early = nil
	}
	return id, err
}

func (r *logRouter) stop(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.active, id)
}

// event takes a log event and reports whether data was one.
func (r *logRouter) event(data any) bool {
	switch e := data.(type) {
	case []ipc.LogPayload:
		for _, l := range e {
			r.route(l.StreamID, l)
		}
	case ipc.StreamStatusPayload:
		r.route(e.StreamID, e)
	case ipc.StreamEndPayload:
		r.route(e.StreamID, e)
	case ipc.StreamErrorPayload:
		r.route(e.StreamID, e)
	default:
		return false
	}
	return true
}

// route handles an event without holding the lock, as reading a line takes a while. The backend sends the
// events of one stream one after the other, so they stay in order.
func (r *logRouter) route(id string, event any) {
	r.mu.Lock()
	h, ok := r.active[id]
	if !ok && r.starting > 0 {
		if r.early == nil {
			r.early = map[string][]any{}
		}
		r.early[id] = append(r.early[id], event)
		r.early[id] = r.early[id][max(0, len(r.early[id])-maxLogLines):] // a view has no room for more
	}
	r.mu.Unlock()
	if ok && h.handle(event) {
		r.stop(id)
	}
}

// handle reports whether the event was the stream's last.
func (h logHandler) handle(event any) (ended bool) {
	switch e := event.(type) {
	case ipc.LogPayload:
		h.line(e)
	case ipc.StreamStatusPayload:
		h.status(e.Status)
	case ipc.StreamEndPayload:
		h.end(e.Reason)
		return true
	case ipc.StreamErrorPayload:
		message := ""
		if e.Error != nil {
			message = errorText(e.Error)
		}
		h.fail(message)
	}
	return false
}
