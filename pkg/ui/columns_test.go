package ui

import (
	"fmt"
	"slices"
	"testing"

	"github.com/teeaa/kermitt/pkg/ipc"
)

type testRow struct{ name, age string }

func testColumns(p *prefs) *tableColumns[testRow] {
	name := func(r testRow) string { return r.name }
	age := func(r testRow) string { return r.age }
	return newTableColumns(p, "pods", []column[testRow]{
		{key: "name", label: "Name", width: 200, minWidth: 100, required: true, text: name},
		{key: "age", label: "Age", width: 80, minWidth: 50, text: age, compare: byAge(age)},
		{key: "node", label: "Node", width: 120, minWidth: 60, unsortable: true, text: name},
	})
}

func visibleKeys(c *tableColumns[testRow]) []string {
	var keys []string
	for _, col := range c.visible() {
		keys = append(keys, col.key)
	}
	return keys
}

func TestAgeSeconds(t *testing.T) {
	for age, want := range map[string]int{"45s": 45, "5m": 300, "3h": 10800, "2d": 172800, "1h30m": 5400, "1D2H": 93600, "45": 0, "Unknown": 0, "": 0} {
		if got := ageSeconds(age); got != want {
			t.Errorf("ageSeconds(%q) = %d, want %d", age, got, want)
		}
	}
}

func TestColumnsAreRememberedUntilReset(t *testing.T) {
	p := testPrefs(t)
	c := testColumns(p)
	c.visible()
	c.toggle("node")
	c.toggle("name") // required, so nothing happens
	if got := visibleKeys(c); !slices.Equal(got, []string{"name", "age"}) {
		t.Errorf("after hiding one: %v", got)
	}
	c = testColumns(p)
	if got := visibleKeys(c); !slices.Equal(got, []string{"name", "age"}) {
		t.Errorf("after a restart: %v", got)
	}
	c.reset()
	if got := visibleKeys(c); !slices.Equal(got, []string{"name", "age", "node"}) {
		t.Errorf("after reset, before a restart: %v", got)
	}
	if got := visibleKeys(testColumns(p)); !slices.Equal(got, []string{"name", "age", "node"}) {
		t.Errorf("after reset: %v", got)
	}
}

// Written by the web version, before the node column existed and with a hidden name.
func TestColumnsFromOlderSettings(t *testing.T) {
	p := testPrefs(t)
	p.set("kermitt_cols_pods", `{"widths":{"name":300},"visibility":{"name":false,"age":false}}`)
	c := testColumns(p)
	if got := visibleKeys(c); !slices.Equal(got, []string{"name", "node"}) {
		t.Errorf("visible: %v", got)
	}
	if c.width(c.all[0]) != 300 || c.width(c.all[2]) != 120 {
		t.Errorf("widths %v and %v", c.width(c.all[0]), c.width(c.all[2]))
	}
}

func TestSorting(t *testing.T) {
	c := testColumns(testPrefs(t))
	rows := []testRow{{"b", "1h"}, {"A", "2d"}, {"c", "5m"}}
	names := func() string {
		out := ""
		for _, r := range c.sorted(rows) {
			out += r.name
		}
		return out
	}
	steps := []struct {
		col  int
		want string
	}{{1, "cbA"}, {1, "Abc"}, {2, "Abc"}, {0, "Abc"}, {0, "cbA"}}
	for i, step := range steps {
		c.sortBy(c.all[step.col])
		if got := names(); got != step.want {
			t.Errorf("step %d: %s, want %s", i, got, step.want)
		}
	}
}

func TestResizeStopsAtMinimum(t *testing.T) {
	c := testColumns(testPrefs(t))
	c.resize(c.all[0], 250)
	if got := c.width(c.all[0]); got != 250 {
		t.Errorf("width %v", got)
	}
	c.resize(c.all[0], -500)
	if got := c.width(c.all[0]); got != 100 {
		t.Errorf("width %v", got)
	}
}

func TestAmountsOfCPUAndMemory(t *testing.T) {
	for in, want := range map[string]float64{"250m": 250, "2": 2000, "0.5": 500, "1500000n": 1.5, "1500u": 1.5, "m": -1, "": -1, "–": -1} {
		if got := millicores(in); got != want {
			t.Errorf("millicores(%q) = %v, want %v", in, got, want)
		}
	}
	for in, want := range map[string]float64{"128Mi": 128 << 20, "1.5Gi": 1.5 * (1 << 30), "1024": 1024, "2Ki": 2048, "1Ti": 1 << 40, "": -1} {
		if got := memoryBytes(in); got != want {
			t.Errorf("memoryBytes(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestPodsSortByWhatTheyMean(t *testing.T) {
	// In each pair the first sorts before the second, though the texts would sort the other way
	for key, pair := range map[string][2]ipc.PodSummary{
		"status":   {{Status: "Running"}, {Status: "CrashLoopBackOff"}},
		"ready":    {{ReadyContainers: 3, TotalContainers: 6}, {ReadyContainers: 1, TotalContainers: 1}},
		"restarts": {{RestartCount: 9}, {RestartCount: 10}},
		"age":      {{Age: "50s"}, {Age: "4m"}},
		"cpu":      {{CPUUsage: "900m"}, {CPUUsage: "1"}},
		"memory":   {{MemoryUsage: "900Mi"}, {MemoryUsage: "1Gi"}},
	} {
		i := slices.IndexFunc(podColumns, func(c column[ipc.PodSummary]) bool { return c.key == key })
		if got := podColumns[i].compare(pair[0], pair[1]); got >= 0 {
			t.Errorf("%s: %+v does not sort before %+v", key, pair[0], pair[1])
		}
	}
}

func TestPodsWithIssues(t *testing.T) {
	for status, want := range map[ipc.PodPhase]bool{"Running": false, "Pending": false, "Init:Running": false, "Completed": false, "Succeeded": false, "CrashLoopBackOff": true, "Init:Error": true, "Evicted": true} {
		if got := podHasIssue(ipc.PodSummary{Status: status}); got != want {
			t.Errorf("%s: an issue is %v, want %v", status, got, want)
		}
	}
}

func TestSortingDoesNotAllocatePerComparison(t *testing.T) {
	pods := make([]ipc.PodSummary, 1000)
	for i := range pods {
		pods[i] = ipc.PodSummary{Name: fmt.Sprintf("Api-%d", i*7919%1000), Age: fmt.Sprintf("%dh", i*31%1000), MemoryUsage: fmt.Sprintf("%dMi", i*17%1000)}
	}
	c := newTableColumns(testPrefs(t), "pods", podColumns)
	for key, most := range map[string]float64{"name": 1010, "age": 10, "memory": 10, "cpu": 10} { // the names are made lower case once
		c.sortKey = key
		if got := testing.AllocsPerRun(3, func() { c.sorted(pods) }); got > most {
			t.Errorf("sorting 1000 pods by %s allocates %v times", key, got)
		}
	}
}
