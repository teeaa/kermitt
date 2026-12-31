package ui

import (
	"fmt"
	"image/color"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

const settingsID = "settings"

type settingsDialog struct {
	m        *mainWindow
	tab      string
	tested   *time.Timer              // runs while the button says that the test alert was sent
	fonts    []fluidui.SelectOption   // nil until they are found
	sample   []func() fluidui.Element // the example log lines
	sampleOf string                   // the font, size and colours that the sample is or will be drawn in
}

func (m *mainWindow) openSettings() {
	if m.isOpen(settingsID) {
		return
	}
	d := &settingsDialog{m: m, tab: "appearance"}
	m.open(dialog{id: settingsID, title: "Settings", width: 600, height: max(420, m.ui.Viewport.H*.8)},
		m.region("settings-tabs", func() fluidui.Element {
			return row(m.segmented("Settings", []choice{{value: "appearance", label: "Appearance"}, {value: "tools", label: "Quick tools"}, {value: "alerts", label: "Alerts"}, {value: "safety", label: "Safety"}, {value: "agents", label: "Agents"}}, d.tab, func(tab string) {
				d.tab = tab
				m.redraw("settings-tabs", "settings-body")
			}))
		}),
		m.region("settings-body", d.body).Grow(1).MinHeight(fluidui.Px(0)))
	async(m.win, func() ([]fluidui.SelectOption, error) { return installedFonts(), nil }, func(fonts []fluidui.SelectOption, _ error) {
		d.fonts = fonts
		d.redraw()
	})
}

func (d *settingsDialog) redraw() { d.m.redraw("settings-body") }

func (d *settingsDialog) body() fluidui.Element {
	var sections []fluidui.Element
	switch d.tab {
	case "appearance":
		sections = d.appearance()
	case "tools":
		sections = d.tools()
	case "safety":
		sections = d.safety()
	case "agents":
		sections = d.agents()
	default:
		sections = d.alerts()
	}
	return d.m.scroll("settings-scroll-"+d.tab, stack(sections...).Gap(28).Padding(2, 12, 2, 2).Fluid()).Fill()
}

func (d *settingsDialog) section(title string, action fluidui.Element, children ...fluidui.Element) fluidui.Element {
	heading := row(text(title, 14, d.m.pal.text).Weight(600), spacer(), action).Height(fluidui.Px(smallH))
	return stack(append([]fluidui.Element{heading}, children...)...).Gap(10)
}

// setting is a label with its control on the right.
func (d *settingsDialog) setting(label string, control fluidui.Element) fluidui.Element {
	return row(text(label, textBody, d.m.pal.text), spacer(), control).Gap(16).MinHeight(fluidui.Px(controlH))
}

func (d *settingsDialog) small(label string, do func()) fluidui.Element {
	return button(label, fluidui.Ghost, noIcon, do).Height(fluidui.Px(smallH))
}

// ---- Appearance ----

func (d *settingsDialog) appearance() []fluidui.Element {
	m, p, prefs := d.m, d.m.pal, d.m.prefs
	mode := prefs.themeMode()
	var presets []fluidui.Element
	for _, t := range themePresets {
		c := presetPalette(t.id)
		var swatches []fluidui.Element
		for _, ink := range []color.NRGBA{c.app, c.surface, c.accent} {
			swatches = append(swatches, row().Width(fluidui.Px(16)).Height(fluidui.Px(16)).Background(fluidui.Solid(ink)))
		}
		mark := row().Width(fluidui.Px(16))
		if prefs.themePreset() == t.id {
			mark = icon(lucide.Check, 16, p.accent)
		}
		presets = append(presets, m.pressable(
			row(mark, row(swatches...).Border(1, fluidui.Solid(p.strong)), text(t.name, textBody, p.text)).Gap(10).Padding(0, 8).Radius(6).Width(fluidui.Px(262)).Height(fluidui.Px(controlH)),
			t.name, prefs.themePreset() == t.id, func() { prefs.set(themePresetKey, t.id) }))
	}
	colours := "Dark colours"
	if mode == "light" {
		colours += " (not used in light mode)"
	}

	fonts := d.fonts
	if fonts == nil {
		fonts = []fluidui.SelectOption{prefs.logFont().option()}
	}
	size := prefs.logFontSize()
	resize := func(by float64) func() {
		return func() {
			prefs.setNumber(logFontSizeKey, size+by)
			d.redraw()
		}
	}
	density := "comfortable"
	if prefs.compact() {
		density = "compact"
	}
	d.drawSample()
	example := stack().Padding(12).Radius(8).Background(fluidui.Solid(p.terminal)).Border(1, fluidui.Solid(p.line)).AccessibleName("Example log lines")
	for _, l := range d.sample {
		example.Children = append(example.Children, l())
	}

	return []fluidui.Element{
		d.section("Theme", row(),
			d.setting("Mode", m.segmented("Mode", []choice{{value: "dark", label: "Dark"}, {value: "light", label: "Light"}, {value: "system", label: "Same as system"}}, mode, func(to string) {
				prefs.set(themeModeKey, to)
			})),
			stack(text(colours, textBody, p.text), row(presets...).Wrap().Gap(4)).Gap(4),
			// Saved when it is let go: the new theme draws this dialog again, which would end the drag
			d.setting("Extra contrast", fluidui.NewSlider(fluidui.SliderProps{Value: prefs.contrast(), Max: maxContrast, Step: 5, OnCommit: func(to float64) {
				m.post(func() { prefs.setNumber(themeContrastKey, to) })
			}}).ID("settings-contrast").Width(fluidui.Px(190)).AccessibleName("Extra contrast"))),
		d.section("Tables", row(),
			d.setting("Row height", m.segmented("Row height", []choice{{value: "comfortable", label: "Comfortable"}, {value: "compact", label: "Compact"}}, density, func(to string) {
				prefs.set(densityKey, to)
				d.redraw()
			}))),
		d.section("Logs", d.small("Reset font", func() {
			prefs.set(logFontKey, logFonts[0].id)
			prefs.setNumber(logFontSizeKey, logFontDefault)
			d.redraw()
		}),
			d.setting("Font", fluidui.NewSelect(fluidui.SelectProps{Value: prefs.logFont().id, Options: fonts, OnChange: func(id string) {
				prefs.set(logFontKey, id)
				d.redraw()
				m.toast("Windows opened from now on use this font")
			}}).Width(fluidui.Px(190)).Height(fluidui.Px(controlH)).AccessibleName("Font")),
			d.setting("Text size", row(
				iconButton("Smaller text", lucide.Minus, controlH, resize(-1)).Disabled(size <= logFontMin),
				row(text(fmt.Sprintf("%g px", size), textBody, p.text)).Justify(fluidui.JustifyCenter).Width(fluidui.Px(48)),
				iconButton("Larger text", lucide.Plus, controlH, resize(1)).Disabled(size >= logFontMax),
			).Gap(4)),
			example),
	}
}

// drawSample draws the example log lines if they would look different now. The font is read and drawn beside
// the UI thread, and the lines from before stay until then.
func (d *settingsDialog) drawSample() {
	p, f, size, scale := d.m.pal, d.m.prefs.logFont(), d.m.prefs.logFontSize()*d.m.prefs.zoom(), d.m.scale()
	_, warn, _, _ := p.look(toneWarn)
	_, bad, _, _ := p.look(toneBad)
	of := fmt.Sprint(f.id, size, scale, p.text, warn, bad)
	if of == d.sampleOf {
		return
	}
	d.sampleOf = of
	async(d.m.win, func() ([]func() fluidui.Element, error) {
		draw := f.sampler(size, scale)
		return []func() fluidui.Element{
			draw("INFO  Listening on :8080", p.text), draw("WARN  Slow query: 142 ms", warn), draw("ERROR Connection to redis:6379 timed out", bad),
		}, nil
	}, func(lines []func() fluidui.Element, _ error) {
		if of == d.sampleOf {
			d.sample = lines
			d.redraw()
		}
	})
}

// ---- Quick tools ----

func (d *settingsDialog) tools() []fluidui.Element {
	p, prefs := d.m.pal, d.m.prefs
	chosen := prefs.quickTools()
	// In the order of the buttons, so that moving one is seen here too
	all := slices.Clone(chosen)
	for _, t := range quickTools {
		if !slices.Contains(chosen, t) {
			all = append(all, t)
		}
	}
	rows := []fluidui.Element{line(p.line, false)}
	for i, t := range all {
		on := i < len(chosen)
		move := func(by int) func() {
			return func() {
				prefs.moveQuickTool(t, by)
				d.redraw()
			}
		}
		parts := []fluidui.Element{
			fluidui.NewCheckbox(fluidui.CheckboxProps{Checked: on, Disabled: on && len(chosen) == 1, OnChange: func(bool) { // one button always stays
				prefs.toggleQuickTool(t)
				d.redraw()
			}}).ID("tool-" + t.id).AccessibleName(t.label).NoShrink(),
			icon(t.icon, 16, p.muted),
			stack(text(t.label, textBody, p.text), text(t.description, textBody, p.muted)).Grow(1).MinWidth(fluidui.Px(0)),
		}
		if on {
			parts = append(parts,
				iconButton("Move "+t.label+" up", lucide.ArrowUp, smallH, move(-1)).Disabled(i == 0),
				iconButton("Move "+t.label+" down", lucide.ArrowDown, smallH, move(1)).Disabled(i == len(chosen)-1))
		}
		rows = append(rows, row(parts...).Gap(10).Padding(8, 0), line(p.line, false))
	}
	return []fluidui.Element{d.section("Buttons on each pod", d.small("Reset buttons", func() {
		prefs.set(quickToolsKey, "")
		d.redraw()
	}), stack(rows...))}
}

// ---- Alerts ----

func (d *settingsDialog) alerts() []fluidui.Element {
	m, s := d.m, d.m.prefs.alerts()
	check := func(label, detail string, on *bool, disabled bool) fluidui.Element {
		id := "alert-" + label
		ink := m.pal.text
		if disabled {
			ink = m.pal.dim
		}
		words := []fluidui.Element{fluidui.NewLabel(label).For(id).FontSize(textBody).Color(ink)}
		if detail != "" {
			words = append(words, text(detail, textBody, m.pal.muted))
		}
		return row(
			fluidui.NewCheckbox(fluidui.CheckboxProps{Checked: *on, Disabled: disabled, OnChange: func(to bool) {
				*on = to
				m.prefs.setJSON(alertsKey, s)
				d.redraw()
			}}).ID(id).AccessibleName(label).NoShrink(),
			stack(words...).Gap(2).Grow(1).MinWidth(fluidui.Px(0)),
		).Align(fluidui.AlignStart).Gap(10)
	}
	off := !s.Enabled
	test := "Send a test alert"
	if d.tested != nil {
		test = "Test alert sent"
	}
	return []fluidui.Element{
		check("Alert me about pods", "Watches the pods of the chosen namespace while Kermitt runs.", &s.Enabled, false),
		d.section("When", row(),
			check("A pod restarts", "Its restart count goes up.", &s.OnRestarted, off),
			check("A pod is replaced", "It is deleted and its controller starts a new one.", &s.OnRecreated, off),
			check("A pod fails", "It ends with an error, runs out of memory or keeps crashing.", &s.OnFailed, off)),
		d.section("What to do", row(),
			check("Show a desktop notification", "", &s.NativeNotification, off),
			check("Bring Kermitt to the front", "It also takes the keyboard focus from other apps.", &s.FocusWindow, off),
			check("Play a sound", "Only when a container whose logs are open goes away.", &s.Sound, off)),
		row(
			button(test, fluidui.Outline, noIcon, func() {
				if s.Sound {
					playChime()
				}
				m.alert(s, "Test alert", "Pod alerts will look like this.")
				stop(&d.tested)
				m.after(&d.tested, 2500*time.Millisecond, d.redraw)
				d.redraw()
			}).Disabled(off),
			button("Reset alerts", fluidui.Ghost, noIcon, func() {
				m.prefs.set(alertsKey, "")
				d.redraw()
			})).Gap(8),
	}
}

// ---- Safety ----

func (d *settingsDialog) safety() []fluidui.Element {
	m := d.m
	return []fluidui.Element{d.section("Production", row(),
		m.checkbox("Type the name before deleting something, scaling it to 0 or uploading files", m.prefs.typeToDelete(), func(on bool) { m.prefs.set(typeToDeleteKey, strconv.FormatBool(on)) }),
		text("Kermitt guesses from a context's name whether it is production. To set it yourself, open the list of contexts and press the label beside the name.", textBody, m.pal.muted))}
}

// ---- Agents ----

func (d *settingsDialog) agents() []fluidui.Element {
	m := d.m
	parts := []fluidui.Element{
		m.checkbox("Let AI agents on this computer connect", m.prefs.agentsAllowed(), func(on bool) {
			m.prefs.set(agentsKey, strconv.FormatBool(on))
			m.RunAgentServer()
			d.redraw()
		}),
		text("An agent such as Claude Code can then see what Kermitt shows, read logs, and open and mark them for you. It can't change a cluster, use a shell or read the values of Secrets.", textBody, m.pal.muted),
		text("What an agent reads goes to its AI provider, including log lines.", textBody, m.pal.muted),
	}
	if !m.prefs.agentsAllowed() {
		return []fluidui.Element{d.section("AI agents", row(), parts...)}
	}
	m.mu.Lock()
	problem := m.agentProblem
	m.mu.Unlock()
	if problem != nil {
		parts = append(parts, m.notice(problem.Error(), toneBad), row(button("Try again", fluidui.Outline, lucide.RotateCw, func() {
			m.RunAgentServer()
			d.redraw()
		})))
	}
	return []fluidui.Element{
		d.section("AI agents", row(), parts...),
		d.section("Connect Claude Code", row(),
			text("Run the setup command once in a terminal. Claude Code can then use Kermitt in all your projects, and opens it when needed.", textBody, m.pal.muted),
			row(
				button("Copy setup command", fluidui.Outline, lucide.Copy, func() {
					command, err := agentSetup()
					if err != nil {
						m.toast("Could not find out where Kermitt is: " + err.Error())
						return
					}
					m.copy(command, "Copied the setup command")
				}),
				button("New token", fluidui.Ghost, noIcon, func() {
					m.prefs.set(agentTokenKey, "")
					m.RunAgentServer()
					m.toast("Made a new token. The old one no longer works")
					d.redraw()
				}),
			).Gap(8)),
	}
}

// alert tells the user about pods in the ways that they chose.
func (m *mainWindow) alert(s alertSettings, title, message string) {
	if s.FocusWindow {
		m.FocusMain()
	}
	if s.NativeNotification {
		go func() {
			if err := m.Notify(title, message, false); err != nil {
				slog.Warn("[ALERTS] Could not show a notification", "error", err)
			}
		}()
	}
}
