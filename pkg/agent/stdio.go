package agent

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/teeaa/kermitt/pkg/ui"
)

const startTime = 30 * time.Second

// relay is the MCP server of an agent that runs this program itself. It knows the tools, passes their calls on to the
// server in the app, and opens the app for that if it is closed.
type relay struct {
	version  string
	address  string
	settings string // the file with the token
	open     func() error

	opening sync.Mutex
}

// Stdio serves an agent over stdin and stdout until it hangs up.
func Stdio(ctx context.Context, version, settings string) error {
	r := &relay{version: version, address: address, settings: settings, open: opener()}
	return r.server().Run(ctx, &mcp.StdioTransport{})
}

func (r *relay) server() *mcp.Server {
	s := (&tools{}).server(r.version)
	s.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			call, ok := request.GetParams().(*mcp.CallToolParamsRaw)
			if !ok {
				return next(ctx, method, request)
			}
			result, err := r.call(ctx, call)
			if err != nil {
				result = &mcp.CallToolResult{}
				result.SetError(err)
			}
			return result, nil
		}
	})
	return s
}

func (r *relay) call(ctx context.Context, call *mcp.CallToolParamsRaw) (*mcp.CallToolResult, error) {
	token, err := ui.SavedAgentToken(r.settings)
	if err != nil {
		return nil, fmt.Errorf("could not read the settings of Kermitt: %w", err)
	}
	if token == "" {
		return nil, errors.New("agents may not connect to Kermitt. The user can allow it in Kermitt, in Settings > Agents")
	}
	if err := r.ready(ctx); err != nil {
		return nil, err
	}
	// A session for each call, so that it does not matter if Kermitt was closed since the last one
	session, err := mcp.NewClient(&mcp.Implementation{Name: "kermitt mcp", Version: r.version}, nil).Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: "http://" + r.address + path, HTTPClient: &http.Client{Transport: bearer(token)}, MaxRetries: -1, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("could not connect to Kermitt: %w", err)
	}
	defer func() { _ = session.Close() }()
	return session.CallTool(ctx, &mcp.CallToolParams{Name: call.Name, Arguments: call.Arguments})
}

// ready opens Kermitt if it is closed and waits until it takes calls.
func (r *relay) ready(ctx context.Context) error {
	r.opening.Lock() // calls that come together open it once
	defer r.opening.Unlock()
	if r.listening(ctx) {
		return nil
	}
	if err := r.open(); err != nil {
		return fmt.Errorf("could not open Kermitt: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, startTime)
	defer cancel()
	for !r.listening(ctx) {
		select {
		case <-ctx.Done():
			return errors.New("the user has Kermitt open now, but it does not take calls yet. It may be waiting for a cluster or a sign-in, or show a problem in Settings > Agents. Ask the user to look, and then try again")
		case <-time.After(200 * time.Millisecond):
		}
	}
	return nil
}

func (r *relay) listening(ctx context.Context) bool {
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp", r.address)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// opener returns what opens the app that this program is part of, unless it did so before and that still runs.
func opener() func() error {
	var runs atomic.Bool
	return func() error {
		if runs.Load() {
			return nil
		}
		program, err := os.Executable()
		if err != nil {
			return err
		}
		// shortcut: outside a macOS bundle the app can close with the terminal of the agent. Give it a session of its own once there are Linux releases
		cmd := exec.CommandContext(context.Background(), program)
		if bundle, _, ok := strings.Cut(program, "/Contents/MacOS/"); ok {
			cmd = exec.CommandContext(context.Background(), "/usr/bin/open", bundle)
			cmd.Env = []string{"HOME=" + os.Getenv("HOME")} // as from Finder, and not with the KUBECONFIG of the agent
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		runs.Store(true)
		go func() {
			_ = cmd.Wait()
			runs.Store(false)
		}()
		return nil
	}
}

// bearer adds the token to requests.
type bearer string

func (t bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(t))
	return http.DefaultTransport.RoundTrip(r)
}
