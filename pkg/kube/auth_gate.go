package kube

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"sync"
	"sync/atomic"

	"k8s.io/client-go/transport"
)

var (
	// ErrAuthInProgress indicates a previous authentication call has not finished yet.
	ErrAuthInProgress = errors.New("authentication is already in progress")
	// ErrAuthPaused indicates authentication attempts are paused while the system is asleep
	// or the application does not have focus after an unfinished authentication attempt.
	ErrAuthPaused = errors.New("authentication is paused while the system is asleep or the app is unfocused")
)

// AuthGateState is an immutable point-in-time snapshot of AuthGate state.
type AuthGateState struct {
	Focused           bool
	SystemAsleep      bool
	ScreenAsleep      bool
	ScreenLocked      bool
	AuthInFlight      bool
	AuthFailedPending bool
	AwaitingResume    bool
}

// IsAsleep reports whether the system or the display is asleep, or the screen is locked.
func (s AuthGateState) IsAsleep() bool {
	return s.SystemAsleep || s.ScreenAsleep || s.ScreenLocked
}

// AuthGate coordinates interactive Kubernetes authentication (such as AWS SSO / EKS exec plugins)
// so that at most one authentication call runs at a time, and if a previous authentication call
// has not finished (still running or failed without completing), no new authentication attempt
// is started while the computer is asleep or the app does not have focus.
type AuthGate struct {
	mu                sync.Mutex
	focused           bool
	systemAsleep      bool
	screenAsleep      bool
	screenLocked      bool
	authInFlight      bool
	authFailedPending bool
	awaitingResume    bool
	attempt           uint64 // the latest one; a reset takes a number too, so older attempts no longer count
	interactive       bool   // the attempt in flight is

	onPauseChanged func(paused bool)
	onResumeReady  func()
	onAuthSuccess  func()

	paused  bool     // what onPauseChanged was last told, or is about to be
	calls   []func() // callbacks that are still to be made
	calling bool     // a goroutine is making the calls
}

// NewAuthGate creates an AuthGate initialized to awake and focused.
func NewAuthGate() *AuthGate {
	return &AuthGate{
		focused: true,
	}
}

// SetCallbacks registers lifecycle callbacks. They are made in order and outside the internal mutex, so they
// may use the gate. While one runs, another goroutine's change returns without waiting for its own callbacks.
//   - onPauseChanged: called with true when polling/informers should pause, false when they may resume.
//   - onResumeReady: called when the user returns (focus regained or system woke while focused)
//     after a pending/unfinished auth state so the UI can perform a single refresh.
//   - onAuthSuccess: called when an in-flight authentication attempt completes successfully.
func (g *AuthGate) SetCallbacks(onPauseChanged func(paused bool), onResumeReady func(), onAuthSuccess func()) {
	g.mu.Lock()
	g.onPauseChanged = onPauseChanged
	g.onResumeReady = onResumeReady
	g.onAuthSuccess = onAuthSuccess
	g.mu.Unlock()
}

// Snapshot returns a thread-safe copy of the current AuthGate state.
func (g *AuthGate) Snapshot() AuthGateState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return AuthGateState{
		Focused:           g.focused,
		SystemAsleep:      g.systemAsleep,
		ScreenAsleep:      g.screenAsleep,
		ScreenLocked:      g.screenLocked,
		AuthInFlight:      g.authInFlight,
		AuthFailedPending: g.authFailedPending,
		AwaitingResume:    g.awaitingResume,
	}
}

// IsAsleep reports whether the computer or screen is currently asleep/locked.
func (g *AuthGate) IsAsleep() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.asleepLocked()
}

func (g *AuthGate) asleepLocked() bool {
	return g.systemAsleep || g.screenAsleep || g.screenLocked
}

// IsFocused reports whether the application currently has focus.
func (g *AuthGate) IsFocused() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.focused
}

func (g *AuthGate) shouldPauseLocked() bool {
	if g.asleepLocked() {
		return true
	}
	if g.authInFlight && g.interactive {
		return true
	}
	if g.authFailedPending && (!g.focused || g.awaitingResume) {
		return true
	}
	return false
}

// unlock ends a change: it releases mu and calls back. then is an extra callback, or nil.
func (g *AuthGate) unlock(then func()) {
	g.queueCallsLocked(then)
	g.mu.Unlock()
	g.callBack()
}

func (g *AuthGate) queueCallsLocked(then func()) {
	if paused := g.shouldPauseLocked(); paused != g.paused {
		g.paused = paused
		if cb := g.onPauseChanged; cb != nil {
			g.calls = append(g.calls, func() { cb(paused) })
		}
	}
	if then != nil {
		g.calls = append(g.calls, then)
	}
}

// callBack makes the waiting callbacks. One goroutine at a time does that, which keeps them in order.
func (g *AuthGate) callBack() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.calling {
		return
	}
	g.calling = true
	for len(g.calls) > 0 {
		call := g.calls[0]
		g.calls = g.calls[1:]
		g.mu.Unlock()
		call()
		g.mu.Lock()
	}
	g.calling = false
}

// TryBeginAuth checks whether a new authentication attempt is permitted right now.
// If permitted, it atomically marks authentication as in-flight and returns the attempt's number, which is
// never 0. Callers MUST eventually pass it to CompleteAuthSuccess, CompleteAuthFailure or AbandonAuth.
//
// Informers pause during an interactive attempt. Others must not pause them, because that cancels their
// requests, and one of those may be making the attempt.
func (g *AuthGate) TryBeginAuth(interactive bool) (attempt uint64, err error) {
	return g.tryBeginAuth(interactive, func() bool { return false })
}

// tryBeginAuth is TryBeginAuth for a caller that can be retired. One that is retired before a Reset can't
// begin an attempt after it, which would hold up the next context.
func (g *AuthGate) tryBeginAuth(interactive bool, retired func() bool) (attempt uint64, err error) {
	g.mu.Lock()
	if retired() {
		g.mu.Unlock()
		return 0, context.Canceled
	}
	if g.authInFlight {
		g.mu.Unlock()
		return 0, ErrAuthInProgress
	}
	if g.asleepLocked() {
		g.mu.Unlock()
		return 0, ErrAuthPaused
	}
	if g.authFailedPending && (!g.focused || g.awaitingResume) {
		g.mu.Unlock()
		return 0, ErrAuthPaused
	}

	g.authInFlight = true
	g.interactive = interactive
	g.attempt++
	attempt = g.attempt
	g.unlock(nil)
	return attempt, nil
}

// endAttemptLocked reports false for an attempt that is no longer the one in flight, which must not change anything.
func (g *AuthGate) endAttemptLocked(attempt uint64) bool {
	if !g.authInFlight || attempt != g.attempt {
		return false
	}
	g.authInFlight = false
	return true
}

// CompleteAuthSuccess marks the authentication attempt as finished and valid.
func (g *AuthGate) CompleteAuthSuccess(attempt uint64) {
	g.mu.Lock()
	var then func()
	if g.endAttemptLocked(attempt) {
		g.authFailedPending = false
		g.awaitingResume = false
		then = g.onAuthSuccess
	}
	g.unlock(then)
}

// CompleteAuthFailure records that the authentication attempt failed, timed out,
// or was rejected (401) without completing. Subsequent attempts are blocked until
// the system is awake and the application regains focus (or the user explicitly retries).
func (g *AuthGate) CompleteAuthFailure(attempt uint64) {
	g.mu.Lock()
	if g.endAttemptLocked(attempt) {
		g.authFailedPending = true
		g.awaitingResume = true
	}
	g.unlock(nil)
}

// AbandonAuth ends an attempt that says nothing about whether authentication works, such as one whose
// request was cancelled. The next one may start right away.
func (g *AuthGate) AbandonAuth(attempt uint64) {
	g.mu.Lock()
	g.endAttemptLocked(attempt)
	g.unlock(nil)
}

// RecordUnauthorized blocks new attempts like CompleteAuthFailure, after the server rejected (401) the
// credentials that attempt obtained. It does nothing if they are outdated: a newer attempt was started
// since, or the context was switched.
func (g *AuthGate) RecordUnauthorized(attempt uint64) {
	g.mu.Lock()
	if !g.authInFlight && attempt == g.attempt {
		g.authFailedPending = true
		g.awaitingResume = true
	}
	g.unlock(nil)
}

// SetFocused updates whether the application has OS focus.
// When regaining focus while awake after an unfinished auth attempt, it clears the
// pause gate so a single fresh attempt can occur.
func (g *AuthGate) SetFocused(focused bool) {
	g.mu.Lock()
	if g.focused == focused {
		g.mu.Unlock()
		return
	}
	g.focused = focused

	var then func()
	if focused && !g.asleepLocked() && !g.authInFlight && g.authFailedPending && g.awaitingResume {
		g.awaitingResume = false
		then = g.onResumeReady
	}
	g.unlock(then)
}

// SetSystemAsleep updates whether the host OS is suspended/sleeping.
func (g *AuthGate) SetSystemAsleep(asleep bool) {
	g.setSleepFlag(&g.systemAsleep, asleep)
}

// SetScreenAsleep updates whether the host display is asleep.
// Tracked separately from system sleep so macOS Dark Wake / Power Nap does not
// accidentally unpause polling while the screen remains asleep or locked.
func (g *AuthGate) SetScreenAsleep(asleep bool) {
	g.setSleepFlag(&g.screenAsleep, asleep)
}

// SetScreenLocked updates whether the screen is locked. Tracked separately from display sleep,
// because the display wakes before the user unlocks it.
func (g *AuthGate) SetScreenLocked(locked bool) {
	g.setSleepFlag(&g.screenLocked, locked)
}

func (g *AuthGate) setSleepFlag(flag *bool, asleep bool) {
	g.mu.Lock()
	if *flag == asleep {
		g.mu.Unlock()
		return
	}
	*flag = asleep

	var then func()
	if !g.asleepLocked() && g.focused && !g.authInFlight {
		if g.authFailedPending && g.awaitingResume {
			g.awaitingResume = false
			then = g.onResumeReady
		} else if g.paused {
			// System woke while focused after being paused for sleep.
			then = g.onResumeReady
		}
	}
	g.unlock(then)
}

// AllowManualRetry clears the awaitingResume latch when the app is awake and focused,
// allowing an explicit user-triggered refresh to attempt authentication again.
// If an authentication call is still in-flight, it remains blocked.
func (g *AuthGate) AllowManualRetry() bool {
	g.mu.Lock()
	if g.authInFlight || g.asleepLocked() || !g.focused {
		g.mu.Unlock()
		return false
	}
	g.awaitingResume = false
	g.unlock(nil)
	return true
}

// Reset clears per-context authentication state (e.g. when switching Kubernetes contexts)
// while preserving the current OS focus and sleep state. The caller must call callBack after releasing
// its own locks, which the callbacks may need.
func (g *AuthGate) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.attempt++
	g.authInFlight = false
	g.authFailedPending = false
	g.awaitingResume = false
	g.queueCallsLocked(nil)
}

// authGateRoundTripper wraps an http.RoundTripper to prevent requests from running
// while the computer is asleep and (for non-exec external AuthProviders) to serialize
// and gate authentication attempts through AuthGate.
type authGateRoundTripper struct {
	base              http.RoundTripper
	gate              *AuthGate
	guardAuthProvider bool

	attempt *atomic.Uint64 // the one that authenticated, 0 if none did
	retired *atomic.Bool   // the context was switched, so it may not log in any more
}

// authGateWrapper returns a wrapper for the transports of one context. They share the login: shells, file
// copies and port forwards each have a transport of their own.
func authGateWrapper(gate *AuthGate, guardAuthProvider bool, retired *atomic.Bool) transport.WrapperFunc {
	attempt := &atomic.Uint64{}
	return func(base http.RoundTripper) http.RoundTripper {
		if gate == nil {
			return base
		}
		return &authGateRoundTripper{base: base, gate: gate, guardAuthProvider: guardAuthProvider, attempt: attempt, retired: retired}
	}
}

func (rt *authGateRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if rt.gate.IsAsleep() {
		return nil, ErrAuthPaused
	}

	if !rt.guardAuthProvider {
		return rt.base.RoundTrip(req)
	}

	attempt := rt.attempt.Load()
	if attempt == 0 {
		return rt.authenticate(req)
	}
	resp, err := rt.base.RoundTrip(req)
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		rt.attempt.CompareAndSwap(attempt, 0)
		rt.gate.RecordUnauthorized(attempt)
	}
	return resp, err
}

// authenticate sends a request as an authentication attempt.
func (rt *authGateRoundTripper) authenticate(req *http.Request) (*http.Response, error) {
	attempt, err := rt.gate.tryBeginAuth(false, rt.retired.Load)
	if err != nil {
		return nil, err
	}
	// The provider adds the credentials before the request goes to the API server, and gets them without this context
	hasCredentials := false
	ctx := httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{GetConn: func(string) { hasCredentials = true }})
	resp, err := rt.base.RoundTrip(req.WithContext(ctx))
	var netErr net.Error
	switch {
	case err != nil && (hasCredentials || ctx.Err() != nil || errors.As(err, &netErr)):
		rt.gate.AbandonAuth(attempt)
	case err != nil || resp.StatusCode == http.StatusUnauthorized:
		rt.gate.CompleteAuthFailure(attempt)
	default:
		rt.attempt.Store(attempt)
		rt.gate.CompleteAuthSuccess(attempt)
	}
	return resp, err
}
