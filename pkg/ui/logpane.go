package ui

import (
	"cmp"
	"fmt"
	"log/slog"
	"maps"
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
	drainBehind = time.Second // in a tab behind another, as every drain draws the window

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
	streamReconnecting
	streamEnded
	streamFailed
)

// podStream is the log of one container in a pane.
type podStream struct {
	LogStream
	color   uint32
	state   streamState
	problem string                // why it failed
	details []ipc.ContainerDetail // the containers of its pod, if they were loaded
	gone    bool                  // its pod was deleted
	stopped chan struct{}         // of the latest start; closing it ends the stream, also one that is still connecting
}

// stop ends the stream and drops what it still has to say.
func (s *podStream) stop() {
	if s.stopped != nil {
		close(s.stopped)
		s.stopped = nil
	}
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
	container string // of every pod that has it, instead of its first one
	previous  bool
	at        time.Time     // shows the lines around then; zero for the live logs
	around    time.Duration // how far before and after that
	span      timeRange
	streams   []*podStream
	hidden    map[string]bool // pods whose lines are not shown
	others    map[string]podFate
	looking   bool // for the workload's new pods

	lines    []*logLine
	visible  []*logLine
	rules    logRules
	filters  compiledFilters
	text     *logText
	query    *fluidui.Property[string]
	finding  bool   // the search field is open
	problem  string // why a stream does not work
	resolved bool   // a workload's pods are known
	showing  string // what the body shows now
	counted  string // what the footer says
	matched  string // what the search field says

	agentSearch string // what an agent searched for last

	changed func()                              // its title or state is different now
	active  func() bool                         // whether the user is looking at it
	pods    func(func([]ipc.PodSummary, error)) // finds pods that can be added
	popOut  func(LogTarget)                     // opens it in a window; nil if it is in one
	live    func()                              // goes on with the live logs instead of the previous ones

	generation int // goes up when the streams are replaced, so that late answers about the old ones are dropped

	mu       sync.Mutex
	queue    []*logLine
	draining bool
	wait     time.Duration // how long lines are collected
}

func newLogPane(w *win, kind, namespace, target, title string) *logPane {
	p := &logPane{
		w: w, kind: kind, namespace: namespace, target: target, title: title, span: timeRanges[0], resolved: true,
		hidden: map[string]bool{}, others: map[string]podFate{}, text: newLogText(w), query: fluidui.NewProperty(""),
		changed: func() {}, active: func() bool { return true }, wait: drainEvery,
	}
	p.text.timestamps = w.prefs.choice(timestampsKey, "true", "false") == "true"
	p.text.wrapped = w.prefs.choice(wrapKey, "false", "true") == "true"
	p.text.followed = func() { w.redraw("log-bar") }
	p.live = func() {
		p.previous = false
		p.restart()
	}
	return p
}

// add gives the pane another container. start starts it.
func (p *logPane) add(s LogStream, color uint32) *podStream {
	stream := &podStream{LogStream: s, color: color}
	p.streams = append(p.streams, stream)
	return stream
}

func (p *logPane) startAll() {
	if !p.at.IsZero() {
		p.loadWindow()
		return
	}
	for _, s := range p.streams {
		p.start(s, nil)
	}
}

// loadWindow reads the lines around the pane's time, of all pods at once to have them in order.
func (p *logPane) loadWindow() {
	if len(p.streams) == 0 {
		return
	}
	type part struct {
		*ipc.LogWindow
		lines []*logLine
		err   error
	}
	at, generation, streams := p.at, p.generation, slices.Clone(p.streams)
	requests := make([]ipc.LogWindowRequest, len(streams))
	for i, s := range streams {
		s.state, s.gone = streamConnecting, false
		requests[i] = ipc.LogWindowRequest{
			ContextName: p.context, Namespace: s.Namespace, PodName: s.Pod, ContainerName: s.Container,
			At: at, Around: p.around, MaxLines: maxLogLines/2/len(streams) - 1, // the notes need room too
		}
	}
	async(p.w, func() ([]part, error) {
		parts := make([]part, len(streams))
		var wg sync.WaitGroup
		for i, r := range requests {
			wg.Go(func() {
				parts[i].LogWindow, parts[i].err = p.w.Bridge.GetLogWindow(r)
				if parts[i].err != nil {
					return
				}
				from := LogStream{r.Namespace, r.PodName, r.ContainerName}
				for _, l := range parts[i].Lines {
					parts[i].lines = append(parts[i].lines, from.line(l, streams[i].color))
				}
			})
		}
		wg.Wait()
		return parts, nil
	}, func(parts []part, _ error) {
		if generation != p.generation {
			return
		}
		var notes, lines []*logLine
		cut := false
		for i, s := range streams {
			if !slices.Contains(p.streams, s) { // removed meanwhile
				continue
			}
			if err := parts[i].err; err != nil {
				slog.Error("[LOGS] Could not read the logs around a time", "pod", s.Pod, "error", err)
				p.failed(s, errorText(err))
				continue
			}
			s.state = streamEnded
			cut = cut || parts[i].EarlierLeft || parts[i].LaterLeft
			if note := parts[i].Note; note != "" {
				if len(streams) > 1 {
					note = s.Pod + ": " + note
				}
				notes = append(notes, noteLine(s.LogStream, note))
			}
			lines = append(lines, parts[i].lines...)
		}
		if cut {
			notes = append(notes, noteLine(streams[0].LogStream, "There were too many lines, so only those nearest to "+clock(at)+" are here."))
		}
		p.append(append(notes, lines...))
		p.showMoment()
		p.stateChanged()
	})
}

// showMoment jumps to the line nearest to the pane's time.
func (p *logPane) showMoment() {
	if row := nearestRow(p.visible, p.at); row >= 0 {
		p.text.showRow(row)
	}
}

// clock is a time like those of the log lines, with the date if that is not today.
func clock(t time.Time) string {
	t = t.UTC()
	if t.Format(time.DateOnly) != time.Now().UTC().Format(time.DateOnly) {
		return t.Format("2 Jan 15:04:05 UTC")
	}
	return t.Format("15:04:05 UTC")
}

// line makes a line of the stream from what the backend read.
func (s LogStream) line(l ipc.LogPayload, color uint32) *logLine {
	return newLogLine(logLine{
		streamID: l.StreamID, namespace: s.Namespace, pod: s.Pod, container: cmp.Or(l.ContainerName, s.Container),
		timestamp: l.Timestamp, text: l.Line, isStderr: l.IsStderr, color: color,
	})
}

func (p *logPane) start(s *podStream, started func()) {
	s.stop()
	stopped := make(chan struct{})
	s.stopped = stopped
	s.state, s.gone = streamConnecting, false
	from := s.LogStream // a copy for the handler, as the user can choose another container meanwhile
	request := ipc.LogStreamRequest{
		ContextName: p.context, Namespace: s.Namespace, PodName: s.Pod, ContainerName: s.Container,
		Previous: p.previous,
	}
	if !p.previous {
		request.AllLines = p.span.allLines
		if p.span.sinceSeconds > 0 {
			request.SinceSeconds = &p.span.sinceSeconds
		}
	}
	current := func(do func()) func() {
		return func() {
			if s.stopped == stopped {
				do()
				p.stateChanged()
			}
		}
	}
	h := logHandler{
		line: func(l ipc.LogPayload) {
			p.enqueue(stopped, from.line(l, s.color))
		},
		status: func(status string) {
			if status == ipc.StreamRestarted {
				what := fmt.Sprintf("Pod %q", from.Pod)
				if from.Container != "" {
					what = fmt.Sprintf("Container %q of pod %q", from.Container, from.Pod)
				}
				p.enqueue(stopped, bannerLine(from, what+" restarted"))
			}
			p.w.post(current(func() {
				switch {
				case s.state == streamEnded || s.state == streamFailed:
				case status == ipc.StreamReconnecting:
					s.state = streamReconnecting
				default:
					s.state = streamLive
				}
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
		id, err := p.w.logs.start(func() (string, error) { return p.w.Bridge.StartLogStream(request) }, h)
		if err == nil {
			go func() { // from here, as a window that has closed does not run what follows
				<-stopped
				p.w.logs.stop(id)
				if err := p.w.Bridge.StopLogStream(id); err != nil {
					slog.Debug("[LOGS] Could not stop a stream", "stream", id, "error", err)
				}
			}()
		}
		return id, err
	}, func(_ string, err error) {
		if s.stopped != stopped {
			return
		}
		if err != nil {
			slog.Error("[LOGS] Could not start a stream", "pod", s.Pod, "error", err)
			p.failed(s, errorText(err))
			p.stateChanged()
			return
		}
		if s.state == streamConnecting {
			s.state = streamLive
		}
		p.findProblem()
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
	s.problem, p.problem = message, message
}

// findProblem works out again what is wrong, after a stream that failed was removed or works now.
func (p *logPane) findProblem() {
	p.problem = ""
	for _, s := range p.streams {
		if s.state == streamFailed {
			p.problem = s.problem
		}
	}
}

// stop ends all streams and drops what they still had to say.
func (p *logPane) stop() {
	for _, s := range p.streams {
		s.stop()
	}
	p.mu.Lock()
	p.queue = nil
	p.mu.Unlock()
	p.generation++
	p.looking = false
}

// restart loads the logs again, for example for another time range.
func (p *logPane) restart() {
	p.stop()
	p.lines, p.problem = nil, ""
	p.text.following = !p.previous && p.at.IsZero()
	if p.followsPods() {
		p.streams = slices.DeleteFunc(p.streams, func(s *podStream) bool { return s.gone })
	}
	p.refilter()
	p.startAll()
	p.stateChanged()
}

func (p *logPane) remove(s *podStream) {
	s.stop()
	p.others[s.Pod] = podUnwanted
	p.streams = slices.DeleteFunc(p.streams, func(o *podStream) bool { return o == s })
	p.findProblem()
	p.loadContainers()
	p.retitle()
	p.stateChanged()
}

func (p *logPane) retitle() {
	if p.renamed {
		return
	}
	if !p.isWorkload() {
		p.title = streamsTitle(p.streams)
		return
	}
	pods := map[string]bool{}
	for _, s := range p.streams {
		if !s.gone {
			pods[s.Pod] = true
		}
	}
	for pod, fate := range p.others {
		if fate == podWaiting {
			pods[pod] = true
		}
	}
	p.title = p.target + " (" + podCount(len(pods)) + ")"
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
	s := p.add(LogStream{pod.Namespace, pod.Name, p.containerOf(pod)}, color)
	p.start(s, func() {
		p.text.prefixes = true
		p.text.relayout()
		p.retitle()
	})
	p.stateChanged()
}

// ---- New pods of a workload ----

const lookAfter = 500 * time.Millisecond // new pods often come together

// podFate is what is known of a pod in the workload's namespace that has no stream.
type podFate int

const (
	podNew      podFate = iota + 1 // whose it is is not known yet
	podWaiting                     // the workload's, but there are maxStreams already
	podUnwanted                    // not the workload's, or removed by the user
)

// followsPods is whether the pane shows a workload, whose new pods are added as they start.
func (p *logPane) followsPods() bool {
	return p.isWorkload() && !p.previous && p.at.IsZero()
}

func (p *logPane) isWorkload() bool { return p.kind != "Pod" && p.kind != "Combined" }

func (p *logPane) room() bool {
	n := 0
	for _, s := range p.streams {
		if s.state != streamEnded {
			n++
		}
	}
	return n < maxStreams
}

// podStarted follows a pod that runs now, if it is the workload's.
func (p *logPane) podStarted(name, phase string) {
	known := false
	for _, s := range p.streams {
		if s.Pod != name {
			continue
		}
		known = true
		// It was not ready for its logs to be read, or a StatefulSet made it again
		if phase == "Running" && (s.gone || s.state == streamFailed) {
			p.start(s, p.retitle)
			p.stateChanged()
		}
	}
	if !known && p.others[name] == 0 {
		p.others[name] = podNew
		p.look()
	}
}

// look asks which of the new pods are the workload's, and adds those as far as there is room.
func (p *logPane) look() {
	has := func(fate podFate) bool {
		for _, f := range p.others {
			if f == fate {
				return true
			}
		}
		return false
	}
	if p.looking || !p.resolved || !p.followsPods() {
		return
	}
	if !has(podNew) && (!has(podWaiting) || !p.room()) {
		return
	}
	p.looking = true
	generation := p.generation
	time.AfterFunc(lookAfter, func() {
		p.w.post(func() {
			if generation != p.generation {
				return
			}
			asked := maps.Clone(p.others)
			async(p.w, func() ([]ipc.PodSummary, error) {
				return p.w.Bridge.GetControllerPods(p.context, p.namespace, p.kind, p.target)
			}, func(pods []ipc.PodSummary, err error) {
				if generation != p.generation {
					return
				}
				p.looking = false
				for name, fate := range asked {
					if fate == podUnwanted || p.others[name] != fate {
						continue
					}
					i := slices.IndexFunc(pods, func(pod ipc.PodSummary) bool { return pod.Name == name })
					switch {
					case err != nil:
						delete(p.others, name) // its next change asks again
					case i < 0:
						p.others[name] = podUnwanted
					case slices.ContainsFunc(p.streams, func(s *podStream) bool { return s.Pod == name }):
						delete(p.others, name) // the user added it
					case !p.room():
						p.others[name] = podWaiting
					default:
						delete(p.others, name)
						p.makeRoom()
						p.addPod(pods[i])
					}
				}
				if err != nil {
					slog.Warn("[LOGS] Could not look for new pods", "kind", p.kind, "name", p.target, "error", err)
				}
				p.retitle()
				p.stateChanged()
			})
		})
	})
}

// makeRoom drops the oldest stream that ended when there are too many.
func (p *logPane) makeRoom() {
	i := slices.IndexFunc(p.streams, func(s *podStream) bool { return s.state == streamEnded })
	if len(p.streams) < maxStreams || i < 0 {
		return
	}
	s := p.streams[i]
	s.stop()
	if !s.gone {
		p.others[s.Pod] = podUnwanted
	}
	p.streams = slices.Delete(p.streams, i, i+1)
}

func firstContainer(pod ipc.PodSummary) string {
	if len(pod.Containers) > 0 {
		return pod.Containers[0]
	}
	return ""
}

func (p *logPane) containerOf(pod ipc.PodSummary) string {
	if p.container != "" && slices.Contains(slices.Concat(pod.Containers, pod.InitContainers), p.container) {
		return p.container
	}
	return firstContainer(pod)
}

func (p *logPane) loadContainers() {
	if len(p.streams) != 1 {
		return
	}
	s := p.streams[0]
	async(p.w, func() ([]ipc.ContainerDetail, error) {
		return p.w.Bridge.GetContainerDetails(p.context, s.Namespace, s.Pod)
	}, func(all []ipc.ContainerDetail, err error) {
		if err != nil {
			return
		}
		s.details = all
		if p.active() {
			p.w.redraw("log-bar")
		}
	})
}

// ---- Lines ----

// enqueue collects lines for a moment, as they can come faster than the window is drawn.
func (p *logPane) enqueue(stopped <-chan struct{}, l *logLine) {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-stopped:
		return
	default:
	}
	p.queue = append(p.queue, l)
	p.queue = p.queue[max(0, len(p.queue)-maxLogLines):] // the view has no room for more
	if !p.draining {
		p.draining = true
		time.AfterFunc(p.wait, func() { p.w.post(p.drain) })
	}
}

func (p *logPane) drain() {
	p.mu.Lock()
	fresh := p.queue
	p.queue, p.draining, p.wait = nil, false, drainEvery
	if !p.active() {
		p.wait = drainBehind
	}
	p.mu.Unlock()
	if len(fresh) > 0 {
		p.append(fresh)
	}
}

// append adds lines in the order of their times, as every pod sends its older lines when its stream starts.
func (p *logPane) append(fresh []*logLine) {
	shown := len(p.visible)
	inOrder := p.place(fresh)
	p.lines = append(p.lines, fresh...)
	for _, l := range fresh {
		if p.shows(l) {
			p.visible = append(p.visible, l)
		}
	}
	if !inOrder {
		p.bannersFirst(len(p.lines) - len(fresh))
		byPlace := func(a, b *logLine) int { return a.at.Compare(b.at) }
		slices.SortStableFunc(p.lines, byPlace)
		slices.SortStableFunc(p.visible, byPlace)
	}
	over, gone := max(0, len(p.lines)-maxLogLines), 0
	for _, l := range p.lines[:over] {
		if gone < len(p.visible) && p.visible[gone] == l {
			gone++
		}
	}
	if inOrder {
		p.text.appendLines(p.visible[shown:], gone)
	} else {
		p.text.setLines(p.visible[gone:])
	}
	// Cleared, so that the old lines are freed before append moves the rest to a new array
	clear(p.lines[:over])
	clear(p.visible[:gone])
	p.lines, p.visible = p.lines[over:], p.visible[gone:]
	p.linesChanged()
}

// place sets where new lines belong, and reports whether that is after all others and in this order. Banners
// and lines without a time come after the newest line so far.
func (p *logPane) place(fresh []*logLine) (inOrder bool) {
	var newest time.Time
	if n := len(p.lines); n > 0 {
		newest = p.lines[n-1].at
	}
	inOrder = true
	for _, l := range fresh {
		at, ok := l.time()
		if !ok {
			at = newest
		}
		l.at = at
		if at.Before(newest) {
			inOrder = false
		} else {
			newest = at
		}
	}
	return inOrder
}

// bannersFirst keeps banners above what their container said next, which can be older than the lines of other
// pods that the banner came after. The lines from fresh on are new.
func (p *logPane) bannersFirst(fresh int) {
	next := map[LogStream]time.Time{}
	for i, l := range slices.Backward(p.lines) {
		from := LogStream{l.namespace, l.pod, l.container}
		if !l.banner {
			if i >= fresh {
				next[from] = l.at
			}
		} else if at, ok := next[from]; ok && at.Before(l.at) {
			l.at = at
		}
	}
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
	p.text.setLines(p.visible)
	p.linesChanged()
}

// bodyState is what the body shows, as far as that depends on the lines.
func (p *logPane) bodyState() string {
	switch {
	case len(p.visible) > 0:
		return "lines"
	case len(p.lines) > 0:
		return "hidden"
	}
	return "none"
}

// linesChanged redraws what says something else now.
func (p *logPane) linesChanged() {
	if !p.active() {
		return
	}
	if p.bodyState() != p.showing {
		p.w.redraw("log-body", "log-note")
	}
	if p.counts() != p.counted {
		p.w.redraw("log-foot")
	}
	if p.text.status() != p.matched {
		p.w.redraw("log-matches")
	}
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
	return p.resolved && !p.any(streamLive) && !p.any(streamConnecting) && !p.any(streamReconnecting)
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
	case !p.at.IsZero():
		return toneWarn, "Around " + clock(p.at)
	case p.any(streamLive):
		return toneOK, "Live"
	case p.any(streamReconnecting):
		return toneBusy, "Reconnecting…"
	case p.followsPods() && len(p.streams) == 0:
		return toneIdle, "No pods"
	}
	return toneIdle, "Ended"
}

func (p *logPane) stateChanged() {
	p.look() // as there can be room for another pod now
	p.changed()
	if p.active() {
		p.w.redraw("log-bar", "log-pods-list", "log-body", "log-note", "log-foot")
	}
}

// bannerLine is a line of the pane's own between those of a container.
func bannerLine(s LogStream, message string) *logLine {
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	l := noteLine(s, message+" ("+now+")")
	l.timestamp = now
	return l
}

// noteLine is a banner without a time.
func noteLine(s LogStream, message string) *logLine {
	l := newLogLine(logLine{namespace: s.Namespace, pod: s.Pod, container: s.Container, banner: true, text: message})
	l.level, l.hasJSON = levelWarn, false
	return l
}

// event ends the logs of a pod that is gone, and follows new ones of a workload.
func (p *logPane) event(data any) {
	e, ok := data.(ipc.ResourceChangeEvent)
	if !ok || !p.at.IsZero() || e.ResourceType != "pod" || e.Context != "" && e.Context != p.context {
		return
	}
	follows := p.followsPods() && e.Namespace == p.namespace
	if e.Action != "delete" { // the stream of a pod that has finished ends by itself, after its last lines
		if follows && (e.Phase == "Running" || e.Phase == "Succeeded" || e.Phase == "Failed") {
			p.podStarted(e.Name, e.Phase)
		}
		return
	}
	if follows {
		delete(p.others, e.Name)
	}
	var container string
	found := false
	for _, s := range p.streams {
		if s.Pod != e.Name || e.Namespace != "" && s.Namespace != e.Namespace || s.gone || p.previous {
			continue
		}
		s.stop()
		s.state, s.gone = streamEnded, true
		container, found = s.Container, true
	}
	if !found {
		if follows {
			p.stateChanged() // it may have been waiting
		}
		return
	}
	if p.active() {
		playPodGoneChime(p.w.prefs)
	}
	p.findProblem()
	p.drain()
	if p.followsPods() {
		p.retitle()
	} else if p.ended() {
		p.text.following = false
	}
	p.append([]*logLine{bannerLine(LogStream{e.Namespace, e.Name, container}, fmt.Sprintf("Pod %q terminated, so its logs end here", e.Name))})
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
