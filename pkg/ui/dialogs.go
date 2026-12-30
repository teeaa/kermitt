package ui

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/teeaa/wails-shared/files"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// confirmation asks before something is changed in a cluster.
type confirmation struct {
	parent          string // the dialog that asks, if any
	title           string // the action, such as "Delete pod"; also the text of the button that runs it
	namespace, name string
	description     string // what will happen
	danger          bool
	forcible        bool // offers to delete at once
	// run does it in the context that was on screen when the user was asked, and returns what to say.
	run  func(context string, force bool) (string, error)
	done func()
	// proceed, instead of run and done, closes the dialog and starts something that shows its own progress.
	proceed func()
}

func (m *mainWindow) confirm(c confirmation) {
	const id = "confirm"
	context, force, running, failure := m.context, false, false, ""
	env, _ := m.prefs.environment(context)
	mustType, typed := c.danger && env == envProduction && m.prefs.typeToDelete(), ""
	blocked := func() bool { return running || m.switching || mustType && strings.TrimSpace(typed) != c.name }
	var open func() bool
	run := func() {
		if blocked() {
			return
		}
		if c.proceed != nil {
			m.close(id)
			c.proceed()
			return
		}
		running, failure = true, ""
		m.redraw("confirm-footer", "confirm-error")
		async(m.win, func() (string, error) { return c.run(context, force) }, func(said string, err error) {
			running = false
			if err != nil {
				failure = errorText(err)
				if open() {
					m.redraw("confirm-footer", "confirm-error")
				} else {
					m.reportIn(strings.ToLower(c.title[:1])+c.title[1:]+" "+strconv.Quote(c.name), c.namespace, err)
				}
				return
			}
			if open() {
				m.close(id)
			}
			m.toast(said)
			if context == m.context && c.done != nil {
				c.done()
			}
		})
	}
	facts := []fluidui.Element{}
	for _, f := range [][2]string{{"Name", c.name}, {"Namespace", c.namespace}, {"Context", cmp.Or(context, "current")}} {
		facts = append(facts, m.fact(f[0], f[1], 90))
	}
	content := []fluidui.Element{stack(facts...).Gap(4), text(c.description, textBody, m.pal.text)}
	if c.forcible {
		content = append(content, stack(
			m.checkbox("Force delete", false, func(on bool) { force = on }),
			text("Stops the containers at once, without time to shut down cleanly.", textBody, m.pal.muted).Padding(0, 0, 0, 24),
		).Gap(2))
	}
	focus := "confirm-cancel" // the safe choice
	if mustType {
		focus = "confirm-name"
		label := "Type " + c.name + " to confirm this in production"
		content = append(content, m.labelled(label, fluidui.NewInput(fluidui.InputProps{OnChange: func(s string) {
			typed = s
			m.redraw("confirm-footer")
		}}).ID(focus).Height(fluidui.Px(controlH)).WithFontFamily(fluidui.MonospaceFont).AccessibleName(label).Fluid(), ""))
	}
	content = append(content,
		m.region("confirm-error", func() fluidui.Element { return m.notice(failure, toneBad) }),
		m.region("confirm-footer", func() fluidui.Element {
			variant := fluidui.Default
			if c.danger {
				variant = fluidui.Destructive
			}
			do := button(c.title, variant, noIcon, run).ID("confirm-do").Disabled(blocked())
			if running {
				do = row(fluidui.NewSpinner().Width(fluidui.Px(16)).Height(fluidui.Px(16)), do).Gap(8)
			}
			return row(spacer(), button("Cancel", fluidui.Outline, noIcon, func() { m.close(id) }).ID("confirm-cancel").Disabled(running), do).Gap(8)
		}))
	m.open(dialog{id: id, parent: c.parent, title: c.title, width: 460, footer: "confirm-footer", focus: focus, back: func() bool { return running }}, content...)
	open = m.stillOpen(id)
}

const settingsWarningID = "settings-warning"

// warnAboutSettings tells that Kermitt started without the saved settings, if it did.
func (m *mainWindow) warnAboutSettings() {
	err := m.prefs.store.LoadError()
	if err == nil {
		return
	}
	title, note := "Could not read your settings", "Kermitt uses the default settings for now. Changes are not saved, so that your file stays as it is. Fix the problem below and start Kermitt again."
	if _, ok := errors.AsType[*files.DamagedError](err); ok {
		title, note = "Your settings are damaged", "Kermitt started with the default settings and moved the damaged file aside. To restore it, quit Kermitt, repair the file and name it settings.json again."
	}
	m.open(dialog{id: settingsWarningID, title: title, width: 520, footer: "settings-warning-footer", focus: "settings-warning-ok", stayOpen: true},
		text(note, textBody, m.pal.text),
		m.notice(err.Error(), toneBad),
		row(spacer(), button("OK", fluidui.Default, noIcon, func() { m.close(settingsWarningID) }).ID("settings-warning-ok")).ID("settings-warning-footer"))
}

// fact is a label and a value beside it.
func (w *win) fact(label, value string, width float64) fluidui.Element {
	return row(
		text(label, textBody, w.pal.muted).Width(fluidui.Px(width)).NoShrink(),
		text(value, textBody, w.pal.text).WithFontFamily(fluidui.MonospaceFont).Grow(1).MinWidth(fluidui.Px(0)),
	).Align(fluidui.AlignStart).Gap(8)
}

// notice is a message in a coloured box; without text it takes no room.
func (w *win) notice(message string, tone statusTone) fluidui.Element {
	if message == "" {
		return row()
	}
	glyph, mark, ink, background := w.pal.look(tone)
	if tone == toneBad {
		glyph = lucide.TriangleAlert
	}
	return row(icon(glyph, 16, mark), text(message, textBody, ink).Grow(1).MinWidth(fluidui.Px(0))).
		Align(fluidui.AlignStart).Gap(8).Padding(12).Radius(8).Background(fluidui.Solid(background))
}

func (w *win) checkbox(label string, on bool, do func(bool)) fluidui.Element {
	id := "check:" + label
	return row(
		fluidui.NewCheckbox(fluidui.CheckboxProps{Checked: on, OnChange: do}).ID(id).AccessibleName(label).NoShrink(),
		fluidui.NewLabel(label).For(id).FontSize(textBody).Color(w.pal.text),
	).Gap(8).NoShrink()
}

func (m *mainWindow) openScale(w workload, done func()) {
	const id = "scale"
	context, count := m.context, w.total // count is -1 while the field has no valid number
	input := fluidui.NewProperty(strconv.Itoa(count))
	set := func(n int) {
		count = max(0, min(math.MaxInt32, n)) // Kubernetes stores it as a 32-bit integer
		m.setField("scale-count", input, strconv.Itoa(count))
		m.redraw("scale-presets", "scale-note", "scale-footer")
	}
	scale := func(to int) {
		one := map[string]string{"Deployment": "deployment"}[w.kind]
		one = cmp.Or(one, w.kind)
		async(m.win, func() (struct{}, error) {
			return struct{}{}, m.Bridge.ScaleWorkload(context, w.namespace, w.kind, w.name, int32(to))
		}, func(_ struct{}, err error) {
			m.reportIn(fmt.Sprintf("scale %s %q", one, w.name), w.namespace, err)
			if err == nil {
				m.toast(fmt.Sprintf("Scaled %s %q to %d %s", one, w.name, to, plural(to, "replica")))
			}
			if context == m.context {
				done()
			}
		})
	}
	var open func() bool
	run := func() {
		if !open() || count < 0 || count == w.total || m.switching { // a second Enter may come before the first has run
			return
		}
		to := count
		m.close(id)
		if env, _ := m.prefs.environment(context); to == 0 && env == envProduction {
			m.confirm(confirmation{title: "Scale to 0", danger: true, namespace: w.namespace, name: w.name, proceed: func() { scale(to) },
				description: "This stops every pod of this workload, until it is scaled up again."})
			return
		}
		scale(to)
	}
	field := fluidui.NewInput(fluidui.InputProps{OnChange: func(s string) {
		count = -1
		if n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 31); err == nil {
			count = int(n)
		}
		m.redraw("scale-presets", "scale-note", "scale-footer")
	}, OnCommit: func(string) { m.post(run) }}).BindValue(input).ID("scale-count").Width(fluidui.Px(128)).Height(fluidui.Px(controlH)).AccessibleName("Replicas")
	m.open(dialog{id: id, title: "Scale " + w.name, description: w.kind + " in " + w.namespace, width: 460, footer: "scale-footer", focus: "scale-count"},
		row(text("Replicas", textBody, m.pal.text).Weight(500), text(fmt.Sprintf("(now %d)", w.total), textBody, m.pal.muted)).Gap(6),
		row(iconButton("One less", lucide.Minus, controlH, func() { set(count - 1) }), field, iconButton("One more", lucide.Plus, controlH, func() { set(count + 1) })).Gap(8),
		m.region("scale-presets", func() fluidui.Element {
			var presets []choice
			for _, n := range []string{"0", "1", "2", "3", "5", "10"} {
				presets = append(presets, choice{value: n, label: n})
			}
			return row(m.segmented("Common counts", presets, strconv.Itoa(count), func(n string) {
				to, _ := strconv.Atoi(n)
				set(to)
			}))
		}),
		m.region("scale-note", func() fluidui.Element {
			if count != 0 {
				return row()
			}
			return m.notice("Scaling to 0 stops every pod of this workload.", toneWarn)
		}),
		m.region("scale-footer", func() fluidui.Element {
			label := "Scale"
			if count >= 0 {
				label = fmt.Sprintf("Scale to %d %s", count, plural(count, "replica"))
			}
			return row(spacer(), button("Cancel", fluidui.Outline, noIcon, func() { m.close(id) }),
				button(label, fluidui.Default, noIcon, run).ID("scale-do").Disabled(count < 0 || count == w.total || m.switching)).Gap(8)
		}))
	open = m.stillOpen(id)
}

// ---- Pins ----

var pinEmojis = []string{"🚀", "🔐", "⚡", "📦", "🐞", "🛑", "🌐", "💾", "🛡️", "⚙️", "📊", "🔍", "🎯", "🔥"}

func (m *mainWindow) newPin() {
	ns := m.namespace
	if ns == "all" {
		ns = "default"
	}
	m.editPin(pin{Label: "Custom workload", Emoji: "⭐", Color: "amber", Context: cmp.Or(m.context, "default"), Namespace: ns, PodPattern: "*"})
}

// editPin changes a pin, or adds one that has no ID.
func (m *mainWindow) editPin(v pin) {
	const id = "pin"
	name, pattern, emoji := fluidui.NewProperty(v.Label), fluidui.NewProperty(v.PodPattern), fluidui.NewProperty(cmp.Or(v.Emoji, "📦"))
	was := v.Label
	save := func() {
		v.Label = cmp.Or(strings.TrimSpace(name.Get()), was)
		v.Emoji = cmp.Or(strings.TrimSpace(emoji.Get()), "📦")
		v.PodPattern = strings.TrimSpace(pattern.Get())
		m.prefs.savePin(v)
		m.close(id)
	}
	field := func(fieldID, label string, value *fluidui.Property[string]) fluidui.Element {
		// Enter presses the primary button of the footer, so saving on commit too would add a new pin twice.
		return fluidui.NewInput(fluidui.InputProps{}).BindValue(value).ID(fieldID).Height(fluidui.Px(controlH)).AccessibleName(label)
	}
	title := "Edit pin"
	footer := []fluidui.Element{spacer(), button("Cancel", fluidui.Outline, noIcon, func() { m.close(id) }), button("Save pin", fluidui.Default, noIcon, save)}
	if v.ID == "" {
		title = "New pin"
	} else {
		footer = append([]fluidui.Element{button("Delete pin", fluidui.Ghost, lucide.Trash, func() {
			m.prefs.deletePin(v.ID)
			m.close(id)
		})}, footer...)
	}
	m.open(dialog{id: id, title: title, description: v.Namespace + " in " + v.Context, width: 480, footer: "pin-footer", focus: "pin-name", stayOpen: true},
		m.labelled("Name", field("pin-name", "Name", name).Fluid(), ""),
		m.labelled("Pods to show", field("pin-pattern", "Pods to show", pattern).Placeholder("redis-*").WithFontFamily(fluidui.MonospaceFont).Fluid(), "The start of the pod names. Use * for all pods."),
		m.labelled("Emoji", row(
			field("pin-emoji", "Emoji", emoji).Width(fluidui.Px(52)).NoShrink(),
			m.region("pin-emojis", func() fluidui.Element {
				var all []fluidui.Element
				for _, e := range pinEmojis {
					all = append(all, m.pressable(row(text(e, 14, m.pal.text)).Justify(fluidui.JustifyCenter).Width(fluidui.Px(controlH)).Height(fluidui.Px(controlH)).Radius(6), e, e == emoji.Get(), func() {
						m.setField("pin-emoji", emoji, e)
						m.redraw("pin-emojis")
					}))
				}
				return row(all...).Wrap().Gap(4)
			}).Grow(1).MinWidth(fluidui.Px(0)),
		).Align(fluidui.AlignStart).Gap(8), ""),
		m.labelled("Colour", m.region("pin-colours", func() fluidui.Element {
			var all []fluidui.Element
			for _, c := range pinColors {
				e := row(row().Width(fluidui.Px(12)).Height(fluidui.Px(12)).Radius(6).Background(fluidui.Solid(rgb(c.rgb))), text(c.name, textBody, m.pal.text)).
					Gap(8).Padding(0, 8).Width(fluidui.Px(100)).Height(fluidui.Px(controlH)).Radius(6)
				if v.Color == c.id {
					e = e.Border(2, fluidui.Solid(m.pal.accent))
				}
				all = append(all, m.pressable(e, c.name, v.Color == c.id, func() {
					v.Color = c.id
					m.redraw("pin-colours")
				}))
			}
			return row(all...).Wrap().Gap(4)
		}), ""),
		row(footer...).Gap(8).ID("pin-footer"))
}

// labelled is a control with its label above it, and help below it.
func (w *win) labelled(label string, control fluidui.Element, help string) fluidui.Element {
	parts := []fluidui.Element{text(label, textBody, w.pal.text).Weight(500), control}
	if help != "" {
		parts = append(parts, text(help, textBody, w.pal.muted))
	}
	return stack(parts...).Gap(4)
}
