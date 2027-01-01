package ui

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

type logLevel string

const (
	levelError   logLevel = "ERROR"
	levelWarn    logLevel = "WARN"
	levelInfo    logLevel = "INFO"
	levelDebug   logLevel = "DEBUG"
	levelDefault logLevel = "DEFAULT"
)

var (
	jsonLevelRe   = regexp.MustCompile(`(?i)"(?:level|lvl|severity)"\s*:\s*"([^"]+)"`)
	logfmtLevelRe = regexp.MustCompile(`(?i)\b(?:level|lvl)=["']?([A-Za-z]+)["']?`)
	// Upper case only, or in brackets: "finished without error" is not an error
	wordLevelRe    = regexp.MustCompile(`\b(ERROR|FATAL|PANIC|WARN|WARNING|INFO|DEBUG|TRACE)\b`)
	bracketLevelRe = regexp.MustCompile(`(?i)\[(ERROR|FATAL|PANIC|WARN|WARNING|INFO|DEBUG|TRACE)\]`)
)

func namedLevel(name string) (logLevel, bool) {
	switch strings.ToLower(name) {
	case "error", "fatal", "panic", "err":
		return levelError, true
	case "warn", "warning":
		return levelWarn, true
	case "info":
		return levelInfo, true
	case "debug", "trace":
		return levelDebug, true
	}
	return levelDefault, false
}

// parseLogLevel finds the level of a line. A structured level wins over words in the message, and of
// several words the most severe one counts.
func parseLogLevel(raw string) logLevel {
	for _, s := range structuredLevels {
		if strings.IndexByte(raw, s.needs) < 0 {
			continue
		}
		if m := s.re.FindStringSubmatch(raw); m != nil {
			if level, ok := namedLevel(m[1]); ok {
				return level
			}
		}
	}
	if strings.IndexByte(raw, '[') >= 0 {
		if level := worstLevel(bracketLevelRe, raw); level != levelDefault {
			return level
		}
	}
	return worstLevel(wordLevelRe, raw)
}

// structuredLevels are slow to look for, so a line is first searched for a character that they need.
var structuredLevels = []struct {
	needs byte
	re    *regexp.Regexp
}{{'"', jsonLevelRe}, {'=', logfmtLevelRe}}

var levelsBySeverity = []logLevel{levelError, levelWarn, levelInfo, levelDebug, levelDefault}

func worstLevel(re *regexp.Regexp, raw string) logLevel {
	worst := len(levelsBySeverity) - 1
	for _, m := range re.FindAllStringSubmatchIndex(raw, -1) {
		level, _ := namedLevel(raw[m[2]:m[3]])
		worst = min(worst, slices.Index(levelsBySeverity, level))
	}
	return levelsBySeverity[worst]
}

// jsonPayload is a line split around the JSON object in it.
type jsonPayload struct {
	prefix, json, suffix string
}

// indented is the payload over several lines, with its keys in their original order.
func (p jsonPayload) indented() string {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(p.json), "", "  "); err != nil {
		return p.json
	}
	return out.String()
}

func balancedBraceEnd(s string, first int) int {
	depth, inString, escaped := 0, false, false
	for i := first; i < len(s); i++ {
		c := s[i]
		switch {
		case escaped:
			escaped = false
		case inString:
			escaped = c == '\\'
			inString = c != '"'
		case c == '"':
			inString = true
		case c == '{':
			depth++
		case c == '}':
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// extractJSONPayload finds a JSON object that is the line, or part of it.
func extractJSONPayload(raw string) (jsonPayload, bool) {
	first, last := strings.IndexByte(raw, '{'), strings.LastIndexByte(raw, '}')
	if first < 0 || last <= first {
		return jsonPayload{}, false
	}
	end := last
	if !json.Valid([]byte(raw[first : end+1])) {
		end = balancedBraceEnd(raw, first)
		if end <= first || end == last || !json.Valid([]byte(raw[first:end+1])) {
			return jsonPayload{}, false
		}
	}
	return jsonPayload{raw[:first], raw[first : end+1], raw[end+1:]}, true
}

type jsonTokenKind int

const (
	jsonPunctuation jsonTokenKind = iota
	jsonKey
	jsonString
	jsonNumber
	jsonBoolean
	jsonNull
	jsonSpace
)

type jsonToken struct {
	kind jsonTokenKind
	text string
}

var jsonTokenRe = regexp.MustCompile(`"(?:\\.|[^\\"])*"(?:\s*:)?|\btrue\b|\bfalse\b|\bnull\b|-?\d+(?:\.\d*)?(?:[eE][+-]?\d+)?|[{}\[\],:]|\s+|[^\s"{}\[\]:,]+|"`)

// tokenizeJSON splits JSON for colouring. The tokens together are the input, or its start if that takes more
// than limit; -1 is no limit.
func tokenizeJSON(s string, limit int) []jsonToken {
	var tokens []jsonToken
	for _, text := range jsonTokenRe.FindAllString(s, limit) {
		switch {
		case text[0] == '"' && len(text) > 1 && text[len(text)-1] == ':':
			tokens = append(tokens, jsonToken{jsonKey, text[:len(text)-1]}, jsonToken{jsonPunctuation, ":"})
		case text[0] == '"' && len(text) > 1:
			tokens = append(tokens, jsonToken{jsonString, text})
		case text == "true" || text == "false":
			tokens = append(tokens, jsonToken{jsonBoolean, text})
		case text == "null":
			tokens = append(tokens, jsonToken{jsonNull, text})
		case text[0] >= '0' && text[0] <= '9' || text[0] == '-' && len(text) > 1 && text[1] >= '0' && text[1] <= '9':
			tokens = append(tokens, jsonToken{jsonNumber, text})
		case strings.TrimSpace(text) == "":
			tokens = append(tokens, jsonToken{jsonSpace, text})
		default:
			tokens = append(tokens, jsonToken{jsonPunctuation, text})
		}
	}
	return tokens
}

// logLine is one line of a log, with what filtering and drawing need worked out once as it arrives.
type logLine struct {
	id        string
	streamID  string
	namespace string
	pod       string
	container string
	timestamp string
	at        time.Time // where it belongs in a log pane, which sets this
	text      string
	lower     string // text in lower case, with every byte at the same offset
	level     logLevel
	hasJSON   bool
	payload   jsonPayload // if hasJSON
	cells     int         // how many columns of a terminal the text is wide
	plain     bool        // one byte per column
	wrapCols  int         // how many lines it takes at this width, kept because it is slow to count
	wrapLines int
	isStderr  bool
	color     uint32
	banner    bool   // a message of Kermitt's own about the stream
	raw       string // of a line in the application log: as it was logged
}

// linesAt is how many lines the text takes at a width of cols; 0 is no limit.
func (l *logLine) linesAt(cols int) int {
	switch {
	case cols == 0 || l.cells <= cols:
		return 1
	case l.plain:
		return (l.cells + cols - 1) / cols
	case l.wrapCols != cols:
		l.wrapCols, l.wrapLines = cols, len(wrap(l.text, cols))
	}
	return l.wrapLines
}

var logLineSeq atomic.Uint64

func newLogLine(l logLine) *logLine {
	l.text = strings.ToValidUTF8(l.text, "\uFFFD")
	l.lower = lowerSameLength(l.text)
	l.level = levelError
	if !l.isStderr {
		l.level = parseLogLevel(l.text)
	}
	l.payload, l.hasJSON = extractJSONPayload(l.text)
	if l.cells, l.plain = len(l.text), isPlain(l.text); !l.plain {
		l.cells = cellsIn(l.text)
	}
	l.id = l.streamID + "-" + strconv.FormatUint(logLineSeq.Add(1), 10)
	return &l
}

// lowerSameLength lowers s but leaves the few letters alone whose lower case takes a different number of
// bytes, so that an offset found in the result is also right in s.
func lowerSameLength(s string) string {
	return strings.Map(func(r rune) rune {
		if l := unicode.ToLower(r); utf8.RuneLen(l) == utf8.RuneLen(r) {
			return l
		}
		return r
	}, s)
}
