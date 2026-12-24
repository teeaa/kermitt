package kube

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"k8s.io/client-go/rest"
)

func TestNewClientManager(t *testing.T) {
	cm, err := NewClientManager()
	if err != nil {
		t.Fatalf("expected NewClientManager not to fail critically: %v", err)
	}
	if cm == nil {
		t.Fatal("expected ClientManager not to be nil")
	}

	// Test default namespace resolution
	ns := cm.GetCurrentNamespace()
	if ns == "" {
		t.Errorf("expected non-empty default namespace, got empty")
	}

	// Test switching to non-existent context
	err = cm.SwitchContext("non-existent-test-context-xyz-999")
	if err == nil {
		t.Errorf("expected error when switching to invalid context, got nil")
	}
}

func TestClientManager_ConcurrentAccess(t *testing.T) {
	cm, err := NewClientManager()
	if err != nil {
		t.Fatalf("failed to create client manager: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = cm.GetCurrentContext()
			_ = cm.GetCurrentNamespace()
			_, _ = cm.GetRawConfig()
			_, _ = cm.GetClientset()
		}()
	}
	wg.Wait()
}

func TestClientManager_ActiveNamespace(t *testing.T) {
	cm, err := NewClientManager()
	if err != nil {
		t.Fatalf("failed to create client manager: %v", err)
	}

	cm.SetActiveNamespace("custom-ns")
	if cm.GetActiveNamespace() != "custom-ns" {
		t.Errorf("expected custom-ns, got %s", cm.GetActiveNamespace())
	}
}

func TestSwitchContext_LateFailureKeepsPreviousLogin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config")
	// The "bad" login helper passes kubeconfig validation and is only rejected while building clients.
	if err := os.WriteFile(path, []byte(`apiVersion: v1
kind: Config
current-context: good
clusters: [{name: c, cluster: {server: "https://127.0.0.1:1"}}]
contexts:
- {name: good, context: {cluster: c, user: good}}
- {name: bad, context: {cluster: c, user: bad}}
users:
- {name: good, user: {exec: {apiVersion: client.authentication.k8s.io/v1, command: "true", interactiveMode: Never}}}
- {name: bad, user: {exec: {apiVersion: client.authentication.k8s.io/v9, command: "true", interactiveMode: Never}}}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
	cm, err := NewClientManager()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cm.GetClientset(); err != nil {
		t.Fatal(err)
	}
	login := cm.execAuth

	if err := cm.SwitchContext("bad"); err == nil {
		t.Fatal("expected switching to an unsupported login helper to fail")
	}
	if cm.GetCurrentContext() != "good" || login == nil || cm.execAuth != login || login.closed.Load() {
		t.Errorf("expected the previous context's login helper to keep working, context=%q", cm.GetCurrentContext())
	}
}

// Shells and file copy connect with this config directly, not through the clientsets' transport.
func TestGetRestConfig_IncludesCertificateFromLoginPlugin(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	certDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := json.Marshal(map[string]any{
		"apiVersion": "client.authentication.k8s.io/v1",
		"kind":       "ExecCredential",
		"status": map[string]string{
			"clientCertificateData": string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER})),
			"clientKeyData":         string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	credentialPath, path := filepath.Join(dir, "credential.json"), filepath.Join(dir, "config")
	kubeconfig := fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: c
clusters: [{name: c, cluster: {server: "https://127.0.0.1:1"}}]
contexts: [{name: c, context: {cluster: c, user: u}}]
users: [{name: u, user: {exec: {apiVersion: client.authentication.k8s.io/v1, command: cat, args: [%q], interactiveMode: Never}}}]
`, credentialPath)
	for file, content := range map[string][]byte{credentialPath: credential, path: []byte(kubeconfig)} {
		if err := os.WriteFile(file, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KUBECONFIG", path)
	cm, err := NewClientManager()
	if err != nil {
		t.Fatal(err)
	}
	defer cm.Close()

	config, err := cm.GetRestConfig(context.Background(), "c")
	if err != nil {
		t.Fatal(err)
	}
	tlsConfig, err := rest.TLSConfigFor(config)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tlsConfig.GetClientCertificate(&tls.CertificateRequestInfo{})
	if err != nil || len(cert.Certificate) != 1 || !bytes.Equal(cert.Certificate[0], certDER) {
		t.Fatalf("the plugin's certificate is not used: %v", err)
	}
	if _, err := cm.GetRestConfig(context.Background(), "other"); !errors.Is(err, ErrContextChanged) {
		t.Errorf("expected ErrContextChanged for a context that is not active, got %v", err)
	}
}
