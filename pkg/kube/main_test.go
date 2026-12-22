package kube

import (
	"fmt"
	"os"
	"testing"

	"github.com/teeaa/kermitt/internal/testkube"
)

// TestMain isolates the whole package from the developer's kubeconfig so that tests building a real
// ClientManager can never reach an actual cluster.
func TestMain(m *testing.M) {
	cleanup, err := testkube.IsolateKubeconfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "failed to isolate kubeconfig:", err)
		os.Exit(1)
	}
	code := m.Run()
	cleanup()
	os.Exit(code)
}
