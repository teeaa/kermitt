package ui

import (
	"encoding/binary"
	"testing"
)

func TestFirstFace(t *testing.T) {
	if got := firstFace([]byte("OTTO, a font of its own")); string(got) != "OTTO, a font of its own" {
		t.Errorf("a single font became %q", got)
	}

	// A collection: its header, then a face with one table, whose 4 bytes are the last ones
	file := make([]byte, 16+12+16)
	copy(file, "ttcf")
	binary.BigEndian.PutUint32(file[8:], 1)   // faces
	binary.BigEndian.PutUint32(file[12:], 16) // where the face is
	binary.BigEndian.PutUint16(file[16+4:], 1)
	binary.BigEndian.PutUint32(file[16+12+8:], uint32(len(file)))
	binary.BigEndian.PutUint32(file[16+12+12:], 4)
	file = append(file, "glyf"...)

	font := firstFace(file)
	at := binary.BigEndian.Uint32(font[12+8:])
	if binary.BigEndian.Uint16(font[4:]) != 1 || string(font[at:at+4]) != "glyf" {
		t.Errorf("the table is not where the font says, at %d", at)
	}

	binary.BigEndian.PutUint32(file[12:], 1<<20)
	if firstFace(file) != nil || firstFace(file[:20]) != nil {
		t.Error("a damaged collection gave a font")
	}
}

func TestSampleHasTheLookOfItsFont(t *testing.T) {
	ink := rgb(0xffffff)
	if e := logFonts[0].sampler(12, 2)("INFO", ink)(); e.Widget.Image == nil {
		t.Fatal("the bundled font was not drawn")
	}
	if e := (logFont{name: "Missing", files: []string{"none.ttf"}}).sampler(12, 2)("INFO", ink)(); e.Widget.Text != "INFO" {
		t.Error("a font that is gone must leave plain text")
	}
}
