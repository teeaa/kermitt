package kube

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	clientauthenticationv1 "k8s.io/client-go/pkg/apis/clientauthentication/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

func TestAuthGate_SingleInFlightAuth(t *testing.T) {
	gate := NewAuthGate()

	attempt, err := gate.TryBeginAuth(true)
	if err != nil {
		t.Fatalf("expected first TryBeginAuth to succeed, got %v", err)
	}

	var rejected atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := gate.TryBeginAuth(true); errors.Is(err, ErrAuthInProgress) {
				rejected.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := rejected.Load(); got != 10 {
		t.Fatalf("expected all 10 concurrent TryBeginAuth calls to fail with ErrAuthInProgress, got %d", got)
	}

	gate.CompleteAuthSuccess(attempt)
	if _, err := gate.TryBeginAuth(true); err != nil {
		t.Fatalf("expected TryBeginAuth after success to succeed, got %v", err)
	}
}

func TestAuthGate_UnfinishedAuthBlocksWhileUnfocusedOrAsleep(t *testing.T) {
	gate := NewAuthGate()

	var resumeCount atomic.Int32
	var pauseEvents []bool
	var mu sync.Mutex
	gate.SetCallbacks(
		func(paused bool) {
			mu.Lock()
			pauseEvents = append(pauseEvents, paused)
			mu.Unlock()
		},
		func() {
			resumeCount.Add(1)
		},
		nil,
	)

	// Start attempt #1, browser opens and steals focus, attempt fails without user finishing.
	attempt, err := gate.TryBeginAuth(true)
	if err != nil {
		t.Fatalf("attempt 1 should start: %v", err)
	}
	gate.SetFocused(false)
	gate.CompleteAuthFailure(attempt)

	// While unfocused, retries must be blocked.
	if _, err := gate.TryBeginAuth(true); !errors.Is(err, ErrAuthPaused) {
		t.Fatalf("expected ErrAuthPaused while unfocused after failure, got %v", err)
	}

	// Computer and display enter sleep.
	gate.SetScreenAsleep(true)
	gate.SetSystemAsleep(true)
	if _, err := gate.TryBeginAuth(true); !errors.Is(err, ErrAuthPaused) {
		t.Fatalf("expected ErrAuthPaused while asleep, got %v", err)
	}

	// Simulate macOS Dark Wake (system wakes while display/screen remains asleep).
	gate.SetSystemAsleep(false)
	if !gate.IsAsleep() {
		t.Fatal("expected IsAsleep to remain true during Dark Wake while screen is asleep")
	}
	if _, err := gate.TryBeginAuth(true); !errors.Is(err, ErrAuthPaused) {
		t.Fatalf("expected ErrAuthPaused during Dark Wake, got %v", err)
	}

	// Display wakes, but Kermitt still does not have focus.
	gate.SetScreenAsleep(false)
	if _, err := gate.TryBeginAuth(true); !errors.Is(err, ErrAuthPaused) {
		t.Fatalf("expected ErrAuthPaused while awake but unfocused, got %v", err)
	}
	if got := resumeCount.Load(); got != 0 {
		t.Fatalf("expected 0 resume callbacks while unfocused, got %d", got)
	}

	// User returns and focuses Kermitt -> gate unpauses and allows one fresh attempt.
	gate.SetFocused(true)
	if got := resumeCount.Load(); got != 1 {
		t.Fatalf("expected 1 resume callback on focus regain, got %d", got)
	}
	if _, err := gate.TryBeginAuth(true); err != nil {
		t.Fatalf("expected fresh TryBeginAuth to succeed after regaining focus, got %v", err)
	}
}

func TestAuthGate_ResetPreservesOSState(t *testing.T) {
	gate := NewAuthGate()
	attempt, err := gate.TryBeginAuth(true)
	if err != nil {
		t.Fatal(err)
	}
	gate.SetFocused(false)
	gate.SetSystemAsleep(true)
	gate.CompleteAuthFailure(attempt)

	gate.Reset()
	snap := gate.Snapshot()
	if snap.AuthInFlight || snap.AuthFailedPending || snap.AwaitingResume {
		t.Fatalf("expected Reset to clear auth flags, got %+v", snap)
	}
	if snap.Focused || !snap.SystemAsleep {
		t.Fatalf("expected Reset to preserve OS focus/sleep state, got %+v", snap)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func makeExecTokenOutput(token string, exp time.Time) []byte {
	payload := map[string]any{
		"kind":       "ExecCredential",
		"apiVersion": clientauthenticationv1.SchemeGroupVersion.String(),
		"status": map[string]any{
			"token":               token,
			"expirationTimestamp": exp.UTC().Format(time.RFC3339),
		},
	}
	b, _ := json.Marshal(payload)
	return b
}

func TestGuardedExecAuthenticator_PreventsDuplicateAuthTabs(t *testing.T) {
	gate := NewAuthGate()
	var authSuccessCount atomic.Int32
	gate.SetCallbacks(nil, nil, func() {
		authSuccessCount.Add(1)
	})

	execCfg := &clientcmdapi.ExecConfig{
		Command:    "aws",
		Args:       []string{"eks", "get-token"},
		APIVersion: clientauthenticationv1.SchemeGroupVersion.String(),
	}
	auth, err := NewGuardedExecAuthenticator(context.Background(), execCfg, nil, gate)
	if err != nil {
		t.Fatalf("NewGuardedExecAuthenticator failed: %v", err)
	}
	defer auth.Close()

	var execCalls atomic.Int32
	execStarted := make(chan struct{})
	releaseExec := make(chan struct{})

	auth.runner = func(ctx context.Context, cmdPath string, args []string, env []string) ([]byte, []byte, error) {
		if execCalls.Add(1) == 1 {
			close(execStarted)
		}
		select {
		case <-releaseExec:
			return makeExecTokenOutput("aws-token-1", time.Now().Add(15*time.Minute)), nil, nil
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}

	var receivedAuthHeader atomic.Value
	rt := auth.WrapTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		receivedAuthHeader.Store(req.Header.Get("Authorization"))
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("{}")),
			Header:     make(http.Header),
		}, nil
	}))

	// Launch request #1 with a short HTTP timeout (simulating 4s GetInitialState timeout while user logs in via browser).
	req1Ctx, cancel1 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel1()
	req1, _ := http.NewRequestWithContext(req1Ctx, http.MethodGet, "https://eks.example.com/api/v1/pods", nil)
	_, err1 := rt.RoundTrip(req1)
	<-execStarted

	if !errors.Is(err1, ErrAuthInProgress) {
		t.Fatalf("expected short-timeout request to return ErrAuthInProgress while exec stays running, got %v", err1)
	}

	// While attempt #1 is still running, fire 15 concurrent polling requests (pods, namespaces, nodes, etc.).
	var blocked atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 15; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodGet, "https://eks.example.com/api/v1/namespaces", nil)
			if _, err := rt.RoundTrip(req); errors.Is(err, ErrAuthInProgress) {
				blocked.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := blocked.Load(); got != 15 {
		t.Fatalf("expected all 15 concurrent requests to fail fast with ErrAuthInProgress, got %d", got)
	}
	if got := execCalls.Load(); got != 1 {
		t.Fatalf("expected exec plugin to be invoked exactly once, got %d", got)
	}

	// User finishes AWS SSO login in browser -> background exec completes and caches token.
	close(releaseExec)
	auth.Wait()

	if got := authSuccessCount.Load(); got != 1 {
		t.Fatalf("expected onAuthSuccess callback once, got %d", got)
	}

	// Subsequent parallel requests reuse the cached token without re-running exec.
	for i := 0; i < 5; i++ {
		req, _ := http.NewRequest(http.MethodGet, "https://eks.example.com/api/v1/pods", nil)
		resp, err := rt.RoundTrip(req)
		if err != nil {
			t.Fatalf("expected cached-token request %d to succeed, got %v", i, err)
		}
		_ = resp.Body.Close()
	}

	if got := execCalls.Load(); got != 1 {
		t.Fatalf("expected still only 1 exec call after cached requests, got %d", got)
	}
	if got, _ := receivedAuthHeader.Load().(string); got != "Bearer aws-token-1" {
		t.Fatalf("expected Bearer aws-token-1 header, got %q", got)
	}
}

func TestGuardedExecAuthenticator_UnfinishedAuthPausedOvernight(t *testing.T) {
	gate := NewAuthGate()
	execCfg := &clientcmdapi.ExecConfig{
		Command:    "aws",
		Args:       []string{"eks", "get-token"},
		APIVersion: clientauthenticationv1.SchemeGroupVersion.String(),
	}
	auth, err := NewGuardedExecAuthenticator(context.Background(), execCfg, nil, gate)
	if err != nil {
		t.Fatalf("NewGuardedExecAuthenticator failed: %v", err)
	}
	defer auth.Close()

	var execCalls atomic.Int32
	failNext := atomic.Bool{}
	failNext.Store(true)

	auth.runner = func(ctx context.Context, cmdPath string, args []string, env []string) ([]byte, []byte, error) {
		execCalls.Add(1)
		if failNext.Load() {
			return nil, []byte("SSO session expired"), errors.New("exit status 255")
		}
		return makeExecTokenOutput("aws-token-morning", time.Now().Add(15*time.Minute)), nil, nil
	}

	rt := auth.WrapTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader("{}")),
			Header:     make(http.Header),
		}, nil
	}))

	// Evening: attempt #1 runs, browser opens (app loses focus), user leaves without finishing -> exec fails.
	gate.SetFocused(false)
	req, _ := http.NewRequest(http.MethodGet, "https://eks.example.com/api/v1/pods", nil)
	if _, err := rt.RoundTrip(req); err == nil {
		t.Fatal("expected attempt #1 to fail")
	}
	if got := execCalls.Load(); got != 1 {
		t.Fatalf("expected 1 exec call, got %d", got)
	}

	// Overnight / weekend: dozens of polls while unfocused and/or asleep must NOT call exec again.
	for i := 0; i < 20; i++ {
		if i == 5 {
			gate.SetSystemAsleep(true)
			gate.SetScreenAsleep(true)
		}
		if i == 10 {
			// Power Nap / Dark Wake
			gate.SetSystemAsleep(false)
		}
		if i == 15 {
			// Screen wakes, still unfocused
			gate.SetScreenAsleep(false)
		}
		pollReq, _ := http.NewRequest(http.MethodGet, "https://eks.example.com/api/v1/pods", nil)
		_, err := rt.RoundTrip(pollReq)
		if !errors.Is(err, ErrAuthPaused) {
			t.Fatalf("poll %d: expected ErrAuthPaused, got %v", i, err)
		}
	}
	if got := execCalls.Load(); got != 1 {
		t.Fatalf("expected ZERO additional exec calls overnight/weekend, got total %d", got)
	}

	// Next morning: user clicks Kermitt (regains focus) and completes auth.
	failNext.Store(false)
	gate.SetFocused(true)

	morningReq, _ := http.NewRequest(http.MethodGet, "https://eks.example.com/api/v1/pods", nil)
	resp, err := rt.RoundTrip(morningReq)
	if err != nil {
		t.Fatalf("expected morning request after regaining focus to succeed, got %v", err)
	}
	_ = resp.Body.Close()
	if got := execCalls.Load(); got != 2 {
		t.Fatalf("expected exactly 2 total exec calls (1 evening + 1 morning), got %d", got)
	}
}

func TestGuardedExecAuthenticator_UnauthorizedWhileUnfocusedPausesRetries(t *testing.T) {
	gate := NewAuthGate()
	execCfg := &clientcmdapi.ExecConfig{
		Command:    "aws",
		Args:       []string{"eks", "get-token"},
		APIVersion: clientauthenticationv1.SchemeGroupVersion.String(),
	}
	auth, err := NewGuardedExecAuthenticator(context.Background(), execCfg, nil, gate)
	if err != nil {
		t.Fatalf("NewGuardedExecAuthenticator failed: %v", err)
	}
	defer auth.Close()

	var execCalls atomic.Int32
	auth.runner = func(ctx context.Context, cmdPath string, args []string, env []string) ([]byte, []byte, error) {
		execCalls.Add(1)
		return makeExecTokenOutput("token-1", time.Now().Add(15*time.Minute)), nil, nil
	}

	statusCode := atomic.Int32{}
	statusCode.Store(http.StatusOK)

	rt := auth.WrapTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: int(statusCode.Load()),
			Body:       io.NopCloser(strings.NewReader("{}")),
			Header:     make(http.Header),
		}, nil
	}))

	// Initial authenticated request succeeds.
	req1, _ := http.NewRequest(http.MethodGet, "https://eks.example.com/api/v1/pods", nil)
	resp1, err := rt.RoundTrip(req1)
	if err != nil {
		t.Fatalf("initial request failed: %v", err)
	}
	_ = resp1.Body.Close()

	// App loses focus and server returns 401.
	gate.SetFocused(false)
	statusCode.Store(http.StatusUnauthorized)
	req2, _ := http.NewRequest(http.MethodGet, "https://eks.example.com/api/v1/pods", nil)
	resp2, err := rt.RoundTrip(req2)
	if err != nil {
		t.Fatalf("expected 401 response without transport error, got %v", err)
	}
	_ = resp2.Body.Close()

	// Subsequent poll while unfocused must NOT re-run exec plugin.
	req3, _ := http.NewRequest(http.MethodGet, "https://eks.example.com/api/v1/pods", nil)
	if _, err := rt.RoundTrip(req3); !errors.Is(err, ErrAuthPaused) {
		t.Fatalf("expected ErrAuthPaused after 401 while unfocused, got %v", err)
	}
	if got := execCalls.Load(); got != 1 {
		t.Fatalf("expected exec plugin not to re-run while unfocused after 401, got %d calls", got)
	}
}

func TestGuardedExecAuthenticator_CloseCancelsInFlightExecWithoutMutatingGate(t *testing.T) {
	gate := NewAuthGate()
	execCfg := &clientcmdapi.ExecConfig{
		Command:    "aws",
		Args:       []string{"eks", "get-token"},
		APIVersion: clientauthenticationv1.SchemeGroupVersion.String(),
	}
	auth, err := NewGuardedExecAuthenticator(context.Background(), execCfg, nil, gate)
	if err != nil {
		t.Fatalf("NewGuardedExecAuthenticator failed: %v", err)
	}

	started := make(chan struct{})
	cancelled := make(chan struct{})
	auth.runner = func(ctx context.Context, cmdPath string, args []string, env []string) ([]byte, []byte, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return nil, nil, ctx.Err()
	}

	rt := auth.WrapTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatal("base transport should not be called")
		return nil, nil
	}))

	reqCtx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, "https://eks.example.com/api/v1/pods", nil)
	_, _ = rt.RoundTrip(req)
	<-started

	// Simulate context switch: retire old authenticator and reset gate.
	auth.Close()
	gate.Reset()

	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("expected Close to cancel in-flight exec command")
	}
	auth.Wait()

	// Gate must remain clean (not marked AuthFailedPending by retired authenticator).
	snap := gate.Snapshot()
	if snap.AuthFailedPending || snap.AuthInFlight {
		t.Fatalf("expected clean gate after retired authenticator closed, got %+v", snap)
	}
}

func TestGuardedExecAuthenticator_ContextSwitchDuringARequest(t *testing.T) {
	gate := NewAuthGate()
	gate.SetCallbacks(func(paused bool) { t.Errorf("the informers of the new context were told: paused %v", paused) }, nil, nil)
	auth, err := NewGuardedExecAuthenticator(context.Background(), &clientcmdapi.ExecConfig{
		Command:    "aws",
		APIVersion: clientauthenticationv1.SchemeGroupVersion.String(),
	}, nil, gate)
	if err != nil {
		t.Fatal(err)
	}
	auth.runner = func(context.Context, string, []string, []string) ([]byte, []byte, error) {
		t.Error("the plugin of the old context ran")
		return nil, nil, context.Canceled
	}
	// The request finds that its credentials have expired, and then the context is switched
	auth.cachedCreds = &execCredentials{token: "old", exp: time.Now().Add(-time.Hour)}
	auth.now = func() time.Time {
		auth.Close()
		gate.Reset()
		return time.Now()
	}
	if _, err := auth.getCredentials(context.Background()); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	auth.Wait()
}

func TestDefaultExecRunner_DoesNotWaitForWhatThePluginLeftBehind(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not installed")
	}
	// Like a browser that was opened for the login, sleep keeps the output open
	for name, tt := range map[string]struct {
		script  string
		timeout time.Duration
		want    string
		wantErr bool
	}{
		"finished": {"sleep 6 & echo token", time.Minute, "token\n", false},
		"failed":   {"sleep 6 & exit 3", time.Minute, "", true},
		"stopped":  {"sleep 6 & wait", 200 * time.Millisecond, "", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), tt.timeout)
			defer cancel()
			began := time.Now()
			out, _, err := defaultExecRunner(ctx, "sh", []string{"-c", tt.script}, os.Environ())
			if string(out) != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("got %q, %v", out, err)
			}
			if took := time.Since(began); took > 4*time.Second {
				t.Errorf("it took %v", took)
			}
		})
	}
}

func TestAuthGateStaysPausedWhileDisplayWakesLocked(t *testing.T) {
	gate := NewAuthGate()
	gate.SetScreenLocked(true)
	gate.SetScreenAsleep(true)

	gate.SetScreenAsleep(false) // the display wakes and shows the lock screen
	if _, err := gate.TryBeginAuth(true); !errors.Is(err, ErrAuthPaused) {
		t.Fatalf("expected ErrAuthPaused while the screen is locked, got %v", err)
	}

	gate.SetScreenLocked(false)
	if _, err := gate.TryBeginAuth(true); err != nil {
		t.Fatalf("expected auth to be allowed after unlocking, got %v", err)
	}
}

func TestAuthGate_IgnoresOutdatedAttempts(t *testing.T) {
	gate := NewAuthGate()
	begin := func() uint64 {
		t.Helper()
		attempt, err := gate.TryBeginAuth(true)
		if err != nil {
			t.Fatal(err)
		}
		return attempt
	}
	old := begin()
	gate.CompleteAuthSuccess(old)

	current := begin()
	gate.CompleteAuthSuccess(old)
	gate.CompleteAuthFailure(old)
	gate.AbandonAuth(old)
	gate.RecordUnauthorized(old)
	if s := gate.Snapshot(); !s.AuthInFlight || s.AuthFailedPending {
		t.Errorf("an old attempt changed the one in flight: %+v", s)
	}
	gate.CompleteAuthSuccess(current)
	gate.RecordUnauthorized(old)
	if s := gate.Snapshot(); s.AuthFailedPending {
		t.Errorf("rejected old credentials block new ones: %+v", s)
	}
	gate.Reset()
	gate.RecordUnauthorized(current)
	if s := gate.Snapshot(); s.AuthFailedPending {
		t.Errorf("credentials from before a reset count: %+v", s)
	}

	gate.CompleteAuthSuccess(begin())
	gate.RecordUnauthorized(gate.attempt)
	if _, err := gate.TryBeginAuth(true); !errors.Is(err, ErrAuthPaused) {
		t.Errorf("after the current credentials were rejected, a new attempt gives %v", err)
	}
}

// The callbacks run in the order of the changes, and may change the gate themselves.
func TestAuthGate_CallbacksInOrder(t *testing.T) {
	gate := NewAuthGate()
	entered, release := make(chan struct{}), make(chan struct{})
	var got []bool // only touched by callbacks, which never overlap
	gate.SetCallbacks(func(paused bool) {
		if len(got) == 0 {
			close(entered)
			<-release
		}
		got = append(got, paused)
		if len(got) == 2 {
			gate.SetScreenLocked(true)
		}
	}, nil, nil)

	done := make(chan struct{})
	go func() {
		gate.SetSystemAsleep(true)
		close(done)
	}()
	<-entered
	gate.SetSystemAsleep(false) // overtakes the callback that is still running
	close(release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock")
	}
	if want := []bool{true, false, true}; !slices.Equal(got, want) {
		t.Errorf("paused: got %v, want %v", got, want)
	}
}

func TestAuthGateRoundTripper_OnlyAuthFailuresPause(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler) // drops the connection
	}))
	defer srv.Close()
	fail := func(err error) roundTripFunc {
		return func(*http.Request) (*http.Response, error) { return nil, err }
	}
	for name, tc := range map[string]struct {
		base   http.RoundTripper
		cancel bool
		pauses bool
	}{
		"timeout":            {base: fail(context.DeadlineExceeded)},
		"cancelled":          {base: fail(errors.New("stopped")), cancel: true},
		"connection dropped": {base: http.DefaultTransport},
		"provider failed":    {base: fail(errors.New("no valid id-token")), pauses: true},
		"unauthorized": {pauses: true, base: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusUnauthorized, Body: http.NoBody}, nil
		})},
	} {
		t.Run(name, func(t *testing.T) {
			gate := NewAuthGate()
			var paused []bool
			gate.SetCallbacks(func(p bool) { paused = append(paused, p) }, nil, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancel {
				cancel()
			}
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
			resp, err := authGateWrapper(gate, true, &atomic.Bool{})(tc.base).RoundTrip(req)
			if err == nil {
				_ = resp.Body.Close()
			}
			if s := gate.Snapshot(); s.AuthInFlight || s.AuthFailedPending != tc.pauses {
				t.Errorf("after %v: %+v", err, s)
			}
			// Pausing during the attempt would cancel it, if an informer makes it
			if slices.Contains(paused, true) != tc.pauses || slices.Contains(paused, false) {
				t.Errorf("paused: %v", paused)
			}
		})
	}
}

func TestGuardedExecAuthenticator_StaleUnauthorizedKeepsLoginInFlight(t *testing.T) {
	gate := NewAuthGate()
	auth, err := NewGuardedExecAuthenticator(context.Background(), &clientcmdapi.ExecConfig{
		Command:    "aws",
		APIVersion: clientauthenticationv1.SchemeGroupVersion.String(),
	}, nil, gate)
	if err != nil {
		t.Fatal(err)
	}
	defer auth.Close()
	var logins atomic.Int32
	loggingIn, finish := make(chan struct{}), make(chan struct{})
	auth.runner = func(context.Context, string, []string, []string) ([]byte, []byte, error) {
		if logins.Add(1) == 2 {
			close(loggingIn)
			<-finish
		}
		return makeExecTokenOutput("token", time.Now().Add(time.Hour)), nil, nil
	}
	sent, reject := make(chan struct{}), make(chan struct{})
	rt := auth.WrapTransport(roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/slow" {
			close(sent)
			<-reject
			return &http.Response{StatusCode: http.StatusUnauthorized, Body: http.NoBody}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	}))
	get := func(path string) error {
		req, _ := http.NewRequest(http.MethodGet, "https://eks.example.com"+path, nil)
		resp, err := rt.RoundTrip(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}

	slow, second := make(chan error, 1), make(chan error, 1)
	go func() { slow <- get("/slow") }()
	<-sent
	auth.invalidateCredentials(auth.getCachedCredentials())
	go func() { second <- get("/pods") }()
	<-loggingIn
	gate.SetFocused(false) // the browser opened
	close(reject)
	if err := <-slow; err != nil {
		t.Fatal(err)
	}
	gate.SetFocused(true)
	if err := get("/pods"); !errors.Is(err, ErrAuthInProgress) {
		t.Errorf("during the login, a request gives %v", err)
	}
	close(finish)
	if err := <-second; err != nil {
		t.Error(err)
	}
	if n := logins.Load(); n != 2 {
		t.Errorf("%d logins, want 2", n)
	}
}

func TestGuardedExecAuthenticator_RenewsCredentialsBeforeTheyExpire(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	auth := &GuardedExecAuthenticator{now: func() time.Time { return now }}
	for _, tt := range []struct {
		name         string
		age, expires time.Duration
		usable       bool
	}{
		{"long to go", time.Hour, time.Minute, true},
		{"about to expire", time.Hour, 10 * time.Second, false},
		{"about to expire, but new", time.Second, 10 * time.Second, true}, // or a plugin with short-lived ones runs for every request
		{"expired", time.Second, -time.Second, false},
	} {
		auth.cachedCreds = &execCredentials{token: "t", fetchedAt: now.Add(-tt.age), exp: now.Add(tt.expires)}
		if got := auth.getCachedCredentials() != nil; got != tt.usable {
			t.Errorf("%s: usable is %v", tt.name, got)
		}
	}
}

func TestEncodeExecInfo_PassesClusterConfigFromKubeconfig(t *testing.T) {
	config, err := clientcmd.RESTConfigFromKubeConfig([]byte(`
apiVersion: v1
kind: Config
current-context: test
contexts:
- name: test
  context: {cluster: test, user: test}
clusters:
- name: test
  cluster:
    server: https://example.test
    min-connection-pool-size: 3
    extensions:
    - name: client.authentication.k8s.io/exec
      extension: {audience: my-cluster}
users:
- name: test
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1
      command: plugin
      interactiveMode: Never
      provideClusterInfo: true
`))
	if err != nil {
		t.Fatal(err)
	}
	cluster, err := rest.ConfigToExecCluster(config)
	if err != nil {
		t.Fatal(err)
	}

	got, err := encodeExecInfo(config.ExecProvider.APIVersion, true, cluster)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"kind":"ExecCredential","apiVersion":"client.authentication.k8s.io/v1","spec":{"cluster":{` +
		`"server":"https://example.test","min-connection-pool-size":3,"config":{"audience":"my-cluster"}},"interactive":false}}`
	if string(got) != want {
		t.Errorf("exec info:\n got %s\nwant %s", got, want)
	}
}
