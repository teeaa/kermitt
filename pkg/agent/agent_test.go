package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/teeaa/kermitt/pkg/ui"
)

// cluster has a deployment "api" with a healthy pod and one that ran out of memory.
type cluster struct{ ipc.KubeBridgeContract }

var ended = time.Date(2026, 1, 1, 10, 5, 0, 0, time.UTC)

func (cluster) GetContexts() ([]ipc.KubeContext, error) {
	return []ipc.KubeContext{{Name: "dev"}, {Name: "prod"}}, nil
}

func (cluster) GetPods(string, bool) ([]ipc.PodSummary, error) {
	return []ipc.PodSummary{
		{Name: "api-1", Namespace: "shop", Status: "Running", ReadyContainers: 1, TotalContainers: 1, Containers: []string{"app"}},
		{Name: "api-2", Namespace: "shop", Status: "OOMKilled", TotalContainers: 1, RestartCount: 3, Containers: []string{"app"}},
	}, nil
}

func (c cluster) GetControllerPods(where, ns, kind, name string) ([]ipc.PodSummary, error) {
	pods, _ := c.GetPods("", false)
	switch {
	case where != "dev" || ns != "shop":
		return nil, &ipc.AppError{Code: "NOT_FOUND", Message: "Not found", Details: name}
	case kind == "Pod":
		return pods[:1], nil
	case kind == "Service":
		return nil, nil
	}
	return pods, nil
}

func (c cluster) GetJobLatestPod(string, string, string, string) (*ipc.PodSummary, error) {
	pods, _ := c.GetPods("", false)
	return &pods[1], nil
}

func (cluster) GetResourceEvents(_, kind, _, _ string) ([]ipc.ResourceEvent, error) {
	if kind != "Pod" {
		return nil, errors.New("events is forbidden")
	}
	return []ipc.ResourceEvent{{Type: "Warning", Reason: "BackOff"}}, nil
}

func (cluster) GetContainerDetails(_, _, pod string) ([]ipc.ContainerDetail, error) {
	d := ipc.ContainerDetail{Name: "app"}
	if pod == "api-2" {
		d.LastTermination = &ipc.ContainerStateTerminated{ExitCode: 137, Reason: "OOMKilled", FinishedAt: &ended}
	}
	return []ipc.ContainerDetail{d}, nil
}

// GetLogWindow has a line for every minute from 10:00 to 10:09.
func (cluster) GetLogWindow(r ipc.LogWindowRequest) (*ipc.LogWindow, error) {
	w := &ipc.LogWindow{}
	for i := range 10 {
		at := time.Date(2026, 1, 1, 10, i, 0, 0, time.UTC)
		line := fmt.Sprintf("line %d", i)
		if i == 4 {
			line = "ERROR out of memory"
		}
		if r.At.IsZero() || at.Sub(r.At).Abs() <= r.Around {
			w.Lines = append(w.Lines, ipc.LogPayload{Line: line, Timestamp: at.Format(time.RFC3339Nano), ContainerName: "app"})
		}
	}
	return w, nil
}

// screen is a user who is in the cluster "dev" and refuses to go to another.
type screen struct {
	opened ui.LogsRequest
	marks  ui.Marks
}

func (s *screen) Look(_ context.Context, lines int) (*ui.Screen, error) {
	return &ui.Screen{InFront: "main window", Log: &ui.LogState{OnScreen: []string{strings.Repeat("é", maxLineBytes)}, LinesAfter: make([]string, lines)}}, nil
}
func (s *screen) UseContext(_ context.Context, name, _ string) (string, error) {
	if name != "" && name != "dev" {
		return "", errors.New("the user does not want that")
	}
	return "dev", nil
}
func (s *screen) OpenLogs(_ context.Context, r ui.LogsRequest) (*ui.LogState, error) {
	s.opened = r
	return &ui.LogState{Title: r.Name}, nil
}
func (s *screen) PointOut(_ context.Context, m ui.Marks) (*ui.LogState, error) {
	s.marks = m
	return &ui.LogState{}, nil
}

func connect(t *testing.T, url, token string) (*mcp.ClientSession, error) {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: url + path, HTTPClient: &http.Client{Transport: bearer(token)}, MaxRetries: -1}, nil)
	if err == nil {
		t.Cleanup(func() { _ = session.Close() })
	}
	return session, err
}

// tool returns what a call answers, or the error that the agent reads.
func tool[Out any](t *testing.T, c *mcp.ClientSession, name, arguments string) (out Out, problem string) {
	t.Helper()
	result, err := c.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: json.RawMessage(arguments)})
	if err != nil {
		return out, err.Error()
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if result.IsError {
		return out, text
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s: %v in %s", name, err, text)
	}
	return out, ""
}

func serve(t *testing.T) (*mcp.ClientSession, *screen) {
	t.Helper()
	s := &screen{}
	server := httptest.NewServer(New(cluster{}, s, "test").handler("secret"))
	t.Cleanup(server.Close)
	c, err := connect(t, server.URL, "secret")
	if err != nil {
		t.Fatal(err)
	}
	return c, s
}

func TestOnlyAgentsWithTheTokenGetIn(t *testing.T) {
	server := httptest.NewServer(New(cluster{}, &screen{}, "test").handler("secret"))
	defer server.Close()
	for name, tt := range map[string]struct {
		header map[string]string
		host   string
		want   int
	}{
		"allowed":        {map[string]string{"Authorization": "Bearer secret"}, "", http.StatusOK},
		"no token":       {nil, "", http.StatusUnauthorized},
		"wrong token":    {map[string]string{"Authorization": "Bearer secre"}, "", http.StatusUnauthorized},
		"a web page":     {map[string]string{"Authorization": "Bearer secret", "Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, "", http.StatusForbidden},
		"a rebound name": {map[string]string{"Authorization": "Bearer secret"}, "evil.example", http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+path, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			for k, v := range tt.header {
				r.Header.Set(k, v)
			}
			r.Host = tt.host
			response, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != tt.want {
				t.Errorf("got %s", response.Status)
			}
		})
	}
}

func TestServerStartsStopsAndTellsWhenThePortIsTaken(t *testing.T) {
	taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := New(cluster{}, &screen{}, "test")
	s.address = taken.Addr().String()
	if err := s.Set("one"); err == nil {
		t.Error("started on a port that is taken")
	}
	taken.Close()
	url := "http://" + s.address
	for _, token := range []string{"one", "two"} { // the second one replaces the first
		if err := s.Set(token); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := connect(t, url, "one"); err == nil {
		t.Error("the old token still works")
	}
	if _, err := connect(t, url, "two"); err != nil {
		t.Error(err)
	}
	if err := s.Set(""); err != nil {
		t.Error(err)
	}
	if _, err := connect(t, url, "two"); err == nil {
		t.Error("the server still runs")
	}
}

func TestToolsSayWhetherTheyOnlyRead(t *testing.T) {
	c, _ := serve(t)
	list, err := c.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var changing []string
	for _, tool := range list.Tools {
		if !tool.Annotations.ReadOnlyHint {
			changing = append(changing, tool.Name)
		}
	}
	slices.Sort(changing)
	if len(list.Tools) != 6 || !slices.Equal(changing, []string{"open_logs", "point_out"}) {
		t.Errorf("%d tools, of which %v change something", len(list.Tools), changing)
	}
}

func TestOpenLogs(t *testing.T) {
	c, s := serve(t)
	if _, problem := tool[ui.LogState](t, c, "open_logs", `{"kind":"deployments","namespace":"shop","name":"api","time":"2026-01-01T12:05:00+02:00","minutes":2,"container":"app"}`); problem != "" {
		t.Fatal(problem)
	}
	if r := s.opened; r.Context != "dev" || r.Kind != "Deployment" || len(r.Pods) != 2 || !r.At.Equal(ended) || r.Around != 2*time.Minute || r.Container != "app" {
		t.Errorf("opened %+v", r)
	}
	if _, problem := tool[ui.LogState](t, c, "open_logs", `{"kind":"CronJob","namespace":"shop","name":"nightly"}`); problem != "" || s.opened.Kind != "Pod" || s.opened.Name != "api-2" || !s.opened.At.IsZero() {
		t.Errorf("opened %+v, %s", s.opened, problem)
	}
	for arguments, want := range map[string]string{
		`{"kind":"Pod","namespace":"shop","name":"api","time":"2026-01-01T12:05:00"}`:  "with an offset",
		`{"kind":"Pod","namespace":"shop","name":"api","time":"2126-01-01T12:05:00Z"}`: "in the future",
		`{"kind":"Pod","namespace":"shop","name":"api","container":"nope"}`:            "only app",
		`{"kind":"Secret","namespace":"shop","name":"api"}`:                            "is not one of",
		`{"kind":"Pod","namespace":"all","name":"api"}`:                                "a namespace",
		`{"kind":"Service","namespace":"shop","name":"api"}`:                           "has no pods now",
		`{"kind":"Pod","namespace":"nowhere","name":"api"}`:                            "Not found: api",
		`{"kind":"Pod","namespace":"shop","name":"api","context":"prod"}`:              "does not want",
	} {
		if _, problem := tool[ui.LogState](t, c, "open_logs", arguments); !strings.Contains(problem, want) {
			t.Errorf("%s: %q", arguments, problem)
		}
	}
}

func TestReadLogs(t *testing.T) {
	c, _ := serve(t)
	for name, tt := range map[string]struct {
		arguments string
		want      []string
		note      string
	}{
		"latest":        {`"kind":"Pod","limit":2`, []string{"2026-01-01T10:08:00Z line 8", "2026-01-01T10:09:00Z line 9"}, "only the latest"},
		"around a time": {`"kind":"Pod","time":"2026-01-01T10:02:00Z","minutes":1`, []string{"2026-01-01T10:01:00Z line 1", "2026-01-01T10:02:00Z line 2", "2026-01-01T10:03:00Z line 3"}, ""},
		"of two pods":   {`"kind":"Deployment","contains":"MEMORY"`, []string{"2026-01-01T10:04:00Z [api-1/app] ERROR out of memory", "2026-01-01T10:04:00Z [api-2/app] ERROR out of memory"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			out, problem := tool[readOut](t, c, "read_logs", `{"namespace":"shop","name":"api",`+tt.arguments+`}`)
			if problem != "" || out.Context != "dev" || !slices.Equal(out.Lines, tt.want) {
				t.Errorf("got %+v, %s", out, problem)
			}
			if notes := strings.Join(out.Notes, "\n"); (notes == "") != (tt.note == "") || !strings.Contains(notes, tt.note) {
				t.Errorf("notes %q", notes)
			}
		})
	}
}

func TestNearestKeepsWhatIsClosest(t *testing.T) {
	lines := []string{"a", "b", "c", "d", "e"}
	for _, tt := range []struct {
		middle, limit, room int
		want                string
	}{{2, 9, 99, "abcde"}, {2, 3, 99, "bcd"}, {5, 2, 99, "de"}, {0, 2, 99, "ab"}, {2, 9, 3, "bcd"}, {2, 9, 0, ""}} {
		room := tt.room
		if got := strings.Join(nearest(lines, tt.middle, tt.limit, &room), ""); got != tt.want {
			t.Errorf("%+v: got %q", tt, got)
		}
	}
}

func TestDiagnose(t *testing.T) {
	c, _ := serve(t)
	d, problem := tool[diagnosis](t, c, "diagnose", `{"kind":"Deployment","namespace":"shop","name":"api"}`)
	if problem != "" || len(d.Pods) != 2 || d.Pods[0].Name != "api-2" {
		t.Fatalf("got %+v, %s", d, problem)
	}
	p := d.Pods[0].Containers[0]
	if p.LastTermination.ExitCode != 137 || len(p.LastLines) != 6 || !strings.HasSuffix(p.LastLines[5], "line 5") || len(p.Problems) != 1 || len(d.Pods[0].Events) != 1 {
		t.Errorf("got %+v", d.Pods[0])
	}
	if len(d.Notes) != 1 || !strings.Contains(d.Notes[0], "forbidden") {
		t.Errorf("notes %q", d.Notes)
	}
}

func TestLookPointOutAndFind(t *testing.T) {
	c, s := serve(t)
	l, problem := tool[ui.Screen](t, c, "what_am_i_looking_at", `{"log_lines":9999}`)
	if problem != "" || len(l.Log.LinesAfter) != 500 || !strings.HasSuffix(l.Log.OnScreen[0], "é… (2000 more bytes)") {
		t.Errorf("got %+v, %s", l, problem)
	}

	if _, problem := tool[ui.LogState](t, c, "point_out", `{"hide":["a"],"search":"b","time":"-10m"}`); problem != "" || s.marks.Search != "b" || time.Since(s.marks.At) < 9*time.Minute {
		t.Errorf("marks %+v, %s", s.marks, problem)
	}
	if _, problem := tool[ui.LogState](t, c, "point_out", `{"hide":[" "]}`); problem == "" {
		t.Error("an empty pattern would hide every line")
	}

	found, problem := tool[findOut](t, c, "find_resources", `{"kind":"pods","name":"API-2"}`)
	if problem != "" || found.Total != 1 || found.Resources[0].Status != "OOMKilled" {
		t.Errorf("got %+v, %s", found, problem)
	}
	if found, _ := tool[findOut](t, c, "find_resources", `{"kind":"Context"}`); found.Total != 2 {
		t.Errorf("got %+v", found)
	}
	if _, problem := tool[findOut](t, c, "find_resources", `{"kind":"Secret"}`); problem == "" {
		t.Error("lists secrets")
	}
}
