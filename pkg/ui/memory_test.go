package ui

import (
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
	"weak"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

func TestClosedShellsAreFreed(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	heap := func() int {
		runtime.GC()
		runtime.GC()
		var s runtime.MemStats
		runtime.ReadMemStats(&s)
		return int(s.HeapAlloc >> 10)
	}
	before := heap()
	var terminals []weak.Pointer[fluidui.Terminal]
	for range 4 {
		m.drawer.openShell(fakePods()[0])
		s := m.drawer.active.shell
		m.until(t, "the session", func() bool { return s.session == "s1" })
		s.write(strings.Repeat(strings.Repeat("x", 100)+"\r\n", 1000)) // about 6 MB
		terminals = append(terminals, weak.Make(s.term))
		m.drawer.close()
		m.settle(t)
	}
	if kept := heap() - before; kept > 3000 {
		t.Errorf("closed shells keep %d KB", kept)
	}
	for i, term := range terminals[:len(terminals)-1] { // the toolkit has the last one until another shell opens
		if term.Value() != nil {
			t.Errorf("shell %d is still there", i+1)
		}
	}
	runtime.KeepAlive(m)
}

func TestShellOutputWaitsForTheWindow(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openShell(fakePods()[0])
	s := m.drawer.active.shell
	m.until(t, "the session", func() bool { return s.session == "s1" })

	var sent atomic.Int32
	flood := func(chunks int) (done chan struct{}) {
		sent.Store(0)
		done = make(chan struct{})
		go func() {
			defer close(done)
			for range chunks {
				b.emit(ipc.EventExecStdoutPrefix+"s1", strings.Repeat("\x00", 2*maxShellOutput))
				sent.Add(1)
			}
			b.emit(ipc.EventExecExitPrefix+"s1", ipc.ExecExitPayload{SessionID: "s1"})
		}()
		time.Sleep(20 * time.Millisecond) // for output that should not be taken
		if got := sent.Load(); got != 1 {
			t.Errorf("took %d pieces of output before the window handled any, want 1", got)
		}
		return done
	}
	flood(5)
	m.until(t, "all output, then the end", func() bool { return s.left })
	if got := sent.Load(); got != 5 {
		t.Errorf("the shell ended after %d of 5 pieces of output", got)
	}

	done := flood(5)
	m.ui.Close() // as the host does before it calls Close
	m.win.view.Close()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Error("the shell still waits for a window that has closed")
	}
}

// Much more output can wait in the connection than the terminal shows in a second, and the shell's answer comes last.
func TestCtrlCSkipsTheOutputThatWaits(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openShell(fakePods()[0])
	s := m.drawer.active.shell
	m.until(t, "the session", func() bool { return s.session == "s1" })

	flood := func(last string) (done chan struct{}) {
		done = make(chan struct{})
		go func() {
			defer close(done)
			for range 300 {
				b.emit(ipc.EventExecStdoutPrefix+"s1", strings.Repeat("y\r\n", maxShellOutput/3))
			}
			b.emit(ipc.EventExecStdoutPrefix+"s1", last)
		}()
		return done
	}
	_ = s.term.SendInput("\x03")
	select {
	case <-flood("\x1b[6n"): // asks the terminal where its cursor is
	case <-time.After(5 * time.Second):
		t.Fatal("after Ctrl+C the output still waits for the window")
	}
	m.until(t, "the last of the output", func() bool { return b.has(fmt.Sprintf("write s1 \x1b[%d;1R", s.rows)) })

	_ = s.term.SendInput("\r")
	done := flood("")
	select {
	case <-done:
		t.Error("the output of the next command is skipped too")
	case <-time.After(50 * time.Millisecond):
	}
	m.drawer.close()
	m.until(t, "the rest", func() bool {
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
}

func TestLatestOutput(t *testing.T) {
	var l latestOutput
	if !l.add("a") || l.add("b") {
		t.Error("the window must be told once")
	}
	if got := l.take(); got != "ab" {
		t.Errorf("got %q", got)
	}
	l.add("\x1b[31m" + strings.Repeat("é", maxShellOutput))
	l.add("\nend")
	if got := l.take(); got != "\x1b[0mend" {
		t.Errorf("got %d bytes, want only whole lines", len(got))
	}
	l.add(strings.Repeat("é", maxShellOutput) + "x")
	if got := l.take(); !utf8.ValidString(got) || !strings.HasSuffix(got, "éx") || len(got) > maxShellOutput+len("\x1b[0m") {
		t.Errorf("got %d bytes, valid: %v", len(got), utf8.ValidString(got))
	}
	if !l.add("c") || l.take() != "c" {
		t.Error("output after that is not whole")
	}
}

// podReads counts how often the pods are read.
type podReads struct {
	*fakeBridge
	n atomic.Int32
}

func (b *podReads) GetPods(ns string, fromWatch bool) ([]ipc.PodSummary, error) {
	b.n.Add(1)
	return b.fakeBridge.GetPods(ns, fromWatch)
}

// A hidden or minimised log window handles nothing until it is shown again.
func TestRefreshesDoNotPileUpWhileAWindowIsHidden(t *testing.T) {
	b := &podReads{fakeBridge: &fakeBridge{}}
	m := openMain(t, b)
	m.until(t, "the start", func() bool { return len(m.pods.items) > 0 && !m.pods.loading })
	for range 2 {
		before := b.n.Load()
		for range 100 {
			m.Emit(ipc.EventClusterRefresh, ipc.RefreshFromWatch)
			m.Emit(ipc.EventClusterRefresh)
		}
		m.until(t, "the pods", func() bool { return b.n.Load() > before && !m.pods.loading })
		if got := b.n.Load() - before; got != 2 { // one of each kind
			t.Errorf("read the pods %d times, want 2", got)
		}
	}
}
