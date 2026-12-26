package ui

import (
	"cmp"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

func formatBytes(n int64) string {
	const kb = 1024
	switch {
	case n < kb:
		return fmt.Sprintf("%d B", max(0, n))
	case n < kb*kb:
		return fmt.Sprintf("%.1f KB", float64(n)/kb)
	case n < kb*kb*kb:
		return fmt.Sprintf("%.2f MB", float64(n)/(kb*kb))
	}
	return fmt.Sprintf("%.2f GB", float64(n)/(kb*kb*kb))
}

const filesID = "files"

// fileCopy is the dialog that copies files to or from a container.
type fileCopy struct {
	m                       *mainWindow
	context, namespace, pod string
	container               string
	containers              []string
	upload, folders         bool
	remote, local           *fluidui.Property[string]
	running                 bool
	failure                 string
	done                    []copiedFile

	browsing bool
	loading  bool
	dir      string
	entries  []ipc.PodFileEntry
	problem  string
	listing  int // counts the reads, so that only the latest one is shown
	open     func() bool
}

type copiedFile struct{ from, to, size string }

func (m *mainWindow) openFiles(namespace, pod, container string, containers []string) *fileCopy {
	f := &fileCopy{
		m: m, context: m.context, namespace: namespace, pod: pod, containers: containers,
		remote: fluidui.NewProperty("/tmp/"), local: fluidui.NewProperty(""), dir: "/tmp",
	}
	f.setContainers(container, containers)
	if len(containers) == 0 {
		async(m.win, func() ([]ipc.ContainerDetail, error) { return m.Bridge.GetContainerDetails(f.context, namespace, pod) }, func(all []ipc.ContainerDetail, err error) {
			if err != nil { // copying still works, with the pod's default container
				f.failure = "Could not list the containers: " + errorText(err)
				f.redraw("files-result")
				return
			}
			names := make([]string, len(all))
			for i, c := range all {
				names[i] = c.Name
			}
			f.setContainers(f.container, names)
			f.redraw("files-direction")
		})
	}
	m.open(dialog{id: filesID, title: "Copy files", description: "Pod " + pod + " in " + namespace, width: 640, footer: "files-footer", stayOpen: true},
		m.region("files-direction", f.direction),
		m.region("files-remote", f.remotePart),
		m.region("files-local", f.localPart),
		m.region("files-result", f.result),
		m.region("files-footer", f.footer))
	f.open = m.stillOpen(filesID)
	return f
}

// redraw is for when something has been read or copied, as another dialog can be open by then.
func (f *fileCopy) redraw(ids ...string) {
	if f.open() {
		f.m.redraw(ids...)
	}
}

func (f *fileCopy) setContainers(chosen string, all []string) {
	f.containers = all
	if f.container = chosen; chosen == "" && len(all) > 0 {
		f.container = all[0]
	}
}

func (f *fileCopy) direction() fluidui.Element {
	value := "download"
	if f.upload {
		value = "upload"
	}
	parts := []fluidui.Element{f.m.segmented("Direction", []choice{{value: "download", label: "Download from pod"}, {value: "upload", label: "Upload to pod"}}, value, func(to string) {
		if f.running {
			return
		}
		f.upload, f.failure = to == "upload", ""
		f.m.redraw("files-direction", "files-remote", "files-local", "files-result", "files-footer")
	})}
	if len(f.containers) > 1 {
		options := make([]fluidui.SelectOption, len(f.containers))
		for i, c := range f.containers {
			options[i] = fluidui.SelectOption{Value: c, Label: c}
		}
		parts = append(parts, spacer(), text("Container", textBody, f.m.pal.text), fluidui.NewSelect(fluidui.SelectProps{
			Value: f.container, Options: options, Disabled: f.running, OnChange: func(to string) {
				f.container = to
				if f.browsing {
					f.list(f.dir)
				}
			},
		}).Width(fluidui.Px(200)).Height(fluidui.Px(controlH)).AccessibleName("Container"))
	}
	return row(parts...).Gap(8)
}

func (f *fileCopy) field(id, key, name string, value *fluidui.Property[string]) fluidui.Element {
	return f.m.historyInput(id, key, name, value, func(string) { f.m.redraw("files-footer") }).
		Placeholder("").WithFontFamily(fluidui.MonospaceFont).Grow(1).MinWidth(fluidui.Px(0))
}

func (f *fileCopy) remotePart() fluidui.Element {
	m := f.m
	label, example, browse := "File or folder in the container", "/var/log/app.log", "Browse"
	if f.upload {
		label, example = "Copy to, in the container", "/tmp/"
	}
	if f.browsing {
		browse = "Hide files"
	}
	var folders []fluidui.Element
	for _, dir := range []string{"/tmp", "/var/log", "/app", "/etc", "/"} {
		folders = append(folders, button(dir, fluidui.Outline, noIcon, func() {
			f.setRemote(strings.TrimSuffix(dir, "/") + "/")
			if f.browsing {
				f.list(dir)
			}
		}).Height(fluidui.Px(smallH)))
	}
	parts := []fluidui.Element{
		text(label, textBody, m.pal.text).Weight(500),
		row(f.field("files-remote-path", "cp-remote-path", label, f.remote).Placeholder(example),
			button(browse, fluidui.Outline, lucide.FolderOpen, f.toggleBrowser)).Gap(8),
		row(folders...).Gap(4),
	}
	if f.browsing {
		parts = append(parts, m.region("files-browser", f.browser))
	}
	return stack(parts...).Gap(8)
}

func (f *fileCopy) setRemote(to string) {
	f.m.setField("files-remote-path", f.remote, to)
	f.m.redraw("files-footer")
}

// ---- The files in the container ----

func (f *fileCopy) toggleBrowser() {
	f.browsing = !f.browsing
	f.m.redraw("files-remote")
	if f.browsing {
		at := "/tmp"
		if remote := f.remote.Get(); strings.Contains(remote, "/") {
			at = remote[:strings.LastIndex(remote, "/")]
		}
		f.list(cmp.Or(at, "/"))
	}
}

func (f *fileCopy) list(dir string) {
	f.listing++
	current := f.listing
	f.loading, f.problem = true, ""
	f.m.redraw("files-browser")
	container := f.container
	async(f.m.win, func() ([]ipc.PodFileEntry, error) {
		return f.m.Bridge.ListPodFiles(ipc.ListPodFilesRequest{ContextName: f.context, Namespace: f.namespace, PodName: f.pod, ContainerName: container, Path: dir})
	}, func(entries []ipc.PodFileEntry, err error) {
		if current != f.listing {
			return
		}
		f.loading, f.entries = false, entries
		if err != nil {
			f.problem = "Could not list " + dir + ": " + errorText(err)
		} else {
			f.dir = dir
		}
		f.redraw("files-browser")
	})
}

func (f *fileCopy) browser() fluidui.Element {
	m, p := f.m, f.m.pal
	var body fluidui.Element
	switch {
	case f.problem != "":
		body = text(f.problem, textBody, p.rose).Padding(12)
	case len(f.entries) == 0:
		message := "This folder is empty"
		if f.loading {
			message = "Loading files…"
		}
		body = text(message, textBody, p.muted).Padding(12)
	default:
		entries := f.entries
		pick := func(i int) {
			m.post(func() {
				if e := entries[i]; e.IsDir {
					f.setRemote(strings.TrimSuffix(e.Path, "/") + "/")
					f.list(e.Path)
				} else {
					f.setRemote(e.Path)
				}
			})
		}
		body = fluidui.NewVirtualList(fluidui.VirtualListOptions{
			Count: len(entries), RowHeight: 30, OnSelect: pick,
			AccessibleLabel: func(i int) string {
				if entries[i].IsDir {
					return "Folder " + entries[i].Name
				}
				return "File " + entries[i].Name + ", " + entries[i].Size
			},
			Paint: func(r *fluidui.Renderer, i int, b fluidui.Rect, s fluidui.VirtualRowState) {
				p.paintFile(r, entries[i], b, s)
			},
		}).ID("files-list").Height(fluidui.TextPx(min(192, float64(30*len(entries))))).Fluid()
	}
	up := iconButton("Parent folder", lucide.ArrowUp, smallH, func() { f.list(path.Dir(f.dir)) }).Disabled(f.loading || f.dir == "/")
	return stack(
		row(up, clipped(f.dir, textBody, p.text).WithFontFamily(fluidui.MonospaceFont).Grow(1),
			iconButton("Refresh files", lucide.RotateCw, smallH, func() { f.list(f.dir) }).Disabled(f.loading)).Gap(6).Padding(4),
		line(p.line, false), body,
	).Radius(8).Border(1, fluidui.Solid(p.strong))
}

func (p palette) paintFile(r *fluidui.Renderer, e ipc.PodFileEntry, b fluidui.Rect, s fluidui.VirtualRowState) {
	z := r.TextScale()
	if s.Hovered || s.Focused {
		r.Fill(b, 0, p.hover)
	}
	glyph, ink := lucide.File, p.muted
	if e.IsDir {
		glyph, ink = lucide.Folder, p.accent
	}
	_ = r.DrawIcon(fluidui.Rect{X: b.X + 12*z, Y: b.Y + b.H/2 - 8*z, W: 16 * z, H: 16 * z}, glyph, fluidui.IconOptions{Color: ink})
	b.X, b.W = b.X+36*z, b.W-48*z
	right := func(s string, width float64) {
		w, _ := r.Measure(s, textBody, 400)
		r.Text(fluidui.Rect{X: b.X + b.W - w, Y: b.Y, W: w, H: b.H}, s, textBody, 400, p.muted, false)
		b.W -= width * z
	}
	right(e.Modified, 130)
	if !e.IsDir {
		right(e.Size, 80)
	} else {
		b.W -= 80 * z
	}
	r.WithFontFamily(fluidui.MonospaceFont, func() {
		r.Text(b, ellipsis(r, e.Name, textBody, 400, b.W), textBody, 400, p.text, false)
	})
}

// ---- This computer ----

func (f *fileCopy) localPart() fluidui.Element {
	label := "Save to, on this computer"
	if f.upload {
		label = "File or folder on this computer"
	}
	parts := []fluidui.Element{
		text(label, textBody, f.m.pal.text).Weight(500),
		row(f.field("files-local-path", "cp-local-path", label, f.local), button("Choose…", fluidui.Outline, lucide.FolderOpen, f.choose)).Gap(8),
	}
	if f.upload {
		parts = append(parts, f.m.checkbox("Let me choose folders too", f.folders, func(on bool) { f.folders = on }))
	}
	return stack(parts...).Gap(8)
}

func (f *fileCopy) choose() {
	b, upload, folders := f.m.Bridge, f.upload, f.folders
	name := path.Base(f.remote.Get())
	if name == "/" || name == "." {
		name = "downloaded-file"
	}
	async(f.m.win, func() (string, error) {
		switch {
		case upload && folders:
			return b.PickLocalFile("Choose a file or folder to upload", true)
		case upload:
			return b.PickLocalFile("Choose a file to upload", false)
		}
		return b.PickSaveFile("Save the download as", name)
	}, func(picked string, err error) {
		if !f.open() {
			return
		}
		f.failure = ""
		if err != nil {
			f.failure = errorText(err)
		}
		if picked != "" {
			f.m.setField("files-local-path", f.local, picked)
			if upload && strings.TrimSpace(f.remote.Get()) == "" {
				f.setRemote("/tmp/" + filepath.Base(picked))
			}
		}
		f.m.redraw("files-result", "files-footer")
	})
}

// ---- Copying ----

func (f *fileCopy) copy() {
	remote, local := strings.TrimSpace(f.remote.Get()), strings.TrimSpace(f.local.Get())
	if f.running || f.m.switching || remote == "" || local == "" {
		return
	}
	if env, _ := f.m.prefs.environment(f.context); f.upload && env == envProduction {
		f.m.confirm(confirmation{parent: filesID, title: "Upload to pod", danger: true, namespace: f.namespace, name: f.pod, proceed: func() { f.start(remote, local) },
			description: fmt.Sprintf("This copies %s to %s in container %s, and replaces files that are already there.", local, remote, f.container)})
		return
	}
	f.start(remote, local)
}

func (f *fileCopy) start(remote, local string) {
	f.m.prefs.remember("cp-remote-path", remote)
	f.m.prefs.remember("cp-local-path", local)
	f.running, f.failure = true, ""
	f.m.redraw("files-direction", "files-result", "files-footer")
	upload, container := f.upload, f.container
	async(f.m.win, func() (*ipc.CopyFileResult, error) {
		if upload {
			return f.m.Bridge.CopyFileToPod(ipc.CopyToPodRequest{ContextName: f.context, Namespace: f.namespace, PodName: f.pod, ContainerName: container, LocalPath: local, RemotePath: remote})
		}
		return f.m.Bridge.CopyFileFromPod(ipc.CopyFromPodRequest{ContextName: f.context, Namespace: f.namespace, PodName: f.pod, ContainerName: container, RemotePath: remote, LocalPath: local})
	}, func(result *ipc.CopyFileResult, err error) {
		f.running = false
		defer f.redraw("files-direction", "files-result", "files-footer")
		if err != nil {
			f.failure = errorText(err)
			if !f.open() { // the copy goes on when the dialog is closed
				f.m.reportIn("copy files", f.namespace, err)
			}
			return
		}
		local, remote = cmp.Or(result.LocalPath, local), cmp.Or(result.RemotePath, remote)
		did, way, size := "Downloaded", "from", formatBytes(result.BytesTransferred)
		c := copiedFile{remote, local, size}
		if upload {
			did, way, c = "Uploaded", "to", copiedFile{local, remote, size}
		}
		said := fmt.Sprintf("%s %d %s (%s) %s %s", did, result.FilesCount, plural(result.FilesCount, "file"), size, way, f.pod)
		if n := result.SkippedLinks; n > 0 {
			skipped := fmt.Sprintf(", %d %s skipped", n, plural(n, "link"))
			c.size += skipped
			said += skipped
		}
		f.done = append([]copiedFile{c}, f.done[:min(5, len(f.done))]...)
		f.m.toast(said)
		if f.browsing && upload && f.open() {
			f.list(f.dir)
		}
	})
}

func (f *fileCopy) result() fluidui.Element {
	p := f.m.pal
	parts := []fluidui.Element{f.m.notice(f.failure, toneBad)}
	if len(f.done) > 0 {
		parts = append(parts, text("Copied", textBody, p.text).Weight(500))
	}
	for _, c := range slices.Clone(f.done) {
		parts = append(parts, row(icon(lucide.Check, 16, p.emerald),
			text(c.from+" to "+c.to, textBody, p.text).Grow(1).MinWidth(fluidui.Px(0)),
			text(c.size, textBody, p.muted).NoShrink()).Align(fluidui.AlignStart).Gap(8))
	}
	return stack(parts...).Gap(6)
}

func (f *fileCopy) footer() fluidui.Element {
	label := "Download"
	if f.upload {
		label = "Upload"
	}
	ready := strings.TrimSpace(f.remote.Get()) != "" && strings.TrimSpace(f.local.Get()) != ""
	var parts []fluidui.Element
	if badge, ok := f.m.environmentBadge(f.context); ok {
		parts = append(parts, badge)
	}
	parts = append(parts, clipped(f.context, textBody, f.m.pal.muted), spacer(), button("Close", fluidui.Outline, noIcon, func() { f.m.close(filesID) }))
	if f.running {
		parts = append(parts, f.m.spinner())
	}
	return row(append(parts, button(label, fluidui.Default, noIcon, f.copy).Disabled(f.running || f.m.switching || !ready))...).Gap(8)
}
