package ui

import (
	"errors"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"time"
)

// The JSON names in this file are those of settings.json, which older versions wrote too.

type filterRule struct {
	ID      string `json:"id"`
	Type    string `json:"type"` // "include" or "exclude"
	Pattern string `json:"pattern"`
	IsRegex bool   `json:"isRegex,omitempty"`
	Active  bool   `json:"active"`
}

type highlightRule struct {
	ID            string `json:"id"`
	Name          string `json:"name,omitempty"`
	Pattern       string `json:"pattern"`
	IsRegex       bool   `json:"isRegex"`
	CaseSensitive bool   `json:"caseSensitive,omitempty"`
	Color         string `json:"color"`
	Active        bool   `json:"active"`
}

// highlightColors are the colours a highlight can have, in the order they are offered.
var highlightColors = []string{"cyan", "amber", "violet", "emerald", "rose", "orange", "pink", "sky"}

// logRules is what hides and highlights lines in one log view.
type logRules struct {
	filters    []filterRule
	highlights []highlightRule
	preset     string // the name of the preset the rules come from, until one is edited
}

func (r logRules) activeCount() int {
	n := 0
	for _, f := range r.filters {
		if f.Active {
			n++
		}
	}
	for _, h := range r.highlights {
		if h.Active {
			n++
		}
	}
	return n
}

type logPreset struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Scope       string          `json:"scope"` // "workload", "workspace" or "global"
	Context     string          `json:"context,omitempty"`
	Namespace   string          `json:"namespace,omitempty"`
	WorkloadKey string          `json:"workloadKey,omitempty"`
	Filters     []filterRule    `json:"filterRules"`
	Highlights  []highlightRule `json:"highlightRules"`
	UpdatedAt   int64           `json:"updatedAt"`
}

// rules are the preset's rules, copied so that editing them leaves the preset alone.
func (p logPreset) rules() logRules {
	return logRules{slices.Clone(p.Filters), slices.Clone(p.Highlights), p.Name}
}

// relevance ranks a preset for the log on screen: 0 means it belongs to something else.
func (p logPreset) relevance(context, namespace, workloadKey string) int {
	fits := func(want, have string) bool { return want == "" || have == "" || want == have }
	switch p.Scope {
	case "workload":
		if fits(p.Context, context) && fits(p.Namespace, namespace) && p.WorkloadKey != "" && p.WorkloadKey == workloadKey {
			return 3
		}
		return 0
	case "workspace":
		if fits(p.Context, context) && (p.Namespace == "all" || fits(p.Namespace, namespace)) {
			return 2
		}
		return 0
	}
	return 1
}

const presetsKey = "kermitt:log-filter-presets"

func (p *prefs) presets() []logPreset { return loadJSON[[]logPreset](p, presetsKey, nil) }

// savePreset adds a preset, or replaces the one with its ID.
func (p *prefs) savePreset(preset logPreset) logPreset {
	preset.Name = strings.TrimSpace(preset.Name)
	preset.UpdatedAt = time.Now().UnixMilli()
	all := p.presets()
	at := -1
	if preset.ID != "" {
		at = slices.IndexFunc(all, func(o logPreset) bool { return o.ID == preset.ID })
	} else {
		preset.ID = newID("preset")
	}
	if at >= 0 {
		all[at] = preset
	} else {
		all = append([]logPreset{preset}, all...)
	}
	p.setJSON(presetsKey, all)
	return preset
}

func (p *prefs) deletePreset(id string) {
	p.setJSON(presetsKey, slices.DeleteFunc(p.presets(), func(o logPreset) bool { return o.ID == id }))
}

var quickHighlights = []highlightRule{
	{Name: "Request or trace ID", Pattern: `(?:req(?:uest)?[_-]?id|trace[_-]?id|correlation[_-]?id|x-request-id)[=:\s]+"?([A-Za-z0-9._-]{4,})"?`, IsRegex: true, Color: "violet", Active: true},
	{Name: "UUID", Pattern: `\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`, IsRegex: true, Color: "cyan", Active: true},
	{Name: "Latency", Pattern: `\b\d+(?:\.\d+)?\s?(?:ms|µs|us|ns|s)\b`, IsRegex: true, Color: "amber", Active: true},
	{Name: "HTTP 4xx and 5xx", Pattern: `\b(?:status[=:\s]+|HTTP/\d\.\d"\s+)([45]\d{2})\b`, IsRegex: true, Color: "rose", Active: true},
	{Name: "IPv4 address", Pattern: `\b(?:\d{1,3}\.){3}\d{1,3}(?::\d{1,5})?\b`, IsRegex: true, Color: "emerald", Active: true},
}

type starterBundle struct {
	name, description string
	filters           []filterRule
}

var starterBundles = []starterBundle{{
	name:        "Hide health checks and gRPC keepalives",
	description: "Hides lines with /healthz, /readyz, /livez, /metrics, kube-probe, gRPC keepalives and HTTP/2 pings",
	filters: []filterRule{
		{Type: "exclude", Pattern: `/(?:healthz|readyz|livez|metrics)\b`, IsRegex: true, Active: true},
		{Type: "exclude", Pattern: "kube-probe", Active: true},
		{Type: "exclude", Pattern: `grpc.*keepalive|http2.*ping`, IsRegex: true, Active: true},
	},
}}

var (
	deploymentPodRe  = regexp.MustCompile(`^(.+)-[a-f0-9]{7,10}-[a-z0-9]{5}$`)
	randomSuffixRe   = regexp.MustCompile(`^(.{3,})-[a-z0-9]{5}$`)
	ordinalSuffixRe  = regexp.MustCompile(`^(.{3,})-\d+$`)
	workloadSuffixes = []*regexp.Regexp{deploymentPodRe, randomSuffixRe, ordinalSuffixRe}
)

// workloadKey names a workload the same way for all its pods, so that a preset saved on one pod also
// belongs to the pod that replaces it.
func workloadKey(name, kind string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if kind != "" && kind != "Pod" {
		return strings.ToLower(kind) + ":" + name
	}
	for _, re := range workloadSuffixes {
		if m := re.FindStringSubmatch(name); m != nil {
			return m[1]
		}
	}
	return name
}

// regexProblem explains what is wrong with a pattern, or is empty.
func regexProblem(pattern string) string {
	if strings.TrimSpace(pattern) == "" {
		return ""
	}
	_, err := regexp.Compile(pattern)
	if err == nil {
		return ""
	}
	var syntaxErr *syntax.Error
	if errors.As(err, &syntaxErr) {
		if syntaxErr.Code == syntax.ErrInvalidPerlOp || syntaxErr.Code == syntax.ErrInvalidEscape {
			return "This regular expression uses " + syntaxErr.Expr + ", which isn't supported"
		}
		return "Invalid regular expression: " + syntaxErr.Code.String()
	}
	return "Invalid regular expression"
}

type compiledHighlight struct {
	re    *regexp.Regexp
	color string
}

// ranges are the parts of text to mark: a pattern's first group that matched, or the whole match.
func (h compiledHighlight) ranges(text string) [][2]int {
	var out [][2]int
	for _, m := range h.re.FindAllStringSubmatchIndex(text, 200) {
		start, end := m[0], m[1]
		for g := 2; g < len(m); g += 2 {
			if m[g] >= 0 && m[g+1] > m[g] {
				start, end = m[g], m[g+1]
				break
			}
		}
		if end > start {
			out = append(out, [2]int{start, end})
		}
	}
	return out
}

func compileHighlights(rules []highlightRule) []compiledHighlight {
	var out []compiledHighlight
	for _, r := range rules {
		pattern := strings.TrimSpace(r.Pattern)
		if !r.Active || pattern == "" {
			continue
		}
		if !r.IsRegex || regexProblem(pattern) != "" { // as in compileFilters
			pattern = regexp.QuoteMeta(pattern)
		}
		if !r.CaseSensitive {
			pattern = "(?i)" + pattern
		}
		if re, err := regexp.Compile(pattern); err == nil {
			out = append(out, compiledHighlight{re, r.Color})
		}
	}
	return out
}

type textMatcher struct {
	lower string
	re    *regexp.Regexp // instead of lower
}

func (m textMatcher) matches(l *logLine) bool {
	if m.re != nil {
		return m.re.MatchString(l.text)
	}
	return strings.Contains(l.lower, m.lower)
}

type compiledFilters struct {
	excludes, includes []textMatcher
}

func compileFilters(rules []filterRule) compiledFilters {
	var c compiledFilters
	for _, r := range rules {
		pattern := strings.TrimSpace(r.Pattern)
		if !r.Active || pattern == "" {
			continue
		}
		m := textMatcher{lower: lowerSameLength(pattern)}
		if r.IsRegex {
			// One that doesn't compile, for example because it is half typed, matches as plain text
			m.re, _ = regexp.Compile("(?i)" + pattern)
		}
		if r.Type == "exclude" {
			c.excludes = append(c.excludes, m)
		} else {
			c.includes = append(c.includes, m)
		}
	}
	return c
}

// shows reports whether the filters let a line through: no exclude rule matches it, and if there are
// include rules, one of them does.
func (c compiledFilters) shows(l *logLine) bool {
	hit := func(m textMatcher) bool { return m.matches(l) }
	return !slices.ContainsFunc(c.excludes, hit) && (len(c.includes) == 0 || slices.ContainsFunc(c.includes, hit))
}
