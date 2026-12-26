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
	r.starting--
	if err == nil {
		if r.active == nil {
			r.active = map[string]logHandler{}
		}
		r.active[id] = h
		for _, event := range r.early[id] {
			r.deliver(id, event)
		}
		delete(r.early, id)
	}
	if r.starting == 0 {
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
	r.mu.Lock()
	defer r.mu.Unlock()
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

func (r *logRouter) route(id string, event any) {
	if _, ok := r.active[id]; ok {
		r.deliver(id, event)
	} else if r.starting > 0 {
		if r.early == nil {
			r.early = map[string][]any{}
		}
		r.early[id] = append(r.early[id], event)
	}
}

func (r *logRouter) deliver(id string, event any) {
	h, ok := r.active[id]
	if !ok {
		return
	}
	switch e := event.(type) {
	case ipc.LogPayload:
		h.line(e)
	case ipc.StreamStatusPayload:
		h.status(e.Status)
	case ipc.StreamEndPayload:
		delete(r.active, id)
		h.end(e.Reason)
	case ipc.StreamErrorPayload:
		message := ""
		if e.Error != nil {
			message = errorText(e.Error)
		}
		h.fail(message)
	}
}
