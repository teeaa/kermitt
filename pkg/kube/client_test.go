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
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestNewClientManager(t *testing.T) {
	cm := NewClientManager()
	if cm == nil {
		t.Fatal("expected ClientManager not to be nil")
	}

	// Test default namespace resolution
	ns := cm.GetCurrentNamespace()
	if ns == "" {
		t.Errorf("expected non-empty default namespace, got empty")
	}

	// Test switching to non-existent context
	err := cm.SwitchContext("non-existent-test-context-xyz-999")
	if err == nil {
		t.Errorf("expected error when switching to invalid context, got nil")
	}
}

func TestClientManager_ConcurrentAccess(t *testing.T) {
	cm := NewClientManager()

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
	cm := NewClientManager()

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
	cm := NewClientManager()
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

// certificateCredential is what a login plugin gives for a new client certificate with that serial number.
func certificateCredential(t *testing.T, serial int64) (credential, certDER []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(serial), NotAfter: time.Now().Add(time.Hour)}
	certDER, err = x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	credential, err = json.Marshal(map[string]any{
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
	return credential, certDER
}

// newCertificateManager returns a manager for a server whose login plugin prints the file at credentialPath.
func newCertificateManager(t *testing.T, server string, credential []byte) (cm *ClientManager, credentialPath string) {
	t.Helper()
	dir := t.TempDir()
	credentialPath, path := filepath.Join(dir, "credential.json"), filepath.Join(dir, "config")
	kubeconfig := fmt.Sprintf(`apiVersion: v1
kind: Config
current-context: c
clusters: [{name: c, cluster: {server: %q, insecure-skip-tls-verify: true}}]
contexts: [{name: c, context: {cluster: c, user: u}}]
users: [{name: u, user: {exec: {apiVersion: client.authentication.k8s.io/v1, command: cat, args: [%q], interactiveMode: Never}}}]
`, server, credentialPath)
	for file, content := range map[string][]byte{credentialPath: credential, path: []byte(kubeconfig)} {
		if err := os.WriteFile(file, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("KUBECONFIG", path)
	cm = NewClientManager()
	t.Cleanup(cm.Close)
	return cm, credentialPath
}

// Shells and file copy connect with this config directly, not through the clientsets' transport.
func TestGetRestConfig_IncludesCertificateFromLoginPlugin(t *testing.T) {
	credential, certDER := certificateCredential(t, 1)
	cm, _ := newCertificateManager(t, "https://127.0.0.1:1", credential)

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

// An open connection keeps its certificate, so a new one only counts on a new connection.
func TestRenewedCertificateIsUsed(t *testing.T) {
	var revoked atomic.Bool
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.TLS.PeerCertificates) == 0 || revoked.Load() && r.TLS.PeerCertificates[0].SerialNumber.Int64() == 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"major":"1","minor":"38"}`)
	}))
	srv.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	credential, _ := certificateCredential(t, 1)
	cm, credentialPath := newCertificateManager(t, srv.URL, credential)
	clientset, err := cm.GetClientset()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := clientset.Discovery().ServerVersion(); err != nil {
		t.Fatal(err)
	}
	revoked.Store(true)
	credential, _ = certificateCredential(t, 2)
	if err := os.WriteFile(credentialPath, credential, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := clientset.Discovery().ServerVersion(); err == nil {
		t.Fatal("expected the first certificate to be refused")
	}
	cm.AllowAuthRetry()
	if _, err := clientset.Discovery().ServerVersion(); err != nil {
		t.Errorf("with the new certificate: %v", err)
	}
}

// Shells, file copies and port forwards each build a transport from the rest.Config.
func TestGetRestConfig_KeepsToTheAuthGate(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})) // client-go sends no login without TLS
	defer srv.Close()
	var logins atomic.Int32
	if err := rest.RegisterAuthProviderPlugin("kermitt-test", func(string, map[string]string, rest.AuthProviderConfigPersister) (rest.AuthProvider, error) {
		return countingProvider{&logins}, nil
	}); err != nil {
		t.Fatal(err)
	}
	for name, user := range map[string]string{"token": "token: t", "auth provider": "auth-provider: {name: kermitt-test}"} {
		t.Run(name, func(t *testing.T) {
			logins.Store(0)
			path := filepath.Join(t.TempDir(), "config")
			if err := os.WriteFile(path, fmt.Appendf(nil, `apiVersion: v1
kind: Config
current-context: c
clusters: [{name: c, cluster: {server: %q, insecure-skip-tls-verify: true}}]
contexts: [{name: c, context: {cluster: c, user: u}}]
users: [{name: u, user: {%s}}]
`, srv.URL, user), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("KUBECONFIG", path)
			cm := NewClientManager()
			defer cm.Close()
			var successes int
			cm.AuthGate().SetCallbacks(nil, nil, func() { successes++ })
			config, err := cm.GetRestConfig(t.Context(), "c")
			if err != nil {
				t.Fatal(err)
			}
			get := func() error {
				rt, err := rest.TransportFor(config)
				if err != nil {
					t.Fatal(err)
				}
				req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
				resp, err := rt.RoundTrip(req)
				if err == nil {
					_ = resp.Body.Close()
				}
				return err
			}

			cm.SetSystemAsleep(true)
			if err := get(); !errors.Is(err, ErrAuthPaused) || logins.Load() != 0 {
				t.Errorf("asleep: %v after %d logins", err, logins.Load())
			}
			cm.SetSystemAsleep(false)
			for range 2 {
				if err := get(); err != nil {
					t.Error(err)
				}
			}
			if name == "auth provider" && successes != 1 {
				t.Errorf("%d logins for one context, want 1 (provider asked %d times)", successes, logins.Load())
			}
		})
	}
}

type countingProvider struct{ logins *atomic.Int32 }

func (p countingProvider) Login() error { return nil }
func (p countingProvider) WrapTransport(rt http.RoundTripper) http.RoundTripper {
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		p.logins.Add(1)
		return rt.RoundTrip(req)
	})
}

const twoContexts = `apiVersion: v1
kind: Config
current-context: one
clusters: [{name: c, cluster: {server: "https://127.0.0.1:1"}}]
contexts:
- {name: one, context: {cluster: c, user: u}}
- {name: two, context: {cluster: c, user: u}}
users: [{name: u, user: {token: t}}]
`

func newTwoContextManager(t *testing.T) *ClientManager {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte(twoContexts), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
	cm := NewClientManager()
	t.Cleanup(cm.Close)
	return cm
}

// A request that got its client just before the switch is sent after it.
func TestSwitchContext_OldLoginLeavesTheNewContextAlone(t *testing.T) {
	const provider = "kermitt-test-refused"
	if err := rest.RegisterAuthProviderPlugin(provider, func(string, map[string]string, rest.AuthProviderConfigPersister) (rest.AuthProvider, error) {
		return refusingProvider{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(path, []byte(strings.Replace(twoContexts, "token: t", "auth-provider: {name: "+provider+"}", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", path)
	cm := NewClientManager()
	t.Cleanup(cm.Close)
	old, err := cm.GetStreamingClientset()
	if err != nil {
		t.Fatal(err)
	}
	list := func(cs *kubernetes.Clientset) error {
		_, err := cs.CoreV1().Pods("shop").List(t.Context(), metav1.ListOptions{})
		return err
	}
	if err := cm.SwitchContext("two"); err != nil {
		t.Fatal(err)
	}
	if err := list(old); !errors.Is(err, context.Canceled) {
		t.Errorf("a request of the old context: %v", err)
	}
	if s := cm.AuthGate().Snapshot(); s.AuthInFlight || s.AuthFailedPending {
		t.Errorf("the old context changed the gate of the new one: %+v", s)
	}
	// The new context's own login still counts
	current, err := cm.GetStreamingClientset()
	if err != nil {
		t.Fatal(err)
	}
	if err := list(current); err == nil || !cm.AuthGate().Snapshot().AuthFailedPending {
		t.Errorf("the login of the new context: %v, %+v", err, cm.AuthGate().Snapshot())
	}
}

// refusingProvider can't log in.
type refusingProvider struct{}

func (refusingProvider) Login() error { return nil }
func (refusingProvider) WrapTransport(http.RoundTripper) http.RoundTripper {
	return roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("no valid id-token") })
}

func TestSwitchContext_AuthCallbackMayUseManager(t *testing.T) {
	cm := newTwoContextManager(t)
	attempt, err := cm.AuthGate().TryBeginAuth(true)
	if err != nil {
		t.Fatal(err)
	}
	cm.AuthGate().CompleteAuthFailure(attempt)
	resumedIn := make(chan string, 1)
	cm.AuthGate().SetCallbacks(func(bool) { resumedIn <- cm.GetCurrentContext() }, nil, nil)

	switched := make(chan error, 1)
	go func() { switched <- cm.SwitchContext("two") }()
	select {
	case err := <-switched:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock")
	}
	if got := <-resumedIn; got != "two" {
		t.Errorf("resumed in context %q", got)
	}
}

func TestGetRawConfig_ReturnsCopy(t *testing.T) {
	cm := newTwoContextManager(t)
	raw, err := cm.GetRawConfig()
	if err != nil {
		t.Fatal(err)
	}
	raw.Contexts["one"].AuthInfo = "changed"
	delete(raw.Contexts, "two")
	if len(cm.rawConfig.Contexts) != 2 || cm.authIdentityLocked() != "u" {
		t.Error("changing the returned config changes that of the manager")
	}
}
