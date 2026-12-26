package ui

import (
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/displaywidth"
)

// Logs are laid out in columns of equal width, like in a terminal. A run is a part of a line from byte
// start to end, at column col.
type run struct{ start, end, col int }

const tabCells = 4

func isPlain(s string) bool {
	for i := range len(s) {
		if s[i] < ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

// eachRun calls fn for every stretch of ASCII in s, and for every other character on its own with its
// width, until fn returns false.
func eachRun(s string, fn func(r run, cells int) bool) {
	at, col := 0, 0
	for at < len(s) {
		end := at
		for end < len(s) && s[end] >= ' ' && s[end] <= '~' {
			end++
		}
		// The last one may be the base of a combining character
		if end < len(s) && s[end] >= utf8.RuneSelf && end > at {
			end--
		}
		if end > at {
			if !fn(run{at, end, col}, end-at) {
				return
			}
			col += end - at
			at = end
			continue
		}
		g := displaywidth.StringGraphemes(s[at:])
		g.Next()
		n, cells := max(1, len(g.Value())), g.Width()
		if s[at] == '\t' {
			cells = tabCells
		}
		if !fn(run{at, at + n, col}, cells) {
			return
		}
		at, col = at+n, col+cells
	}
}

func cellsIn(s string) int {
	if isPlain(s) {
		return len(s)
	}
	total := 0
	eachRun(s, func(r run, cells int) bool { total = r.col + cells; return true })
	return total
}

// offsetAt is the byte of s at a column, or the end of s after its last one.
func offsetAt(s string, col int) int {
	if col <= 0 {
		return 0
	}
	if col < len(s) && isPlain(s[:col+1]) { // eachRun would read on to the end of a long line
		return col
	}
	found := len(s)
	eachRun(s, func(r run, cells int) bool {
		if col >= r.col+cells {
			return true
		}
		found = r.start
		if r.end-r.start == cells {
			found += col - r.col
		}
		return false
	})
	return found
}

// wrap splits s where it has a line break, and after every cols columns unless cols is 0.
func wrap(s string, cols int) []run {
	var lines []run
	for start := 0; ; {
		end := start
		for end < len(s) && s[end] != '\n' {
			end++
		}
		for cols > 0 && end-start > 0 {
			n := offsetAt(s[start:end], cols)
			if n == 0 { // one character wider than the line
				_, n = utf8.DecodeRuneInString(s[start:end])
			}
			if start+n >= end {
				break
			}
			lines = append(lines, run{start: start, end: start + n})
			start += n
		}
		lines = append(lines, run{start: start, end: end})
		if end == len(s) {
			return lines
		}
		start = end + 1
	}
}

// wordAt is the word around a byte: what is between spaces, quotes, brackets and such.
func wordAt(s string, at int) (start, end int) {
	breaks := func(r rune) bool {
		switch r {
		case '"', '\'', '`', '(', ')', '[', ']', '{', '}', '<', '>', ',', ';', '=', '|':
			return true
		}
		return unicode.IsSpace(r)
	}
	start, end = at, at
	for start > 0 {
		r, n := utf8.DecodeLastRuneInString(s[:start])
		if breaks(r) {
			break
		}
		start -= n
	}
	for end < len(s) {
		r, n := utf8.DecodeRuneInString(s[end:])
		if breaks(r) {
			break
		}
		end += n
	}
	return start, end
}
