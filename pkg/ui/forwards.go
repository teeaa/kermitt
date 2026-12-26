package ui

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

const (
	forwardID  = "forward"  // the dialog that starts one
	forwardsID = "forwards" // the list of those that are open
)

var tcpPortRe = regexp.MustCompile(`(?:^|[\s,])(\d+)(?::\d+)?/TCP`)

// tcpPorts reads the ports from texts like "8080/TCP (http)" or "80:30080/TCP, 53/UDP".
func tcpPorts(texts ...string) []string {
	var ports []string
	for _, found := range tcpPortRe.FindAllStringSubmatch(strings.Join(texts, ", "), -1) {
		if !slices.Contains(ports, found[1]) {
			ports = append(ports, found[1])
		}
	}
	return ports
}

// portNumber reads a port that the user typed.
func portNumber(s string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	return n, err == nil && n >= 1 && n <= 65535
}

// usualLocalPort is the same port on this computer, or "" (any free one) where only an administrator may use it.
func usualLocalPort(port string) string {
	if n, ok := portNumber(port); ok && n >= 1024 {
		return strconv.Itoa(n)
	}
	return ""
}

func (m *mainWindow) forwardPodItem(p ipc.PodSummary) menuItem {
	return menuItem{icon: lucide.Cable, label: "Forward port…", disabled: m.switching, do: func() {
		context, offer := m.context, m.openForward("Pod", p.Namespace, p.Name)
		async(m.win, func() ([]ipc.ContainerDetail, error) {
			return m.Bridge.GetContainerDetails(context, p.Namespace, p.Name)
		}, func(all []ipc.ContainerDetail, err error) {
			var ports []string
			for _, c := range all { // none after an error; the port can still be typed
				ports = append(ports, c.Ports...)
			}
			offer(tcpPorts(ports...))
		})
	}}
}

func (m *mainWindow) forwardServiceItem(s ipc.ServiceSummary) menuItem {
	return menuItem{icon: lucide.Cable, label: "Forward port…", disabled: m.switching, do: func() {
		m.openForward("Service", s.Namespace, s.Name)(tcpPorts(s.Ports))
	}}
}

// openForward asks which port of a pod or service to forward. The function it returns offers ports to pick.
func (m *mainWindow) openForward(kind, namespace, name string) (offer func([]string)) {
	context, running, failure, localTyped := m.context, false, "", false
	var known []string
	var open func() bool
	port, local := fluidui.NewProperty(""), fluidui.NewProperty("")
	redraw := func() { m.redraw("forward-ports", "forward-error", "forward-footer") }
	portChanged := func(to string) {
		if !localTyped {
			m.setField("forward-local", local, usualLocalPort(to))
		}
		redraw()
	}
	run := func() {
		if running || m.switching {
			return
		}
		request := ipc.PortForwardRequest{ContextName: context, Namespace: namespace, Kind: kind, Name: name}
		var ok, okLocal bool
		request.Port, ok = portNumber(port.Get())
		request.LocalPort, okLocal = portNumber(local.Get())
		if !ok || !okLocal && strings.TrimSpace(local.Get()) != "" {
			failure = "A port is a number from 1 to 65535."
			redraw()
			return
		}
		running, failure = true, ""
		redraw()
		async(m.win, func() (*ipc.PortForward, error) { return m.Bridge.StartPortForward(request) }, func(f *ipc.PortForward, err error) {
			running = false
			if err != nil {
				failure = errorText(err)
				if open() {
					redraw()
				} else {
					m.reportIn(fmt.Sprintf("forward a port of %q", name), namespace, err)
				}
				return
			}
			if open() {
				m.close(forwardID)
			}
			m.toast(fmt.Sprintf("%s now leads to port %d of %s", forwardAddress(*f), f.Port, f.Name))
		})
	}
	field := func(id, label, placeholder string, value *fluidui.Property[string], changed func(string)) fluidui.Element {
		e := fluidui.NewInput(fluidui.InputProps{Placeholder: placeholder, OnChange: func(s string) {
			value.Set(s)
			changed(s)
		}}).BindValue(value).ID(id).Width(fluidui.Px(160)).Height(fluidui.Px(controlH)).AccessibleName(label)
		e.Widget.OnKey = func(key fluidui.Key, _ fluidui.Modifiers) bool {
			if key == fluidui.KeyEnter {
				m.post(run)
			}
			return key == fluidui.KeyEnter
		}
		return e
	}
	m.open(dialog{id: forwardID, title: "Forward port", description: kind + " " + name + " in " + namespace, width: 460, footer: "forward-footer", focus: "forward-port"},
		m.labelled("Port of the "+strings.ToLower(kind), field("forward-port", "Port of the "+strings.ToLower(kind), "8080", port, portChanged), ""),
		m.region("forward-ports", func() fluidui.Element {
			if len(known) < 2 {
				return row()
			}
			var all []choice
			for _, p := range known {
				all = append(all, choice{value: p, label: p})
			}
			return row(m.segmented("Ports it has", all, strings.TrimSpace(port.Get()), func(to string) {
				m.setField("forward-port", port, to)
				portChanged(to)
			})).Wrap()
		}),
		m.labelled("Port on this computer", field("forward-local", "Port on this computer", "Any free port", local, func(string) { localTyped = true }),
			"Only programs on this computer can use it."),
		m.region("forward-error", func() fluidui.Element { return m.notice(failure, toneBad) }),
		m.region("forward-footer", func() fluidui.Element {
			do := button("Forward port", fluidui.Default, noIcon, run).Disabled(running || m.switching || strings.TrimSpace(port.Get()) == "")
			if running {
				do = row(fluidui.NewSpinner().Width(fluidui.Px(16)).Height(fluidui.Px(16)), do).Gap(8)
			}
			return row(spacer(), button("Cancel", fluidui.Outline, noIcon, func() { m.close(forwardID) }), do).Gap(8)
		}))
	open = m.stillOpen(forwardID)
	return func(ports []string) {
		if !open() {
			return
		}
		known = ports
		if len(known) > 0 && port.Get() == "" {
			m.setField("forward-port", port, known[0])
			portChanged(known[0])
		}
		redraw()
	}
}

// ---- Open forwards ----

func forwardAddress(f ipc.PortForward) string { return fmt.Sprintf("127.0.0.1:%d", f.LocalPort) }

func (m *mainWindow) forwardsChanged(c ipc.PortForwardsChanged) {
	m.forwards = slices.SortedFunc(slices.Values(c.Active), func(a, b ipc.PortForward) int { return cmp.Compare(a.LocalPort, b.LocalPort) })
	if c.Lost != nil {
		m.toast(fmt.Sprintf("The port forward from %s to %s has ended", forwardAddress(*c.Lost), c.Lost.Name))
	}
	if len(m.forwards) == 0 {
		m.close(forwardsID)
	}
	m.redraw("topbar", "forwards-list")
}

// forwardsButton opens the list of port forwards, in the top bar.
func (m *mainWindow) forwardsButton() fluidui.Element {
	label := fmt.Sprintf("%d port %s", len(m.forwards), plural(len(m.forwards), "forward"))
	return m.pressable(
		row(icon(lucide.Cable, 16, m.pal.accent), text(label, textBody, m.pal.text)).Gap(6).Padding(0, 12).Height(fluidui.Px(controlH)).Radius(6).NoShrink().ID("show-forwards"),
		label, false, func() {
			if len(m.forwards) == 0 { // the last one ended just now
				return
			}
			m.openPopover(forwardsID, "show-forwards", 380, "copy-"+m.forwards[0].ID, m.region("forwards-list", m.forwardsList))
		})
}

func (m *mainWindow) forwardsList() fluidui.Element {
	var rows []fluidui.Element
	for _, f := range m.forwards {
		address := forwardAddress(f)
		rows = append(rows, row(
			stack(
				text(address, textBody, m.pal.text).WithFontFamily(fluidui.MonospaceFont),
				clipped(fmt.Sprintf("%s %s, port %d", f.Kind, f.Name, f.Port), textBody, m.pal.muted),
			).Gap(2).Grow(1).MinWidth(fluidui.Px(0)),
			iconButton("Copy "+address, lucide.Copy, controlH, func() { m.copy(address, fmt.Sprintf("Copied %q", address)) }).ID("copy-"+f.ID),
			iconButton("Stop "+address, lucide.CircleStop, controlH, func() {
				async(m.win, func() (struct{}, error) { return struct{}{}, m.Bridge.StopPortForward(f.ID) }, func(_ struct{}, err error) {
					m.reportIn("stop the port forward to "+strconv.Quote(f.Name), f.Namespace, err)
				})
			}).ID("stop-"+f.ID),
		).Gap(4).Padding(6, 4, 6, 8))
	}
	return m.scroll("forwards-scroll", stack(rows...).Padding(4).Fluid()).Height(fluidui.Px(min(320, float64(len(rows))*52+8))).Fluid()
}
