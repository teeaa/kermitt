package ui

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// The tooltip of a cell must agree with how the cell is drawn, however wide the column is.
func TestACellThatIsCutHasATooltip(t *testing.T) {
	r, err := fluidui.NewRenderer(800, 100, 1, fluidui.Theme{})
	if err != nil {
		t.Skip("cannot measure text here: ", err)
	}
	defer r.Close()
	w := newWin(fakeApp(t, &fakeBridge{}))
	defer w.view.Close()
	w.renderer = r
	const label = "illicit-pod-name-7d9f8b6c5d"
	text := func(string) string { return label }
	looks := map[string]cellLook{
		"name": {}, "plain": {}, "mono": {mono: true}, "bold": {bold: true}, "ok": {tone: toneOK}, "bad": {tone: toneBad},
	}
	for key, look := range looks {
		col := column[string]{key: key, label: "A", width: 100, minWidth: 40, required: key == "name", text: text}
		cols := newTableColumns(w.prefs, "test-"+key, []column[string]{col})
		tab := &table[string]{w: w, cols: cols, items: []string{"a"}, key: text, look: func(string, string) cellLook { return look }}
		tab.hover = part{kind: partRow}
		bounds := fluidui.Rect{W: 800, H: 100}
		tab.Layout(fluidui.ElementSize{Width: bounds.W, Height: bounds.H})
		whole, cut := 0, 0
		for width := 60.; width < 400; width++ {
			cols.resize(col, width)
			clear(w.cuts)
			tab.Paint(r, fluidui.CustomPaintContext{Bounds: bounds})
			want := ""
			for from, to := range w.cuts {
				if from.text == label && to != label {
					want = label
				}
			}
			if want == "" {
				whole++
			} else {
				cut++
			}
			if got := tab.hintFor(tab.hover); got != want {
				t.Errorf("%s, %v wide: the tooltip is %q, want %q", key, width, got, want)
				break
			}
		}
		if !t.Failed() && (whole == 0 || cut == 0) {
			t.Errorf("%s: whole at %d widths, cut at %d", key, whole, cut)
		}
	}
}
