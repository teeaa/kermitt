package kube

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	clientauthenticationv1 "k8s.io/client-go/pkg/apis/clientauthentication/v1"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

func TestAuthGate_SingleInFlightAuth(t *testing.T) {
	gate := NewAuthGate()

	if err := gate.TryBeginAuth(); err != nil {
		t.Fatalf("expected first TryBeginAuth to succeed, got %v", err)
	}

	var rejected atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := gate.TryBeginAuth(); errors.Is(err, ErrAuthInProgress) {
				rejected.Add(1)
			}
		}()
	}
	wg.Wait()

	if got := rejected.Load(); got != 10 {
		t.Fatalf("expected all 10 concurrent TryBeginAuth calls to fail with ErrAuthInProgress, got %d", got)
	}

	gate.CompleteAuthSuccess()
	if err := gate.TryBeginAuth(); err != nil {
		t.Fatalf("expected TryBeginAuth after success to succeed, got %v", err)
	}
	gate.CompleteAuthSuccess()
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
	if err := gate.TryBeginAuth(); err != nil {
		t.Fatalf("attempt 1 should start: %v", err)
	}
	gate.SetFocused(false)
	gate.CompleteAuthFailure()

	// While unfocused, retries must be blocked.
	if err := gate.TryBeginAuth(); !errors.Is(err, ErrAuthPaused) {
		t.Fatalf("expected ErrAuthPaused while unfocused after failure, got %v", err)
	}

	// Computer and display enter sleep.
	gate.SetScreenAsleep(true)
	gate.SetSystemAsleep(true)
	if err := gate.TryBeginAuth(); !errors.Is(err, ErrAuthPaused) {
		t.Fatalf("expected ErrAuthPaused while asleep, got %v", err)
	}

	// Simulate macOS Dark Wake (system wakes while display/screen remains asleep).
	gate.SetSystemAsleep(false)
	if !gate.IsAsleep() {
		t.Fatal("expected IsAsleep to remain true during Dark Wake while screen is asleep")
	}
	if err := gate.TryBeginAuth(); !errors.Is(err, ErrAuthPaused) {
		t.Fatalf("expected ErrAuthPaused during Dark Wake, got %v", err)
	}

	// Display wakes, but Kermitt still does not have focus.
	gate.SetScreenAsleep(false)
	if err := gate.TryBeginAuth(); !errors.Is(err, ErrAuthPaused) {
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
	if err := gate.TryBeginAuth(); err != nil {
		t.Fatalf("expected fresh TryBeginAuth to succeed after regaining focus, got %v", err)
	}
	gate.CompleteAuthSuccess()
}

func TestAuthGate_ResetPreservesOSState(t *testing.T) {
	gate := NewAuthGate()
	gate.SetFocused(false)
	gate.SetSystemAsleep(true)
	gate.CompleteAuthFailure()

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

func TestAuthGateStaysPausedWhileDisplayWakesLocked(t *testing.T) {
	gate := NewAuthGate()
	gate.SetScreenLocked(true)
	gate.SetScreenAsleep(true)

	gate.SetScreenAsleep(false) // the display wakes and shows the lock screen
	if err := gate.TryBeginAuth(); !errors.Is(err, ErrAuthPaused) {
		t.Fatalf("expected ErrAuthPaused while the screen is locked, got %v", err)
	}

	gate.SetScreenLocked(false)
	if err := gate.TryBeginAuth(); err != nil {
		t.Fatalf("expected auth to be allowed after unlocking, got %v", err)
	}
}
