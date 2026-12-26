package kube

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/pkg/apis/clientauthentication"
	clientauthenticationv1 "k8s.io/client-go/pkg/apis/clientauthentication/v1"
	clientauthenticationv1beta1 "k8s.io/client-go/pkg/apis/clientauthentication/v1beta1"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/client-go/transport"
	"k8s.io/client-go/util/connrotation"
)

const (
	execInfoEnvName        = "KUBERNETES_EXEC_INFO"
	defaultMaxAuthDuration = 10 * time.Minute
	// credentialsRenewal is how long before they expire credentials are renewed, so none expires on its way
	// to the server.
	credentialsRenewal = 30 * time.Second
)

type execCredentials struct {
	token     string
	cert      *tls.Certificate
	certPEM   []byte
	keyPEM    []byte
	exp       time.Time
	fetchedAt time.Time
	attempt   uint64 // the AuthGate attempt that obtained them
}

type execAttemptResult struct {
	creds *execCredentials
	err   error
}

type execRunnerFunc func(ctx context.Context, cmdPath string, args []string, env []string) (stdout []byte, stderr []byte, err error)

// GuardedExecAuthenticator implements Kubernetes client.authentication.k8s.io
// exec credential plugins while coordinating interactive authentication attempts
// through an AuthGate.
//
// Key guarantees:
//   - Valid cached credentials are served lock-free (RLock) with full concurrency.
//   - When credentials are missing or expired, at most ONE exec plugin invocation
//     can run at a time; concurrent callers immediately receive ErrAuthInProgress
//     rather than queueing behind a mutex or spawning additional browser auth tabs.
//   - The exec command is decoupled from short per-request HTTP timeouts (e.g. 4-10s)
//     so an interactive browser SSO flow is not killed prematurely, while HTTP callers
//     still unblock cleanly when their request context expires.
//   - If an authentication call fails or times out without completing, subsequent
//     attempts are blocked while the computer is asleep or the app lacks focus.
type GuardedExecAuthenticator struct {
	config          *clientcmdapi.ExecConfig
	cluster         *clientauthentication.Cluster
	gate            *AuthGate
	lifecycleCtx    context.Context
	lifecycleCancel context.CancelFunc
	closed          atomic.Bool

	runner          execRunnerFunc
	now             func() time.Time
	environ         func() []string
	maxAuthDuration time.Duration

	conns *connrotation.ConnectionTracker // of the clientsets

	mu          sync.RWMutex
	cachedCreds *execCredentials
	wg          sync.WaitGroup
}

// NewGuardedExecAuthenticator constructs a GuardedExecAuthenticator for the given
// kubeconfig ExecConfig and AuthGate.
func NewGuardedExecAuthenticator(
	parentCtx context.Context,
	config *clientcmdapi.ExecConfig,
	cluster *clientauthentication.Cluster,
	gate *AuthGate,
) (*GuardedExecAuthenticator, error) {
	if config == nil {
		return nil, fmt.Errorf("exec config is nil")
	}
	if config.Command == "" {
		return nil, fmt.Errorf("exec config command is empty")
	}
	if config.APIVersion != clientauthenticationv1.SchemeGroupVersion.String() &&
		config.APIVersion != clientauthenticationv1beta1.SchemeGroupVersion.String() {
		return nil, fmt.Errorf("unsupported exec plugin apiVersion %q", config.APIVersion)
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if gate == nil {
		gate = NewAuthGate()
	}

	lifecycleCtx, cancel := context.WithCancel(parentCtx)
	return &GuardedExecAuthenticator{
		config:          config.DeepCopy(),
		cluster:         cluster,
		gate:            gate,
		lifecycleCtx:    lifecycleCtx,
		lifecycleCancel: cancel,
		runner:          defaultExecRunner,
		now:             time.Now,
		environ:         os.Environ,
		maxAuthDuration: defaultMaxAuthDuration,
		conns:           connrotation.NewConnectionTracker(),
	}, nil
}

// Close cancels any in-flight exec plugin command and prevents this authenticator
// from mutating the shared AuthGate after it has been retired (e.g. on context switch
// or application shutdown).
func (a *GuardedExecAuthenticator) Close() {
	if a == nil {
		return
	}
	a.closed.Store(true)
	a.lifecycleCancel()
}

// Wait blocks until any in-flight exec goroutine launched by this authenticator has exited.
func (a *GuardedExecAuthenticator) Wait() {
	if a == nil {
		return
	}
	a.wg.Wait()
}

// WrapTransport returns an http.RoundTripper that injects exec plugin credentials
// guarded by the authenticator's AuthGate.
func (a *GuardedExecAuthenticator) WrapTransport(base http.RoundTripper) http.RoundTripper {
	return &guardedExecRoundTripper{
		auth: a,
		base: base,
	}
}

// dial opens the connections of the clientsets, with the timeouts that client-go uses by default.
func (a *GuardedExecAuthenticator) dial() *transport.DialHolder {
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	return &transport.DialHolder{Dial: connrotation.NewDialerWithTracker(dialer.DialContext, a.conns).DialContext}
}

// GetClientCert returns a cached or freshly fetched TLS client certificate if the
// exec plugin provides one, or (nil, nil) for token-only plugins (such as AWS EKS).
func (a *GuardedExecAuthenticator) GetClientCert() (*tls.Certificate, error) {
	if creds := a.getCachedCredentials(); creds != nil {
		return creds.cert, nil
	}
	creds, err := a.getCredentials(a.lifecycleCtx)
	if err != nil {
		return nil, err
	}
	return creds.cert, nil
}

func (a *GuardedExecAuthenticator) getCachedCredentials() *execCredentials {
	a.mu.RLock()
	defer a.mu.RUnlock()
	creds := a.cachedCreds
	if creds == nil {
		return nil
	}
	if !creds.exp.IsZero() {
		now := a.now()
		left := creds.exp.Sub(now)
		// Just fetched ones are used to the end, or a plugin that gives short-lived ones would run for every request
		if left < 0 || left < credentialsRenewal && now.Sub(creds.fetchedAt) > credentialsRenewal {
			return nil
		}
	}
	return creds
}

func (a *GuardedExecAuthenticator) invalidateCredentials(stale *execCredentials) {
	a.mu.Lock()
	if a.cachedCreds == stale {
		a.cachedCreds = nil
	}
	a.mu.Unlock()
}

func (a *GuardedExecAuthenticator) getCredentials(reqCtx context.Context) (*execCredentials, error) {
	if a.closed.Load() {
		return nil, context.Canceled
	}
	if creds := a.getCachedCredentials(); creds != nil {
		return creds, nil
	}

	// Gate interactive/external authentication so at most one attempt runs at a time,
	// and no retries occur while the computer is asleep or the app lacks focus.
	attempt, err := a.gate.tryBeginAuth(true, a.closed.Load)
	if err != nil {
		return nil, err
	}

	// Double-check cache in case another attempt completed just before TryBeginAuth.
	if creds := a.getCachedCredentials(); creds != nil {
		a.gate.AbandonAuth(attempt)
		return creds, nil
	}

	done := make(chan execAttemptResult, 1)
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		creds, err := a.runExecPlugin()
		if err != nil {
			if a.closed.Load() {
				a.gate.AbandonAuth(attempt)
			} else {
				slog.Warn("[AUTH] Kubernetes exec credential plugin failed",
					"command", a.config.Command,
					"error", err,
				)
				a.gate.CompleteAuthFailure(attempt)
			}
			done <- execAttemptResult{err: err}
			return
		}

		creds.fetchedAt = a.now()
		creds.attempt = attempt
		a.mu.Lock()
		a.cachedCreds = creds
		a.mu.Unlock()
		if creds.cert != nil {
			a.conns.CloseAll() // a connection keeps the certificate it was opened with
		}

		if a.closed.Load() {
			a.gate.AbandonAuth(attempt)
		} else {
			slog.Info("[AUTH] Kubernetes exec credential plugin succeeded",
				"command", a.config.Command,
				"hasToken", creds.token != "",
				"hasCert", creds.cert != nil,
				"expiresAt", creds.exp,
			)
			a.gate.CompleteAuthSuccess(attempt)
		}
		done <- execAttemptResult{creds: creds}
	}()

	if reqCtx == nil {
		res := <-done
		return res.creds, res.err
	}

	select {
	case res := <-done:
		return res.creds, res.err
	case <-reqCtx.Done():
		// The individual HTTP request timed out (e.g. 4-10s) while the user is still
		// completing browser SSO login. Leave the exec command running so it can finish
		// without being killed, and keep authInFlight=true so no second tab opens.
		return nil, ErrAuthInProgress
	}
}

func (a *GuardedExecAuthenticator) runExecPlugin() (*execCredentials, error) {
	cmdCtx, cancel := context.WithTimeout(a.lifecycleCtx, a.maxAuthDuration)
	defer cancel()

	env, err := a.buildEnv()
	if err != nil {
		return nil, err
	}

	stdout, stderr, err := a.runner(cmdCtx, a.config.Command, a.config.Args, env)
	if err != nil {
		stderrMsg := strings.TrimSpace(string(stderr))
		if errors.Is(cmdCtx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("exec plugin %q timed out waiting for authentication after %s", a.config.Command, a.maxAuthDuration)
		}
		if stderrMsg != "" {
			return nil, fmt.Errorf("exec plugin %q failed: %w (%s)", a.config.Command, err, stderrMsg)
		}
		return nil, fmt.Errorf("exec plugin %q failed: %w", a.config.Command, err)
	}

	return parseExecCredentialOutput(stdout, a.config.APIVersion)
}

func (a *GuardedExecAuthenticator) buildEnv() ([]string, error) {
	execInfoJSON, err := encodeExecInfo(a.config.APIVersion, a.config.ProvideClusterInfo, a.cluster)
	if err != nil {
		return nil, err
	}

	baseEnv := a.environ()
	env := make([]string, 0, len(baseEnv)+len(a.config.Env)+1)
	env = append(env, baseEnv...)
	for _, kv := range a.config.Env {
		env = append(env, kv.Name+"="+kv.Value)
	}
	env = append(env, execInfoEnvName+"="+string(execInfoJSON))
	return env, nil
}

func encodeExecInfo(apiVersion string, provideClusterInfo bool, cluster *clientauthentication.Cluster) ([]byte, error) {
	type execClusterPayload struct {
		Server                   string `json:"server,omitempty"`
		TLSServerName            string `json:"tls-server-name,omitempty"`
		InsecureSkipTLSVerify    bool   `json:"insecure-skip-tls-verify,omitempty"`
		CertificateAuthorityData []byte `json:"certificate-authority-data,omitempty"`
		ProxyURL                 string `json:"proxy-url,omitempty"`
		DisableCompression       bool   `json:"disable-compression,omitempty"`
	}
	type execSpecPayload struct {
		Cluster     *execClusterPayload `json:"cluster,omitempty"`
		Interactive bool                `json:"interactive"`
	}
	type execInfoPayload struct {
		Kind       string          `json:"kind"`
		APIVersion string          `json:"apiVersion"`
		Spec       execSpecPayload `json:"spec"`
	}

	payload := execInfoPayload{
		Kind:       "ExecCredential",
		APIVersion: apiVersion,
		Spec: execSpecPayload{
			Interactive: false,
		},
	}
	if provideClusterInfo && cluster != nil {
		payload.Spec.Cluster = &execClusterPayload{
			Server:                   cluster.Server,
			TLSServerName:            cluster.TLSServerName,
			InsecureSkipTLSVerify:    cluster.InsecureSkipTLSVerify,
			CertificateAuthorityData: cluster.CertificateAuthorityData,
			ProxyURL:                 cluster.ProxyURL,
			DisableCompression:       cluster.DisableCompression,
		}
	}
	return json.Marshal(payload)
}

func parseExecCredentialOutput(stdout []byte, expectedAPIVersion string) (*execCredentials, error) {
	type execStatus struct {
		ExpirationTimestamp   *metav1.Time `json:"expirationTimestamp,omitempty"`
		Token                 string       `json:"token,omitempty"`
		ClientCertificateData string       `json:"clientCertificateData,omitempty"`
		ClientKeyData         string       `json:"clientKeyData,omitempty"`
	}
	type execResponse struct {
		Kind       string      `json:"kind"`
		APIVersion string      `json:"apiVersion"`
		Status     *execStatus `json:"status"`
	}

	var resp execResponse
	if err := json.Unmarshal(stdout, &resp); err != nil {
		return nil, fmt.Errorf("decoding exec credential output: %w", err)
	}
	if resp.APIVersion != "" && resp.APIVersion != expectedAPIVersion {
		return nil, fmt.Errorf("exec plugin returned apiVersion %q, expected %q", resp.APIVersion, expectedAPIVersion)
	}
	if resp.Status == nil {
		return nil, fmt.Errorf("exec plugin returned empty status")
	}
	if resp.Status.Token == "" && resp.Status.ClientCertificateData == "" && resp.Status.ClientKeyData == "" {
		return nil, fmt.Errorf("exec plugin returned neither token nor client certificate")
	}
	if (resp.Status.ClientCertificateData == "") != (resp.Status.ClientKeyData == "") {
		return nil, fmt.Errorf("exec plugin returned only one of clientCertificateData or clientKeyData")
	}

	creds := &execCredentials{
		token: resp.Status.Token,
	}
	if resp.Status.ExpirationTimestamp != nil {
		creds.exp = resp.Status.ExpirationTimestamp.Time
	}
	if resp.Status.ClientCertificateData != "" && resp.Status.ClientKeyData != "" {
		cert, err := tls.X509KeyPair([]byte(resp.Status.ClientCertificateData), []byte(resp.Status.ClientKeyData))
		if err != nil {
			return nil, fmt.Errorf("parsing exec plugin client certificate: %w", err)
		}
		if len(cert.Certificate) > 0 {
			leaf, err := x509.ParseCertificate(cert.Certificate[0])
			if err != nil {
				return nil, fmt.Errorf("parsing exec plugin leaf certificate: %w", err)
			}
			cert.Leaf = leaf
		}
		creds.cert = &cert
		creds.certPEM = []byte(resp.Status.ClientCertificateData)
		creds.keyPEM = []byte(resp.Status.ClientKeyData)
	}
	return creds, nil
}

func defaultExecRunner(ctx context.Context, cmdPath string, args []string, env []string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, cmdPath, args...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second // don't wait for a browser that the plugin opened, which can keep the output open
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // the plugin itself succeeded
	}
	return stdout.Bytes(), stderr.Bytes(), err
}

type guardedExecRoundTripper struct {
	auth *GuardedExecAuthenticator
	base http.RoundTripper
}

func (r *guardedExecRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.auth.gate.IsAsleep() {
		return nil, ErrAuthPaused
	}

	if req.Header.Get("Authorization") != "" {
		return r.base.RoundTrip(req)
	}

	creds, err := r.auth.getCredentials(req.Context())
	if err != nil {
		return nil, fmt.Errorf("getting credentials: %w", err)
	}

	reqToSend := req
	if creds.token != "" {
		reqToSend = req.Clone(req.Context())
		reqToSend.Header.Set("Authorization", "Bearer "+creds.token)
	}

	resp, err := r.base.RoundTrip(reqToSend)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		r.auth.invalidateCredentials(creds)
		// Pause retries if the app is unfocused/asleep, or if a freshly-fetched
		// credential was immediately rejected (avoiding a 401 retry storm).
		freshlyFetched := !creds.fetchedAt.IsZero() && r.auth.now().Sub(creds.fetchedAt) < 15*time.Second
		if freshlyFetched || !r.auth.gate.IsFocused() || r.auth.gate.IsAsleep() {
			r.auth.gate.RecordUnauthorized(creds.attempt)
		}
	}
	return resp, nil
}
