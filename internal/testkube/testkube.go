// Package testkube provides helpers that keep tests away from real Kubernetes clusters.
package testkube

import (
	"fmt"
	"os"
	"path/filepath"
)

// OfflineContext is the current context of the isolated kubeconfig.
const OfflineContext = "kermitt-test-offline"

// IsolateKubeconfig points KUBECONFIG at a temporary file whose only cluster is an unreachable
// loopback address, and hides any in-cluster configuration. Call the returned cleanup when done.
func IsolateKubeconfig() (cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "kermitt-kubeconfig-*")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "config")
	// Port 1 on loopback refuses connections immediately, so tests fail fast instead of timing out.
	content := fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: %[1]s
clusters:
- name: %[1]s
  cluster: {server: "https://127.0.0.1:1"}
users:
- name: %[1]s
  user: {token: test}
contexts:
- name: %[1]s
  context: {cluster: %[1]s, user: %[1]s}
`, OfflineContext)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	for key, value := range map[string]string{
		"KUBECONFIG":              path,
		"KUBERNETES_SERVICE_HOST": "",
		"KUBERNETES_SERVICE_PORT": "",
	} {
		if err := os.Setenv(key, value); err != nil {
			_ = os.RemoveAll(dir)
			return nil, err
		}
	}
	return func() { _ = os.RemoveAll(dir) }, nil
}
