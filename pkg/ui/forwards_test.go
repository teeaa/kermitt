package ui

import (
	"slices"
	"testing"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

func TestTCPPorts(t *testing.T) {
	for _, tt := range []struct {
		texts, want []string
	}{
		{[]string{"8080/TCP (http)", "53/UDP", "9090/TCP", "8080/TCP"}, []string{"8080", "9090"}},
		{[]string{"80:30080/TCP, 53:30053/UDP, 443/TCP"}, []string{"80", "443"}},
		{[]string{"80:30080/TCP,443:30443/TCP"}, []string{"80", "443"}},
		{[]string{"-"}, nil},
	} {
		if got := tcpPorts(tt.texts...); !slices.Equal(got, tt.want) {
			t.Errorf("tcpPorts(%q) = %q, want %q", tt.texts, got, tt.want)
		}
	}
}

func TestForwardingPorts(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	settle := func() {
		t.Helper()
		frames := 0
		m.until(t, "a few frames", func() bool { frames++; return frames > 4 })
	}
	value := func(id string) string {
		w, _ := m.ui.Lookup(id)
		return w.Text
	}

	m.forwardPodItem(fakePods()[0]).do()
	m.until(t, "the pod's ports", func() bool { return value("forward-port") == "8080" && value("forward-local") == "8080" })
	_ = m.ui.Focus("forward-local")
	_ = m.ui.SetSelection("forward-local", 0, 4)
	m.ui.TextInput("9999")
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	m.until(t, "the refusal", func() bool { return b.has("forward acme-prod Pod default/api-7d9f8b6c5d-x2x9k 8080 to 9999") })
	settle()
	if !m.isOpen(forwardID) || len(m.forwards) != 0 {
		t.Fatalf("dialog open %v, forwards %v", m.isOpen(forwardID), m.forwards)
	}
	_ = m.ui.SetSelection("forward-local", 0, 4)
	m.ui.TextInput("7000")
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	m.until(t, "the forward", func() bool { return len(m.forwards) == 1 && !m.isOpen(forwardID) })

	m.forwardServiceItem(ipc.ServiceSummary{Namespace: "default", Name: "web", Ports: "80:30080/TCP"}).do()
	m.until(t, "the service's port", func() bool { return value("forward-port") == "80" })
	if got := value("forward-local"); got != "" {
		t.Errorf("proposes port %s, which needs an administrator", got)
	}
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	m.until(t, "the second forward", func() bool { return b.has("forward acme-prod Service default/web 80 to 0") && len(m.forwards) == 2 })
	settle()

	click := func(id string) {
		t.Helper()
		at, ok := m.ui.Bounds(id)
		if !ok {
			t.Fatalf("no button %q", id)
		}
		m.ui.PointerDown(at.X+5, at.Y+5)
		settle()
		m.ui.PointerUp(at.X+5, at.Y+5)
		settle()
	}
	click("show-forwards")
	m.until(t, "the list", func() bool { return m.isOpen(forwardsID) })
	settle()
	click("stop-api-7d9f8b6c5d-x2x9k")
	m.until(t, "one to stop", func() bool { return len(m.forwards) == 1 && m.forwards[0].Name == "web" })
	settle()
	if !m.isOpen(forwardsID) {
		t.Error("stopping one closed the list")
	}
	click("stop-web")
	m.until(t, "the list to close", func() bool { return len(m.forwards) == 0 && !m.isOpen(forwardsID) })
}
