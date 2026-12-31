package agent

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/teeaa/kermitt/pkg/ui"
)

const allowed = `{"preferences":{"kermitt:agents":"true","kermitt:agent-token":"secret"}}`

// relayed connects an agent to a relay for an app that is closed until the relay opens it.
func relayed(t *testing.T, saved string) (agent *mcp.ClientSession, app *Server, opened *int, r *relay) {
	t.Helper()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = free.Close()
	app = New(cluster{}, &screen{}, "test")
	app.address = free.Addr().String()
	t.Cleanup(func() { _ = app.Set("") })

	file := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(file, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	opened = new(int)
	r = &relay{version: "test", address: app.address, settings: file, open: func() error {
		*opened++
		return app.Set("secret")
	}}
	here, there := mcp.NewInMemoryTransports()
	if _, err := r.server().Connect(context.Background(), there, nil); err != nil {
		t.Fatal(err)
	}
	agent, err = mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(context.Background(), here, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = agent.Close() })
	return agent, app, opened, r
}

func TestStdioOpensTheAppForTheFirstCall(t *testing.T) {
	agent, app, opened, _ := relayed(t, allowed)
	if list, err := agent.ListTools(context.Background(), nil); err != nil || len(list.Tools) != 6 || *opened != 0 {
		t.Fatalf("listing the tools gave %+v, %v and opened the app %d times", list, err, *opened)
	}
	var calls sync.WaitGroup
	for range 3 {
		calls.Go(func() {
			if s, problem := tool[ui.Screen](t, agent, "what_am_i_looking_at", `{"log_lines":2}`); s.InFront != "main window" || len(s.Log.LinesAfter) != 2 {
				t.Errorf("got %+v, %s", s, problem)
			}
		})
	}
	calls.Wait()
	if *opened != 1 {
		t.Errorf("opened the app %d times", *opened)
	}
	if _, problem := tool[any](t, agent, "read_logs", `{"kind":"Pod","namespace":"shop","name":"api-1","time":"14:32"}`); !strings.Contains(problem, "offset") {
		t.Errorf("the error of the tool is %q", problem)
	}

	// The user closed it since
	_ = app.Set("")
	if _, problem := tool[ui.Screen](t, agent, "what_am_i_looking_at", `{}`); problem != "" || *opened != 2 {
		t.Errorf("opened %d times, %s", *opened, problem)
	}
}

func TestStdioKeepsAgentsOut(t *testing.T) {
	agent, _, opened, _ := relayed(t, `{}`)
	if _, problem := tool[any](t, agent, "what_am_i_looking_at", `{}`); !strings.Contains(problem, "Settings > Agents") || *opened != 0 {
		t.Errorf("opened %d times, %q", *opened, problem)
	}

	agent, _, _, r := relayed(t, allowed)
	r.open = func() error { return errors.New("no such app") }
	if _, problem := tool[any](t, agent, "what_am_i_looking_at", `{}`); !strings.Contains(problem, "no such app") {
		t.Errorf("got %q", problem)
	}
}
