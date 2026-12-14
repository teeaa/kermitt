package kube

import (
	"errors"
	"net/http"
	"sync"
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
	AuthInFlight      bool
	AuthFailedPending bool
	AwaitingResume    bool
}

// IsAsleep reports whether either the system or the display/screen is asleep or locked.
func (s AuthGateState) IsAsleep() bool {
	return s.SystemAsleep || s.ScreenAsleep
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
	authInFlight      bool
	authFailedPending bool
	awaitingResume    bool

	onPauseChanged func(paused bool)
	onResumeReady  func()
	onAuthSuccess  func()
}

// NewAuthGate creates an AuthGate initialized to awake and focused.
func NewAuthGate() *AuthGate {
	return &AuthGate{
		focused: true,
	}
}

// SetCallbacks registers lifecycle callbacks invoked outside the internal mutex.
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
		AuthInFlight:      g.authInFlight,
		AuthFailedPending: g.authFailedPending,
		AwaitingResume:    g.awaitingResume,
	}
}

// IsAsleep reports whether the computer or screen is currently asleep/locked.
func (g *AuthGate) IsAsleep() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.systemAsleep || g.screenAsleep
}

// IsFocused reports whether the application currently has focus.
func (g *AuthGate) IsFocused() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.focused
}

// ShouldPausePolling reports whether background polling (such as InformerManager)
// should currently be paused to avoid triggering redundant auth attempts.
func (g *AuthGate) ShouldPausePolling() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.shouldPauseLocked()
}

func (g *AuthGate) shouldPauseLocked() bool {
	if g.systemAsleep || g.screenAsleep {
		return true
	}
	if g.authInFlight {
		return true
	}
	if g.authFailedPending && (!g.focused || g.awaitingResume) {
		return true
	}
	return false
}

// TryBeginAuth checks whether a new authentication attempt is permitted right now.
// If permitted, it atomically marks authentication as in-flight and returns nil.
// Callers receiving nil MUST eventually call CompleteAuthSuccess or CompleteAuthFailure.
func (g *AuthGate) TryBeginAuth() error {
	g.mu.Lock()
	if g.authInFlight {
		g.mu.Unlock()
		return ErrAuthInProgress
	}
	if g.systemAsleep || g.screenAsleep {
		g.mu.Unlock()
		return ErrAuthPaused
	}
	if g.authFailedPending && (!g.focused || g.awaitingResume) {
		g.mu.Unlock()
		return ErrAuthPaused
	}

	prevPaused := g.shouldPauseLocked()
	g.authInFlight = true
	newPaused := g.shouldPauseLocked()
	cb := g.onPauseChanged
	g.mu.Unlock()

	if cb != nil && prevPaused != newPaused {
		cb(newPaused)
	}
	return nil
}

// CompleteAuthSuccess marks the active authentication attempt as finished and valid.
func (g *AuthGate) CompleteAuthSuccess() {
	g.mu.Lock()
	wasInFlight := g.authInFlight
	wasPending := g.authFailedPending
	prevPaused := g.shouldPauseLocked()

	g.authInFlight = false
	g.authFailedPending = false
	g.awaitingResume = false

	newPaused := g.shouldPauseLocked()
	pauseCb := g.onPauseChanged
	successCb := g.onAuthSuccess
	g.mu.Unlock()

	if pauseCb != nil && prevPaused != newPaused {
		pauseCb(newPaused)
	}
	if successCb != nil && (wasInFlight || wasPending) {
		successCb()
	}
}

// CompleteAuthFailure records that an authentication attempt failed, timed out,
// or was rejected (401) without completing. Subsequent attempts are blocked until
// the system is awake and the application regains focus (or the user explicitly retries).
func (g *AuthGate) CompleteAuthFailure() {
	g.mu.Lock()
	prevPaused := g.shouldPauseLocked()

	g.authInFlight = false
	g.authFailedPending = true
	g.awaitingResume = true

	newPaused := g.shouldPauseLocked()
	pauseCb := g.onPauseChanged
	g.mu.Unlock()

	if pauseCb != nil && prevPaused != newPaused {
		pauseCb(newPaused)
	}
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
	prevPaused := g.shouldPauseLocked()
	g.focused = focused

	shouldNotifyResume := false
	if focused && !g.systemAsleep && !g.screenAsleep && !g.authInFlight && g.authFailedPending && g.awaitingResume {
		g.awaitingResume = false
		shouldNotifyResume = true
	}

	newPaused := g.shouldPauseLocked()
	pauseCb := g.onPauseChanged
	resumeCb := g.onResumeReady
	g.mu.Unlock()

	if pauseCb != nil && prevPaused != newPaused {
		pauseCb(newPaused)
	}
	if shouldNotifyResume && resumeCb != nil {
		resumeCb()
	}
}

// SetSystemAsleep updates whether the host OS is suspended/sleeping.
func (g *AuthGate) SetSystemAsleep(asleep bool) {
	g.setSleepFlag(&g.systemAsleep, asleep)
}

// SetScreenAsleep updates whether the host display/screen is asleep or locked.
// Tracked separately from system sleep so macOS Dark Wake / Power Nap does not
// accidentally unpause polling while the screen remains asleep or locked.
func (g *AuthGate) SetScreenAsleep(asleep bool) {
	g.setSleepFlag(&g.screenAsleep, asleep)
}

func (g *AuthGate) setSleepFlag(flag *bool, asleep bool) {
	g.mu.Lock()
	if *flag == asleep {
		g.mu.Unlock()
		return
	}
	prevPaused := g.shouldPauseLocked()
	*flag = asleep

	effectiveAsleep := g.systemAsleep || g.screenAsleep
	shouldNotifyResume := false
	if !effectiveAsleep && g.focused && !g.authInFlight {
		if g.authFailedPending && g.awaitingResume {
			g.awaitingResume = false
			shouldNotifyResume = true
		} else if prevPaused {
			// System woke while focused after being paused for sleep.
			shouldNotifyResume = true
		}
	}

	newPaused := g.shouldPauseLocked()
	pauseCb := g.onPauseChanged
	resumeCb := g.onResumeReady
	g.mu.Unlock()

	if pauseCb != nil && prevPaused != newPaused {
		pauseCb(newPaused)
	}
	if shouldNotifyResume && resumeCb != nil {
		resumeCb()
	}
}

// AllowManualRetry clears the awaitingResume latch when the app is awake and focused,
// allowing an explicit user-triggered refresh to attempt authentication again.
// If an authentication call is still in-flight, it remains blocked.
func (g *AuthGate) AllowManualRetry() bool {
	g.mu.Lock()
	if g.authInFlight || g.systemAsleep || g.screenAsleep || !g.focused {
		g.mu.Unlock()
		return false
	}
	prevPaused := g.shouldPauseLocked()
	g.awaitingResume = false
	newPaused := g.shouldPauseLocked()
	pauseCb := g.onPauseChanged
	g.mu.Unlock()

	if pauseCb != nil && prevPaused != newPaused {
		pauseCb(newPaused)
	}
	return true
}

// Reset clears per-context authentication state (e.g. when switching Kubernetes contexts)
// while preserving the current OS focus and sleep state.
func (g *AuthGate) Reset() {
	g.mu.Lock()
	prevPaused := g.shouldPauseLocked()
	g.authInFlight = false
	g.authFailedPending = false
	g.awaitingResume = false
	newPaused := g.shouldPauseLocked()
	pauseCb := g.onPauseChanged
	g.mu.Unlock()

	if pauseCb != nil && prevPaused != newPaused {
		pauseCb(newPaused)
	}
}

// IsAuthBlockedError reports whether err is ErrAuthInProgress or ErrAuthPaused.
func IsAuthBlockedError(err error) bool {
	return errors.Is(err, ErrAuthInProgress) || errors.Is(err, ErrAuthPaused)
}

// authGateRoundTripper wraps an http.RoundTripper to prevent requests from running
// while the computer is asleep and (for non-exec external AuthProviders) to serialize
// and gate authentication attempts through AuthGate.
type authGateRoundTripper struct {
	base              http.RoundTripper
	gate              *AuthGate
	guardAuthProvider bool

	mu            sync.RWMutex
	authenticated bool
}

func newAuthGateRoundTripper(base http.RoundTripper, gate *AuthGate, guardAuthProvider bool) http.RoundTripper {
	if gate == nil {
		return base
	}
	return &authGateRoundTripper{
		base:              base,
		gate:              gate,
		guardAuthProvider: guardAuthProvider,
	}
}

func (rt *authGateRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if rt.gate.IsAsleep() {
		return nil, ErrAuthPaused
	}

	if !rt.guardAuthProvider {
		return rt.base.RoundTrip(req)
	}

	rt.mu.RLock()
	authed := rt.authenticated
	rt.mu.RUnlock()

	if !authed {
		if err := rt.gate.TryBeginAuth(); err != nil {
			return nil, err
		}
		resp, err := rt.base.RoundTrip(req)
		if err != nil {
			rt.gate.CompleteAuthFailure()
			return nil, err
		}
		if resp.StatusCode == http.StatusUnauthorized {
			rt.gate.CompleteAuthFailure()
			return resp, nil
		}
		rt.mu.Lock()
		rt.authenticated = true
		rt.mu.Unlock()
		rt.gate.CompleteAuthSuccess()
		return resp, nil
	}

	resp, err := rt.base.RoundTrip(req)
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		rt.mu.Lock()
		rt.authenticated = false
		rt.mu.Unlock()
		rt.gate.CompleteAuthFailure()
	}
	return resp, err
}
