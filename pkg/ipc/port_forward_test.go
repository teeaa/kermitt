package ipc

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/teeaa/kermitt/internal/testkube"
)

type forwardEvents chan PortForwardsChanged

func (e forwardEvents) Emit(name string, data ...any) {
	if name == EventPortForwardsChanged {
		e <- data[0].(PortForwardsChanged)
	}
}

func (e forwardEvents) next(t *testing.T) PortForwardsChanged {
	t.Helper()
	select {
	case c := <-e:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no event about port forwards")
		return PortForwardsChanged{}
	}
}

func TestPortForwards(t *testing.T) {
	drop := make(chan struct{})
	serve := func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/portforward") {
			w.Header().Del("Content-Type")
			testkube.ServePortForward(w, r, drop)
			return
		}
		_, _ = io.WriteString(w, `{"kind":"List","apiVersion":"v1","items":[]}`)
	}
	b := newBridgeFor(t, apiContext{"dev", newFakeAPI(t, serve)}, apiContext{"prod", newFakeAPI(t, serve)})
	events := make(forwardEvents, 20)
	b.emitter = events
	request := PortForwardRequest{ContextName: "dev", Namespace: "ns", Kind: "Pod", Name: "api", Port: 8080}
	start := func() *PortForward {
		t.Helper()
		f, err := b.StartPortForward(request)
		if err != nil {
			t.Fatal(err)
		}
		if c := events.next(t); len(c.Active) == 0 || c.Active[len(c.Active)-1] != *f || c.Lost != nil {
			t.Fatalf("started %+v, but the event says %+v", f, c)
		}
		return f
	}

	first, second := start(), start()
	taken := request
	taken.LocalPort = first.LocalPort
	if _, err := b.StartPortForward(taken); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("Port %d on this computer", first.LocalPort)) {
		t.Errorf("a port in use gives %v", err)
	}
	if err := b.StopPortForward(first.ID); err != nil {
		t.Fatal(err)
	}
	if c := events.next(t); len(c.Active) != 1 || c.Active[0] != *second || c.Lost != nil {
		t.Errorf("after a stop: %+v", c)
	}

	if err := b.SwitchContext("prod"); err != nil {
		t.Fatal(err)
	}
	if c := events.next(t); len(c.Active) != 0 || c.Lost != nil {
		t.Errorf("after a switch: %+v", c)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", second.LocalPort))
		if err != nil {
			break
		}
		_ = conn.Close()
		if time.Now().After(deadline) {
			t.Fatal("a forward outlives the switch")
		}
	}
	if _, err := b.StartPortForward(request); err == nil {
		t.Error("forwarded to a context that is not active")
	}

	request.ContextName = "prod"
	third := start()
	close(drop)
	if c := events.next(t); len(c.Active) != 0 || c.Lost == nil || *c.Lost != *third {
		t.Errorf("after the connection was lost: %+v", c)
	}
}
