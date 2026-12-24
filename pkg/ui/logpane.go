package ui

import (
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

const (
	maxStreams  = 25 // how many pods one log view follows at once
	maxLogLines = 10000
	drainEvery  = 60 * time.Millisecond

	timestampsKey = "kermitt:log-show-timestamps"
	wrapKey       = "kermitt:log-wrap-lines"
)

var streamColors = []uint32{0x38bdf8, 0x34d399, 0xfbbf24, 0xa78bfa, 0xf472b6, 0x2dd4bf, 0xfb923c, 0xc084fc, 0x4ade80, 0x60a5fa, 0xe879f9, 0xf87171}

// colorFor gives a pod the same colour every time.
func colorFor(pod string) uint32 {
	var h int32
	for _, c := range utf16.Encode([]rune(pod)) {
		h = h<<5 - h + int32(c)
	}
	n := int64(h)
	if n < 0 {
		n = -n
	}
	return streamColors[n%int64(len(streamColors))]
}

// podCount says how many of a number of pods are followed.
func podCount(total int) string {
	if total > maxStreams {
		return fmt.Sprintf("%d of %d pods", maxStreams, total)
	}
	return fmt.Sprintf("%d %s", total, plural(total, "pod"))
}

type streamState int

const (
	streamConnecting streamState = iota
	streamLive
	streamEnded
	streamFailed
)

// podStream is the log of one container in a pane.
type podStream struct {
	LogStream
	id    string
	color uint32
	state streamState
	gone  bool // its pod was deleted
}

func (s *podStream) podKey() string { return s.Namespace + "/" + s.Pod }

// streamsTitle names a pane after what it shows.
func streamsTitle(streams []*podStream) string {
	pods := map[string]bool{}
	for _, s := range streams {
		pods[s.podKey()] = true
	}
	switch {
	case len(streams) == 0:
		return "No pods"
	case len(pods) > 1:
		return "Combined (" + podCount(len(pods)) + ")"
	case len(streams) > 1:
		return fmt.Sprintf("%s (%d containers)", streams[0].Pod, len(streams))
	}
	return streams[0].Pod
}

// logPane is a log view: a tab of the drawer, or a window of its own.
type logPane struct {
	w         *win
	context   string // the cluster that its pods are in
	kind      string // "Pod", "Combined" or the kind of a workload
	namespace string
	target    string // the name of the pod or workload
	title     string
	renamed   bool
	previous  bool
	span      timeRange
	streams   []*podStream
	hidden    map[string]bool // pods whose lines are not shown
	details   []ipc.ContainerDetail

	lines    []*logLine
	visible  []*logLine
	rules    logRules
	filters  compiledFilters
	text     *logText
	query    *fluidui.Property[string]
	finding  bool   // the search field is open
	problem  string // why a stream does not work
	resolved bool   // a workload's pods are known

	changed func()                              // its title or state is different now
	active  func() bool                         // whether the user is looking at it
	pods    func(func([]ipc.PodSummary, error)) // finds pods that can be added
	popOut  func(LogTarget)                     // opens it in a window; nil if it is in one

	mu         sync.Mutex
	generation int // goes up when the streams are replaced, so that late events of the old ones are dropped
	queue      []*logLine
	draining   bool
}

func newLogPane(w *win, kind, namespace, target, title string) *logPane {
	p := &logPane{
		w: w, kind: kind, namespace: namespace, target: target, title: title, span: timeRanges[0], resolved: true,
		hidden: map[string]bool{}, text: newLogText(w), query: fluidui.NewProperty(""),
		changed: func() {}, active: func() bool { return true },
	}
	p.text.followed = func() { w.redraw("log-bar") }
	return p
}

// add gives the pane another container. start starts it.
func (p *logPane) add(s LogStream, color uint32) *podStream {
	stream := &podStream{LogStream: s, color: color}
	p.streams = append(p.streams, stream)
	return stream
}

func (p *logPane) startAll() {
	for _, s := range p.streams {
		p.start(s, nil)
	}
}

func (p *logPane) start(s *podStream, started func()) {
	p.mu.Lock()
	generation := p.generation
	p.mu.Unlock()
	s.state, s.gone = streamConnecting, false
	request := ipc.LogStreamRequest{
		ContextName: p.context, Namespace: s.Namespace, PodName: s.Pod, ContainerName: s.Container,
		Follow: !p.previous, Previous: p.previous, Timestamps: true,
	}
	if !p.previous {
		request.AllLines = p.span.allLines
		if p.span.sinceSeconds > 0 {
			request.SinceSeconds = &p.span.sinceSeconds
		}
	}
	current := func(do func()) func() {
		return func() {
			if generation == p.generation && slices.Contains(p.streams, s) {
				do()
				p.stateChanged()
			}
		}
	}
	h := logHandler{
		line: func(l ipc.LogPayload) {
			container := l.ContainerName
			if container == "" {
				container = s.Container
			}
			p.enqueue(generation, newLogLine(logLine{
				streamID: l.StreamID, namespace: s.Namespace, pod: s.Pod, container: container,
				timestamp: l.Timestamp, text: l.Line, isStderr: l.IsStderr, color: s.color,
			}))
		},
		end: func(reason string) {
			p.w.post(current(func() {
				if s.state != streamFailed {
					s.state = streamEnded
				}
				if reason == "eof" && !p.previous && !s.gone && p.active() {
					playPodGoneChime(p.w.prefs)
				}
			}))
		},
		fail: func(message string) {
			p.w.post(current(func() { p.failed(s, message) }))
		},
	}
	async(p.w, func() (string, error) {
		return p.w.logs.start(func() (string, error) { return p.w.Bridge.StartLogStream(request) }, h)
	}, func(id string, err error) {
		if generation != p.generation || !slices.Contains(p.streams, s) {
			if err == nil {
				p.stopStream(id)
			}
			return
		}
		if err != nil {
			slog.Error("[LOGS] Could not start a stream", "pod", s.Pod, "error", err)
			p.failed(s, errorText(err))
			p.stateChanged()
			return
		}
		s.id = id
		if s.state == streamConnecting {
			s.state = streamLive
		}
		if started != nil {
			started()
		}
		p.stateChanged()
	})
}

var openingErrorRe = regexp.MustCompile(`(?i)^failed to open log stream(?: for pod [^:]+)?:\s*`)

func (p *logPane) failed(s *podStream, message string) {
	s.state = streamFailed
	message = strings.TrimSpace(openingErrorRe.ReplaceAllString(strings.TrimSpace(message), ""))
	if message == "" {
		message = "An unexpected error occurred while opening the logs."
	}
	if len(p.streams) > 1 {
		message = s.Pod + ": " + message
	}
	p.problem = message
}

func (p *logPane) stopStream(id string) {
	p.w.logs.stop(id)
	go func() {
		if err := p.w.Bridge.StopLogStream(id); err != nil {
			slog.Debug("[LOGS] Could not stop a stream", "stream", id, "error", err)
		}
	}()
}

// stop ends all streams and drops what they still had to say.
func (p *logPane) stop() {
	p.mu.Lock()
	p.generation++
	p.queue = nil
	p.mu.Unlock()
	for _, s := range p.streams {
		if s.id != "" && s.state == streamLive {
			p.stopStream(s.id)
		}
		s.id = ""
	}
}

// restart loads the logs again, for example for another time range.
func (p *logPane) restart() {
	p.stop()
	p.lines, p.problem = nil, ""
	p.text.following = !p.previous
	p.refilter()
	p.startAll()
	p.stateChanged()
}

func (p *logPane) remove(s *podStream) {
	if s.id != "" && s.state == streamLive {
		p.stopStream(s.id)
	}
	p.streams = slices.DeleteFunc(p.streams, func(o *podStream) bool { return o == s })
	p.retitle()
	p.stateChanged()
}

func (p *logPane) retitle() {
	if !p.renamed {
		p.title = streamsTitle(p.streams)
	}
}

// addPod follows another pod too.
func (p *logPane) addPod(pod ipc.PodSummary) {
	color := colorFor(pod.Name)
	for _, c := range streamColors {
		if !slices.ContainsFunc(p.streams, func(s *podStream) bool { return s.color == c }) {
			color = c
			break
		}
	}
	s := p.add(LogStream{pod.Namespace, pod.Name, firstContainer(pod)}, color)
	p.start(s, func() {
		p.text.prefixes = true
		p.text.relayout()
		p.retitle()
	})
	p.stateChanged()
}

func firstContainer(pod ipc.PodSummary) string {
	if len(pod.Containers) > 0 {
		return pod.Containers[0]
	}
	return ""
}

func (p *logPane) loadContainers() {
	if len(p.streams) != 1 {
		return
	}
	s := p.streams[0]
	async(p.w, func() ([]ipc.ContainerDetail, error) { return p.w.Bridge.GetContainerDetails(s.Namespace, s.Pod) }, func(all []ipc.ContainerDetail, err error) {
		if err == nil {
			p.details = all
			p.w.redraw("log-bar")
		}
	})
}

// ---- Lines ----

// enqueue collects lines for a moment, as they can come faster than the window is drawn.
func (p *logPane) enqueue(generation int, l *logLine) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if generation != p.generation {
		return
	}
	p.queue = append(p.queue, l)
	if !p.draining {
		p.draining = true
		time.AfterFunc(drainEvery, func() { p.w.post(p.drain) })
	}
}

func (p *logPane) drain() {
	p.mu.Lock()
	fresh := p.queue
	p.queue, p.draining = nil, false
	p.mu.Unlock()
	if len(fresh) > 0 {
		p.append(fresh)
	}
}

func (p *logPane) append(fresh []*logLine) {
	p.lines = append(p.lines, fresh...)
	for _, l := range fresh {
		if p.shows(l) {
			p.visible = append(p.visible, l)
		}
	}
	if over := len(p.lines) - maxLogLines; over > 0 {
		gone := 0
		for _, l := range p.lines[:over] {
			if gone < len(p.visible) && p.visible[gone] == l {
				gone++
			}
		}
		// Copies, so that the old lines are freed
		p.lines, p.visible = slices.Clone(p.lines[over:]), slices.Clone(p.visible[gone:])
	}
	p.show()
}

func (p *logPane) shows(l *logLine) bool {
	return l.banner || !p.hidden[l.namespace+"/"+l.pod] && p.filters.shows(l)
}

// refilter works out again which lines to show.
func (p *logPane) refilter() {
	p.visible = nil
	for _, l := range p.lines {
		if p.shows(l) {
			p.visible = append(p.visible, l)
		}
	}
	p.show()
}

func (p *logPane) show() {
	wasEmpty := len(p.text.rows) == 0
	p.text.setLines(p.visible)
	if !p.active() {
		return
	}
	if wasEmpty != (len(p.visible) == 0) || wasEmpty {
		p.w.redraw("log-body")
	}
	p.w.redraw("log-note", "log-foot", "log-matches")
}

func (p *logPane) setRules(rules logRules) {
	p.rules = rules
	p.filters = compileFilters(rules.filters)
	p.text.highlights = compileHighlights(rules.highlights)
	clear(p.text.marks)
	p.refilter()
	p.w.redraw("log-bar")
}

func (p *logPane) clear() {
	p.mu.Lock()
	p.queue = nil
	p.mu.Unlock()
	p.lines = nil
	p.refilter()
}

// ---- State ----

func (p *logPane) any(state streamState) bool {
	return slices.ContainsFunc(p.streams, func(s *podStream) bool { return s.state == state })
}

// ended is whether no more lines will come.
func (p *logPane) ended() bool {
	return p.resolved && !p.any(streamLive) && !p.any(streamConnecting)
}

func (p *logPane) terminated() bool {
	return p.ended() && slices.ContainsFunc(p.streams, func(s *podStream) bool { return s.gone })
}

func (p *logPane) state() (statusTone, string) {
	switch {
	case p.terminated():
		return toneIdle, "Terminated"
	case !p.resolved || p.any(streamConnecting) && !p.any(streamLive):
		return toneBusy, "Connecting…"
	case p.ended() && p.problem != "":
		return toneBad, "Failed"
	case p.previous:
		return toneWarn, "Previous logs"
	case p.any(streamLive):
		return toneOK, "Live"
	}
	return toneIdle, "Ended"
}

func (p *logPane) stateChanged() {
	p.changed()
	if p.active() {
		p.w.redraw("log-bar", "log-body", "log-note", "log-foot")
	}
}

// event ends the logs of a pod that is gone.
func (p *logPane) event(data any) {
	e, ok := data.(ipc.ResourceChangeEvent)
	if !ok || e.ResourceType != "pod" || e.Context != "" && e.Context != p.context {
		return
	}
	if e.Action != "delete" && e.Phase != "Terminated" && e.Phase != "Failed" && e.Phase != "Completed" {
		return
	}
	var container string
	found := false
	for _, s := range p.streams {
		if s.Pod != e.Name || e.Namespace != "" && s.Namespace != e.Namespace || s.gone || p.previous {
			continue
		}
		if s.id != "" && s.state == streamLive {
			p.stopStream(s.id)
		}
		s.state, s.gone = streamEnded, true
		container, found = s.Container, true
	}
	if !found {
		return
	}
	if p.active() {
		playPodGoneChime(p.w.prefs)
	}
	p.drain()
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	l := newLogLine(logLine{
		namespace: e.Namespace, pod: e.Name, container: container, timestamp: now, banner: true,
		text: fmt.Sprintf("Pod %q terminated, so its logs end here (%s)", e.Name, now),
	})
	l.level, l.hasJSON = levelWarn, false
	if p.ended() {
		p.text.following = false
	}
	p.append([]*logLine{l})
	p.stateChanged()
}

// targets are the containers for a window that shows the same: those that still run, or else all.
func (p *logPane) targets() []LogStream {
	var running, all []LogStream
	for _, s := range p.streams {
		all = append(all, s.LogStream)
		if !s.gone {
			running = append(running, s.LogStream)
		}
	}
	if len(running) > 0 {
		return running
	}
	return all
}
