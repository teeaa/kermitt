package ui

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestParseLogLevel(t *testing.T) {
	for line, want := range map[string]logLevel{
		`{"level":"error","msg":"boom"}`: levelError,
		`{"severity": "WARNING"}`:        levelWarn,
		`{"lvl":"trace"}`:                levelDebug,
		"ts=1 level=warn msg=slow":       levelWarn,
		`level="info" msg=ok`:            levelInfo,
		"[fatal] cannot bind port":       levelError,
		"2026-01-01 INFO server started": levelInfo,
		"PANIC: nil pointer":             levelError,
		"INFO then ERROR":                levelError,
		"[debug] then [warning]":         levelWarn,
		"DEBUG [x] INFO":                 levelInfo,
		"plain output":                   levelDefault,
		"":                               levelDefault,
		// The structured level wins over words in the message
		`{"level":"info","msg":"recovered from ERROR"}`: levelInfo,
		`level=debug msg="ERROR budget ok"`:             levelDebug,
		// Lower-case prose and longer words are not a level
		"finished without error": levelDefault,
		"ERRORS_TOTAL 0":         levelDefault,
	} {
		if got := parseLogLevel(line); got != want {
			t.Errorf("parseLogLevel(%q) = %s, want %s", line, got, want)
		}
	}
}

func TestExtractJSONPayload(t *testing.T) {
	for line, want := range map[string]jsonPayload{
		`{"a":1}`:                        {"", `{"a":1}`, ""},
		`  {"a":1}`:                      {"  ", `{"a":1}`, ""},
		`INFO got {"a":{"b":2}} in 3ms`:  {"INFO got ", `{"a":{"b":2}}`, " in 3ms"},
		`x {"m":"a } \" {"} then {oops}`: {"x ", `{"m":"a } \" {"}`, " then {oops}"},
	} {
		if got, ok := extractJSONPayload(line); !ok || got != want {
			t.Errorf("extractJSONPayload(%q) = %+v, %v", line, got, ok)
		}
	}
	for _, line := range []string{"", "no braces", "} reversed {", "{not json}", `{"cut":"off`} {
		if got, ok := extractJSONPayload(line); ok {
			t.Errorf("extractJSONPayload(%q) = %+v, want none", line, got)
		}
	}
}

func TestIndentedJSONKeepsKeyOrder(t *testing.T) {
	if got, want := (jsonPayload{json: `{"b":1,"a":2}`}).indented(), "{\n  \"b\": 1,\n  \"a\": 2\n}"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTokenizeJSON(t *testing.T) {
	var got []jsonToken
	for _, token := range tokenizeJSON(`{"k": "v", "n": -1.5e3, "b": true, "z": null}`, -1) {
		if token.kind != jsonSpace && token.kind != jsonPunctuation {
			got = append(got, token)
		}
	}
	want := []jsonToken{
		{jsonKey, `"k"`}, {jsonString, `"v"`}, {jsonKey, `"n"`}, {jsonNumber, "-1.5e3"},
		{jsonKey, `"b"`}, {jsonBoolean, "true"}, {jsonKey, `"z"`}, {jsonNull, "null"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if start := tokenizeJSON(`[1,2,3]`, 2); len(start) != 2 || start[1].text != "1" {
		t.Errorf("the first two tokens are %v", start)
	}
}

func TestTokenizeJSONLosesNothing(t *testing.T) {
	data, _ := json.MarshalIndent(map[string]any{"a": `q"uo:te\`, "b": []any{1, map[string]any{"c": false}}, "d": "ünï"}, "", "  ")
	for _, s := range []string{string(data), `{"broken`, `"`} {
		var joined strings.Builder
		for _, token := range tokenizeJSON(s, -1) {
			joined.WriteString(token.text)
		}
		if joined.String() != s {
			t.Errorf("got %q, want %q", joined.String(), s)
		}
	}
}

func TestNewLogLine(t *testing.T) {
	l := newLogLine(logLine{streamID: "s1", text: `WARN Got {"A":1}`})
	if l.lower != `warn got {"a":1}` || l.level != levelWarn || !l.hasJSON {
		t.Errorf("unexpected line %+v", l)
	}
	if l.payload.json != `{"A":1}` || l.cells != 16 || !l.plain {
		t.Errorf("unexpected line %+v", l)
	}
	if l := newLogLine(logLine{text: "日本"}); l.cells != 4 || l.plain {
		t.Errorf("wide text takes %d columns, plain %v", l.cells, l.plain)
	}
	for _, l := range []logLine{{pod: "api-1"}, {pod: "api-1", container: "app"}} {
		if l.prefixLen() != len(l.prefix()) {
			t.Errorf("%q has length %d", l.prefix(), l.prefixLen())
		}
	}
	if l := newLogLine(logLine{text: "INFO hi", isStderr: true}); l.level != levelError {
		t.Errorf("stderr has level %s", l.level)
	}
	if a, b := newLogLine(logLine{text: "same"}), newLogLine(logLine{text: "same"}); a.id == b.id {
		t.Error("identical lines share an id")
	}
}

// Search marks text at offsets found in the lowered copy, so the two must line up.
func TestLoweredLineKeepsOffsets(t *testing.T) {
	for _, s := range []string{"ÅÄÖ Error", "İstanbul K ERROR", "bad \xff byte ERROR"} {
		l := newLogLine(logLine{text: s})
		at := strings.Index(l.lower, "error")
		if at < 0 || !strings.EqualFold(l.text[at:at+5], "error") {
			t.Errorf("%q: offset %d does not match in %q", s, at, l.text)
		}
	}
}
