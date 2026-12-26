package ui

import (
	"slices"
	"strings"
	"testing"
)

func filterLines(lines []string, rules ...filterRule) []string {
	compiled := compileFilters(rules)
	return slices.DeleteFunc(slices.Clone(lines), func(s string) bool { return !compiled.shows(newLogLine(logLine{text: s})) })
}

func TestFilters(t *testing.T) {
	rule := func(kind, pattern string) filterRule { return filterRule{Type: kind, Pattern: pattern, Active: true} }
	regex := func(kind, pattern string) filterRule {
		return filterRule{Type: kind, Pattern: pattern, IsRegex: true, Active: true}
	}
	lines := []string{"GET /healthz 200", "GET /orders 200", "POST /orders 500", "worker idle"}
	for _, tc := range []struct {
		name  string
		lines []string
		rules []filterRule
		want  []string
	}{
		{"any include rule, ignoring case", lines, []filterRule{rule("include", "post"), rule("include", "IDLE")}, []string{"POST /orders 500", "worker idle"}},
		{"exclude overrides include", lines, []filterRule{rule("include", "/orders"), rule("exclude", "500")}, []string{"GET /orders 200"}},
		{"regex and plain rules", lines, []filterRule{regex("include", "^get"), rule("exclude", "healthz")}, []string{"GET /orders 200"}},
		{"plain rules are literal", []string{"a.b", "axb"}, []filterRule{rule("include", "a.b")}, []string{"a.b"}},
		{"inactive and blank rules", lines, []filterRule{{Type: "exclude", Pattern: "GET"}, rule("include", "  ")}, lines},
		{"half-typed regex is plain text", []string{"call(x)", "other"}, []filterRule{regex("include", "call(")}, []string{"call(x)"}},
		{
			"starter bundle hides probes only",
			[]string{"GET /readyz 200", `GET / 200 "kube-probe/1.33"`, "grpc: sending keepalive ping", "GET /orders 200", "GET /healthzone 200"},
			starterBundles[0].filters,
			[]string{"GET /orders 200", "GET /healthzone 200"},
		},
	} {
		if got := filterLines(tc.lines, tc.rules...); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRegexProblem(t *testing.T) {
	for _, ok := range []string{"a+", " "} {
		if got := regexProblem(ok); got != "" {
			t.Errorf("regexProblem(%q) = %q", ok, got)
		}
	}
	// The web version accepted the last two, so a saved rule can have them
	for _, bad := range []string{"(", `^(?!debug)`, `(a)\1`} {
		if got := regexProblem(bad); !strings.Contains(got, "regular expression") {
			t.Errorf("regexProblem(%q) = %q", bad, got)
		}
	}
}

func TestHighlights(t *testing.T) {
	marked := func(line string, rule highlightRule) string {
		rule.Active = true
		var out []string
		for _, h := range compileHighlights([]highlightRule{rule}) {
			for _, r := range h.ranges(line) {
				out = append(out, line[r[0]:r[1]])
			}
		}
		return strings.Join(out, "|")
	}
	if got := marked("A.B axb", highlightRule{Pattern: "a.b"}); got != "A.B" {
		t.Errorf("literal pattern marked %q", got)
	}
	if got := marked("Err err", highlightRule{Pattern: "Err", CaseSensitive: true}); got != "Err" {
		t.Errorf("case-sensitive pattern marked %q", got)
	}
	for i, tc := range [][2]string{
		{"request_id=abc-1234 done", "abc-1234"},
		{"id 3F2504E0-4F89-11D3-9A0C-0305E82C3301", "3F2504E0-4F89-11D3-9A0C-0305E82C3301"},
		{"took 12.5ms", "12.5ms"},
		{`"GET / HTTP/1.1" 503 0`, "503"},
		{"from 10.0.0.12:8080", "10.0.0.12:8080"},
	} {
		if got := marked(tc[0], quickHighlights[i]); got != tc[1] {
			t.Errorf("%s marked %q, want %q", quickHighlights[i].Name, got, tc[1])
		}
	}
	if got := marked("call(x)", highlightRule{Pattern: "call(", IsRegex: true}); got != "call(" {
		t.Errorf("an invalid regex marked %q, want it as plain text", got)
	}
	if got := compileHighlights([]highlightRule{{Pattern: "x"}, {Pattern: " ", Active: true}}); len(got) != 0 {
		t.Errorf("inactive and blank rules gave %v", got)
	}
}

func TestWorkloadKey(t *testing.T) {
	for pod, want := range map[string]string{
		"api-server-6d8f9b7c4-x9k2p": "api-server", "node-exporter-x9k2p": "node-exporter", "redis-0": "redis", "api": "api", "": "",
	} {
		if got := workloadKey(pod, ""); got != want {
			t.Errorf("workloadKey(%q) = %q, want %q", pod, got, want)
		}
	}
	if got := workloadKey("redis-0", "StatefulSet"); got != "statefulset:redis-0" {
		t.Errorf("got %q", got)
	}
}

func TestPresetRelevance(t *testing.T) {
	workload := logPreset{Scope: "workload", Context: "c", Namespace: "n", WorkloadKey: "api"}
	workspace := logPreset{Scope: "workspace", Context: "c", Namespace: "n"}
	for _, tc := range []struct {
		preset                  logPreset
		context, namespace, key string
		want                    int
	}{
		{workload, "c", "n", "api", 3},
		{workspace, "c", "n", "api", 2},
		{logPreset{Scope: "global"}, "c", "n", "api", 1},
		{workload, "c", "n", "web", 0},
		{workload, "other", "n", "api", 0},
		{workspace, "c", "other", "api", 0},
	} {
		if got := tc.preset.relevance(tc.context, tc.namespace, tc.key); got != tc.want {
			t.Errorf("%+v in %s/%s/%s scored %d, want %d", tc.preset, tc.context, tc.namespace, tc.key, got, tc.want)
		}
	}
}

func TestPresetsAreUpdatedInPlace(t *testing.T) {
	p := testPrefs(t)
	saved := p.savePreset(logPreset{Name: " Errors ", Scope: "global"})
	saved.Name = "Renamed"
	p.savePreset(saved)
	if got := p.presets(); len(got) != 1 || got[0].Name != "Renamed" || got[0].ID != saved.ID {
		t.Errorf("unexpected presets %+v", got)
	}
	p.deletePreset(saved.ID)
	if got := p.presets(); len(got) != 0 {
		t.Errorf("deleted preset is still there: %+v", got)
	}
}
