package ui

import "testing"

func TestScroller(t *testing.T) {
	s := scroller{}
	s.set(1000, 100)
	s.to(5000)
	if s.offset != 900 {
		t.Errorf("offset = %v, past the end", s.offset)
	}
	s.reveal(200, 220)
	if s.offset != 200 {
		t.Errorf("revealing above: %v", s.offset)
	}
	s.reveal(290, 310)
	if s.offset != 210 {
		t.Errorf("revealing below: %v", s.offset)
	}
	s.press(100) // beside the handle: it jumps there
	if s.offset != 900 {
		t.Errorf("press at the end: %v", s.offset)
	}
	s.drag(0)
	if s.offset != 0 {
		t.Errorf("drag to the start: %v", s.offset)
	}
	s.to(900)
	s.set(150, 100) // rows went away
	if s.offset != 50 {
		t.Errorf("offset after shrinking: %v", s.offset)
	}
	s.set(50, 100)
	if _, length := s.thumb(); s.offset != 0 || length != 0 {
		t.Error("a bar where everything fits")
	}
}
