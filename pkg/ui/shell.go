package ui

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
	"golang.org/x/sync/semaphore"
)

// terminalID starts the ID of every terminal; typing looks for it.
const terminalID = "terminal"

// maxShellOutput is how many bytes of output may wait for the UI thread. The terminal takes a while for each.
const maxShellOutput = 32 << 10

// shell is a tab with a shell in a container.
type shell struct {
	w                       *win
	context, namespace, pod string
	container               string
	details                 []ipc.ContainerDetail
	id                      string // of its element
	term                    *fluidui.Terminal
	columns, rows           int
	wanted                  [2]int // the columns and rows that the last layout has room for
	font                    float64

	session  string // empty while there is none
	attempt  int    // goes up with every start and stop, so that a late session can tell it is not wanted
	starting bool
	early    []shellEvent  // what came before the session's ID was known
	work     chan func()   // input and sizes, in order and off the UI thread
	stopped  chan struct{} // closed along with work, which ends the session
	left     bool          // the shell ended
	problem  string
	changed  func()
}

type shellEvent struct {
	name string
	data any
}

func terminalTheme(p palette) *fluidui.TerminalTheme {
	t := &fluidui.TerminalTheme{Background: p.terminal, Foreground: rgb(0xe2e8f0), Cursor: rgb(0x38bdf8)}
	inks := [16]uint32{
		0x1e293b, 0xf87171, 0x34d399, 0xfbbf24, 0x38bdf8, 0xc084fc, 0x22d3ee, 0xf8fafc,
		0x475569, 0xfca5a5, 0x6ee7b7, 0xfde047, 0x7dd3fc, 0xd8b4fe, 0x67e8f9, 0xffffff,
	}
	if !p.dark {
		t.Foreground, t.Cursor = p.text, p.accent
		inks = [16]uint32{
			0x1e293b, 0xb91c1c, 0x046c4e, 0x8a4b08, 0x1d4ed8, 0x7e22ce, 0x0e6b83, 0x475569,
			0x5b6b82, 0xc81e1e, 0x116b38, 0x92500a, 0x2563eb, 0x9333ea, 0x0369a1, 0x0f172a,
		}
	}
	for i, c := range inks {
		t.ANSI[i] = rgb(c)
	}
	return t
}

func newShell(w *win, context, namespace, pod, container string) *shell {
	// The toolkit keeps a removed element until another one gets its ID, so the first free one is used again
	id := ""
	for n, used := 1, true; used; n++ {
		id = "shell-" + strconv.Itoa(n)
		_, used = w.ui.Lookup(id)
	}
	return &shell{
		w: w, context: context, namespace: namespace, pod: pod, container: container,
		id: id, columns: 80, rows: 24,
	}
}

func isShellEvent(name string) bool {
	return strings.HasPrefix(name, ipc.EventExecStdoutPrefix) || strings.HasPrefix(name, ipc.EventExecExitPrefix)
}

// listenToShells gives the drawer what its shells say. Output waits for the UI thread to take what came before,
// which slows down a command that prints faster than the terminal can show, instead of filling the memory. Several MB can
// wait in the connection by then, so after Ctrl+C only the last of it is shown, see typed.
func (m *mainWindow) listenToShells() (stop func()) {
	room := semaphore.NewWeighted(maxShellOutput)
	open, closed := context.WithCancel(context.Background())
	cancel := m.listen(func(name string, data any) {
		if !isShellEvent(name) {
			return
		}
		output, _ := data.(string)
		if latest, ok := m.interrupted.Load(name); ok {
			if latest := latest.(*latestOutput); latest.add(output) {
				m.post(func() { m.drawer.event(name, latest.take()) })
			}
			return
		}
		size := min(int64(len(output)), maxShellOutput)
		if room.Acquire(open, size) != nil { // the window has closed
			return
		}
		m.post(func() {
			m.drawer.event(name, data)
			room.Release(size)
		})
	})
	return func() {
		cancel()
		closed()
	}
}

// latestOutput is output that waits for the window, of which only the last part is kept.
type latestOutput struct {
	mu   sync.Mutex
	text []byte
	cut  bool // text is not all of it
}

// add reports whether nothing waited before, so that the window has to be told.
func (l *latestOutput) add(output string) (first bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	first = len(l.text) == 0
	l.text = append(l.text, output...)
	if len(l.text) > 2*maxShellOutput { // not at every small piece, as it copies the text
		l.cut = true
		l.text = append(l.text[:0], l.text[len(l.text)-maxShellOutput:]...)
	}
	return first
}

func (l *latestOutput) take() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	text := string(l.text)
	if l.cut {
		// From the start of a line, as the cut may be inside a character or a control sequence
		if _, lines, ok := strings.Cut(text, "\n"); ok {
			text = lines
		}
		text = "\x1b[0m" + strings.ToValidUTF8(text, "")
	}
	l.text, l.cut = l.text[:0], false
	return text
}

// element is the terminal. It must stay in the window, as it would lose its text when it is built again.
func (s *shell) element() fluidui.Element {
	// The terminal scales its text but not its columns, so it gets a larger font instead
	zoom := s.w.prefs.zoom()
	s.font = s.w.prefs.logFontSize() * zoom
	term := fluidui.NewTerminal(fluidui.TerminalOptions{
		Columns: s.columns, Rows: s.rows, Scrollback: 5000, FontSize: s.font, Theme: terminalTheme(s.w.pal),
		OnInput: s.typed, OnResponse: s.send,
	}).Into(&s.term).ID(terminalID + "-" + s.id).Fill().AccessibleName("Shell in " + s.pod)
	keys := term.Widget.OnKey
	term.Widget.OnKey = func(key fluidui.Key, mods fluidui.Modifiers) bool {
		edit := mods.Meta && !mods.Control || mods.Control && mods.Shift && !mods.Meta
		switch {
		case key == fluidui.KeyF6 && mods.Shift:
			s.w.post(func() { _ = s.w.ui.Focus(tabsFocusID) })
		case edit && key == fluidui.KeyC:
			s.term.CopySelection()
		case edit && key == fluidui.KeyV:
			s.w.ui.ReadClipboardText(func(text string, err error) {
				if err == nil {
					_ = s.term.SendPaste(text)
				}
			})
		case mods.Meta:
			return false // the application's own shortcuts
		default:
			return keys != nil && keys(key, mods)
		}
		return true
	}
	term.Widget.EditCommands = func() fluidui.EditCommand { return fluidui.EditCopy | fluidui.EditPaste }
	return stack(
		fluidui.NewCustomElement(&textScale{func() float64 { return 1 }}, fluidui.CustomElementOptions{}).Absolute(fluidui.Px(0), fluidui.Length{}, fluidui.Length{}, fluidui.Px(0)),
		term,
		fluidui.NewCustomElement(&textScale{s.w.prefs.zoom}, fluidui.CustomElementOptions{}).Absolute(fluidui.Px(0), fluidui.Length{}, fluidui.Length{}, fluidui.Px(0)),
		fluidui.NewCustomElement(&sizeProbe{s.resized}, fluidui.CustomElementOptions{}).Absolute(fluidui.Px(0), fluidui.Px(0), fluidui.Px(0), fluidui.Px(0)),
	).ID(s.id).Fill()
}

// textScale changes the text scale for what is drawn after it.
type textScale struct{ scale func() float64 }

func (t *textScale) Measure(fluidui.ElementConstraints) fluidui.ElementSize {
	return fluidui.ElementSize{Width: 1, Height: 1}
}
func (t *textScale) Layout(fluidui.ElementSize) {}
func (t *textScale) Paint(r *fluidui.Renderer, _ fluidui.CustomPaintContext) {
	_ = r.SetTextScale(t.scale())
}

// sizeProbe reports the size of the area it fills.
type sizeProbe struct{ changed func(fluidui.ElementSize) }

func (p *sizeProbe) Measure(fluidui.ElementConstraints) fluidui.ElementSize {
	return fluidui.ElementSize{}
}
func (p *sizeProbe) Layout(size fluidui.ElementSize)                     { p.changed(size) }
func (p *sizeProbe) Paint(*fluidui.Renderer, fluidui.CustomPaintContext) {}

func (s *shell) resized(size fluidui.ElementSize) {
	const pad = 16
	columns := int((size.Width - pad) / fluidui.TerminalCellWidth(s.font))
	rows := int((size.Height - pad) / float64(int(s.font*1.55)+1))
	if columns < 10 || rows < 2 { // hidden
		return
	}
	// A redraw of the sidebar gives the terminal its room for a moment. Every change of size makes some shells
	// print a new prompt, so only the last layout counts
	s.wanted = [2]int{columns, rows}
	s.w.post(func() {
		if s.wanted != [2]int{columns, rows} {
			return
		}
		if columns != s.columns || rows != s.rows {
			s.columns, s.rows = columns, rows
			if err := s.term.Resize(columns, rows); err != nil {
				slog.Debug("[EXEC] Could not resize the terminal", "error", err)
			}
			if session := s.session; session != "" {
				s.do(func() { _ = s.w.Bridge.ExecResize(session, uint16(columns), uint16(rows)) })
			}
		}
		if s.attempt == 0 {
			s.start()
		}
	})
}

// do runs what talks to the session off the UI thread, in order.
func (s *shell) do(work func()) {
	if s.work == nil {
		return
	}
	select {
	case s.work <- work:
	default: // the connection hangs, and the shell must not get input with a gap in it
		s.stop()
		attempt := s.attempt
		s.w.post(func() { // as the terminal may be in the middle of a write
			if attempt == s.attempt {
				s.end("The shell does not take input any more")
			}
		})
	}
}

// typed sends input. Like a real terminal, it drops output that waits when a key interrupts the command.
func (s *shell) typed(data string) {
	if s.session != "" {
		output := ipc.EventExecStdoutPrefix + s.session
		switch {
		case data == "\x03" || data == "\x1a" || data == "\x1c": // Ctrl+C, Ctrl+Z and Ctrl+\
			s.w.interrupted.LoadOrStore(output, &latestOutput{})
		case strings.ContainsAny(data, "\r\n"): // the next command, which must show everything
			s.w.interrupted.Delete(output)
		}
	}
	s.send(data)
}

func (s *shell) send(data string) {
	if session := s.session; session != "" {
		s.do(func() {
			if err := s.w.Bridge.ExecWrite(session, data); err != nil {
				slog.Debug("[EXEC] Could not write to the shell", "error", err)
			}
		})
	}
}

// focus gives the terminal the keys, after the redraw of the control that was pressed.
func (s *shell) focus() {
	s.w.post(func() { _ = s.w.ui.Focus(terminalID + "-" + s.id) })
}

func (s *shell) start() {
	s.stop()
	attempt := s.attempt
	s.left, s.problem, s.starting, s.early = false, "", true, nil
	_ = s.term.Clear()
	work, stopped := make(chan func(), 4096), make(chan struct{})
	s.work, s.stopped = work, stopped
	go func() {
		for do := range work {
			do()
		}
	}()
	request := ipc.ExecRequest{
		ContextName: s.context, Namespace: s.namespace, PodName: s.pod, ContainerName: s.container,
		Cols: uint16(s.columns), Rows: uint16(s.rows),
	}
	columns, rows := s.columns, s.rows
	async(s.w, func() (string, error) {
		session, err := s.w.Bridge.StartPodExec(request)
		if err == nil {
			go func() { // from here, as a window that has closed does not run what follows
				<-stopped
				if err := s.w.Bridge.StopPodExec(session); err != nil {
					slog.Debug("[EXEC] Could not stop the shell", "error", err)
				}
			}()
		}
		return session, err
	}, func(session string, err error) {
		if attempt != s.attempt {
			return
		}
		s.starting = false
		if err != nil {
			s.end(errorText(err))
			return
		}
		s.session = session
		if columns != s.columns || rows != s.rows {
			columns, rows := s.columns, s.rows
			s.do(func() { _ = s.w.Bridge.ExecResize(session, uint16(columns), uint16(rows)) })
		}
		for _, e := range s.early {
			s.event(e.name, e.data)
		}
		s.early = nil
		s.changed()
	})
	s.changed()
	s.focus()
}

// stop ends the session, if there is one.
func (s *shell) stop() {
	s.attempt++
	s.w.interrupted.Delete(ipc.EventExecStdoutPrefix + s.session)
	s.session = ""
	if s.work != nil {
		close(s.work)
		close(s.stopped)
		s.work = nil
	}
}

func (s *shell) write(text string) { _, _ = s.term.Write([]byte(text)) }

func (s *shell) end(problem string) {
	s.left, s.problem = true, problem
	s.stop()
	if problem != "" {
		s.write("\r\n\x1b[1;31m" + problem + "\x1b[0m\r\n")
	}
	s.changed()
}

// owns is whether an event is from the session of this shell.
func (s *shell) owns(name string) bool {
	return s.session != "" && (name == ipc.EventExecStdoutPrefix+s.session || name == ipc.EventExecExitPrefix+s.session)
}

func (s *shell) event(name string, data any) {
	switch {
	case s.starting:
		if _, isExit := data.(ipc.ExecExitPayload); isExit || len(name) > len(ipc.EventExecStdoutPrefix) && name[:len(ipc.EventExecStdoutPrefix)] == ipc.EventExecStdoutPrefix {
			s.early = append(s.early, shellEvent{name, data})
		}
	case s.session == "":
	case name == ipc.EventExecStdoutPrefix+s.session:
		if chunk, ok := data.(string); ok {
			s.write(chunk)
			s.w.view.Invalidate()
		}
	case name == ipc.EventExecExitPrefix+s.session:
		exit, _ := data.(ipc.ExecExitPayload)
		if exit.Error == "" {
			s.write(fmt.Sprintf("\r\n\x1b[90mExit code %d\x1b[0m\r\n", exit.ExitCode))
		}
		s.end(exit.Error)
	}
}

func (s *shell) loadContainers() {
	async(s.w, func() ([]ipc.ContainerDetail, error) {
		return s.w.Bridge.GetContainerDetails(s.context, s.namespace, s.pod)
	}, func(all []ipc.ContainerDetail, err error) {
		if err == nil {
			s.details = all
			s.changed()
		}
	})
}

func (s *shell) state() (statusTone, string) {
	switch {
	case s.problem != "":
		return toneBad, "Failed"
	case s.left:
		return toneIdle, "Ended"
	case s.session == "":
		return toneBusy, "Connecting…"
	}
	return toneOK, "Live"
}

// bar is the toolbar above the terminal. copyFiles opens the dialog for that.
func (s *shell) bar(copyFiles func()) fluidui.Element {
	w := s.w
	_ = s.term.SetTheme(terminalTheme(w.pal)) // drawn again when the theme changes, unlike the terminal
	tone, state := s.state()
	parts := []fluidui.Element{w.pal.badge(tone, state).NoShrink()}
	if len(s.details) > 1 {
		options := make([]fluidui.SelectOption, len(s.details))
		for i, c := range s.details {
			options[i] = fluidui.SelectOption{Value: c.Name, Label: containerLabel(c)}
		}
		parts = append(parts, fluidui.NewSelect(fluidui.SelectProps{
			Value: cmp.Or(s.container, s.details[0].Name), Options: options,
			OnChange: func(name string) {
				w.post(func() {
					if name != s.container {
						s.container = name
						s.start()
					}
				})
			},
		}).Height(fluidui.Px(smallH)).Width(fluidui.Px(190)).AccessibleName("Container").NoShrink())
	}
	if s.left {
		message := "You left the shell"
		if s.problem != "" {
			message = "The shell failed: " + s.problem
		}
		parts = append(parts, clipped(message, textBody, w.pal.muted), button("Open a new shell", fluidui.Secondary, lucide.RotateCw, s.start).Height(fluidui.Px(smallH)))
	}
	parts = append(parts, spacer(), barButton("shell-files", "Copy files", "Copy files to or from this container", lucide.FolderSync, false, copyFiles))
	return row(parts...).Gap(8).Padding(5, 10)
}
