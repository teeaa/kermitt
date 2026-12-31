// Package agent is the MCP server that lets an AI agent on this computer read logs and see what is on screen.
// Nothing in it changes a cluster.
package agent

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/teeaa/kermitt/pkg/ui"
)

// The port is always the same, as it is in the settings of the agents. It is below those that systems hand out.
const (
	address = "127.0.0.1:27650"
	path    = "/mcp"

	maxRequest = 1 << 20
)

// Screen is what the server needs of the interface. ui.App is one.
type Screen interface {
	Look(ctx context.Context, logLines int) (*ui.Screen, error)
	UseContext(ctx context.Context, name, what string) (string, error)
	OpenLogs(ctx context.Context, r ui.LogsRequest) (*ui.LogState, error)
	PointOut(ctx context.Context, marks ui.Marks) (*ui.LogState, error)
}

// Server is the MCP server, which runs while it has a token.
type Server struct {
	tools   *tools
	version string
	address string

	mu   sync.Mutex
	stop func() // nil while it does not run
}

func New(bridge ipc.KubeBridgeContract, screen Screen, version string) *Server {
	return &Server{tools: &tools{bridge, screen}, version: version, address: address}
}

// Set starts the server for agents that have this token, in place of an earlier one. Without a token it stops.
func (s *Server) Set(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		s.stop()
		s.stop = nil
		slog.Info("[AGENT] Stopped")
	}
	if token == "" {
		return nil
	}
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", s.address)
	if err != nil {
		return fmt.Errorf("could not listen for agents on %s: %w", s.address, err)
	}
	server := &http.Server{Handler: s.handler(token), ReadHeaderTimeout: 5 * time.Second}
	s.stop = func() {
		_ = server.Close()
		_ = listener.Close() // which the server does not know yet if it has only just started
	}
	go func() {
		if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			slog.Error("[AGENT] The server stopped", "error", err)
		}
	}()
	slog.Info("[AGENT] Listening", "address", listener.Addr().String())
	return nil
}

func (s *Server) handler(token string) http.Handler {
	server := s.tools.server(s.version)
	// Stateless, so that agents stay connected when Kermitt starts again
	calls := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	want := []byte("Bearer " + token)
	mux := http.NewServeMux()
	mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			slog.Warn("[AGENT] Refused a request without the right token")
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "The token is missing or wrong. Kermitt shows how to connect in Settings > Agents.", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxRequest)
		calls.ServeHTTP(w, r)
	})
	return http.NewCrossOriginProtection().Handler(mux) // against web pages
}
