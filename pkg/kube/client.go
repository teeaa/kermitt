package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"k8s.io/apimachinery/pkg/version"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/pkg/apis/clientauthentication"
	_ "k8s.io/client-go/plugin/pkg/client/auth"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/client-go/transport"
	metricsv1beta1 "k8s.io/metrics/pkg/client/clientset/versioned"
)

// ClientManager manages Kubernetes configuration discovery, active context switching,
// and thread-safe access to the client-go Clientset and REST config.
type ClientManager struct {
	mu                 sync.RWMutex
	loadingRules       *clientcmd.ClientConfigLoadingRules
	clientConfig       clientcmd.ClientConfig
	restConfig         *rest.Config
	clientset          *kubernetes.Clientset
	streamingClientset *kubernetes.Clientset
	metricsClientset   *metricsv1beta1.Clientset
	rawConfig          clientcmdapi.Config
	currentContext     string
	activeNamespace    string

	lifecycleCtx    context.Context
	lifecycleCancel context.CancelFunc
	authGate        *AuthGate
	execAuth        *GuardedExecAuthenticator
	retired         *atomic.Bool // tells the clients of the active context when it no longer is
}

// NewClientManager initializes a new ClientManager, discovering kubeconfig files from
// KUBECONFIG env or ~/.kube/config and loading the active context. Without a kubeconfig that can be read, it has
// no contexts until there is one.
func NewClientManager() *ClientManager {
	loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
	configOverrides := &clientcmd.ConfigOverrides{}
	clientConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, configOverrides)
	lifecycleCtx, lifecycleCancel := context.WithCancel(context.Background())

	cm := &ClientManager{
		loadingRules:    loadingRules,
		clientConfig:    clientConfig,
		lifecycleCtx:    lifecycleCtx,
		lifecycleCancel: lifecycleCancel,
		authGate:        NewAuthGate(),
	}

	// Discover and load kubeconfig
	rawConfig, err := loadingRules.Load()
	if err != nil {
		slog.Warn("Failed to load kubeconfig via loading rules", "error", err)
	} else if rawConfig != nil {
		cm.rawConfig = *rawConfig
		cm.currentContext = rawConfig.CurrentContext
	}

	contextNames := make([]string, 0, len(cm.rawConfig.Contexts))
	for name := range cm.rawConfig.Contexts {
		contextNames = append(contextNames, name)
	}

	slog.Debug("Discovered kubeconfig",
		"precedence", loadingRules.GetLoadingPrecedence(),
		"defaultContext", cm.currentContext,
		"discoveredContexts", contextNames,
	)

	// Attempt to build clientset for the active context if one exists
	if cm.currentContext != "" {
		if err := cm.buildClientsetLocked(cm.rawConfig, cm.currentContext); err != nil {
			slog.Warn("Failed to initialize clientset for default context", "context", cm.currentContext, "error", err)
		} else {
			slog.Info("Initialized Kubernetes client for context", "context", cm.currentContext)
		}
	} else {
		slog.Warn("No active context set in discovered kubeconfig")
	}

	return cm
}

// unlock releases mu after buildClientsetLocked and makes the auth gate's callbacks, which may use cm.
func (cm *ClientManager) unlock() {
	cm.mu.Unlock()
	if cm.authGate != nil {
		cm.authGate.callBack()
	}
}

// buildClientsetLocked rebuilds the REST config and Clientset for a specified context of rawConfig.
// Caller must hold cm.mu write lock and release it with unlock.
func (cm *ClientManager) buildClientsetLocked(rawConfig clientcmdapi.Config, contextName string) error {
	clientConfig := clientcmd.NewNonInteractiveClientConfig(rawConfig, contextName, &clientcmd.ConfigOverrides{}, cm.loadingRules)

	restConfig, err := clientConfig.ClientConfig()
	if err != nil {
		return fmt.Errorf("failed to build rest.Config for context %q: %w", contextName, err)
	}

	// Apply a sensible timeout to prevent hanging UI on unreachable networks
	restConfig.Timeout = 10 * time.Second

	retired := &atomic.Bool{}
	effectiveConfig, clientset, streamingClientset, metricsClientset, execAuth, err := cm.buildClientsetsForConfig(restConfig, retired)
	if err != nil {
		return err
	}

	// Retire the previous context's logins and reset per-context auth state. This comes
	// after the new clients exist, so a failed switch leaves the previous context working, but before they
	// can be used, so it can't undo a login that they started.
	if cm.execAuth != nil {
		cm.execAuth.Close()
	}
	if cm.retired != nil {
		cm.retired.Store(true)
	}
	if cm.authGate != nil {
		cm.authGate.Reset()
	}

	cm.clientConfig = clientConfig
	cm.restConfig = effectiveConfig
	cm.clientset = clientset
	cm.streamingClientset = streamingClientset
	cm.metricsClientset = metricsClientset
	cm.execAuth = execAuth
	cm.retired = retired

	cm.currentContext = contextName
	return nil
}

// buildClientsetsForConfig wraps Kubernetes transports with AuthGate / GuardedExecAuthenticator
// so that interactive credential plugins (e.g. AWS SSO / EKS) never open duplicate browser tabs
// or retry while the system is asleep or unfocused.
func (cm *ClientManager) buildClientsetsForConfig(restConfig *rest.Config, retired *atomic.Bool) (
	*rest.Config,
	*kubernetes.Clientset,
	*kubernetes.Clientset,
	*metricsv1beta1.Clientset,
	*GuardedExecAuthenticator,
	error,
) {
	var (
		effectiveConfig *rest.Config
		execAuth        *GuardedExecAuthenticator
		rt              http.RoundTripper
	)

	usesExecAuth := restConfig.ExecProvider != nil &&
		restConfig.BearerToken == "" &&
		restConfig.Username == "" &&
		len(restConfig.CertData) == 0 &&
		restConfig.CertFile == ""

	if usesExecAuth {
		var cluster *clientauthentication.Cluster
		if restConfig.ExecProvider.ProvideClusterInfo {
			var err error
			cluster, err = rest.ConfigToExecCluster(restConfig)
			if err != nil {
				return nil, nil, nil, nil, nil, fmt.Errorf("failed to build exec cluster info: %w", err)
			}
		}

		var err error
		execAuth, err = NewGuardedExecAuthenticator(cm.lifecycleCtx, restConfig.ExecProvider, cluster, cm.authGate)
		if err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("failed to instantiate guarded exec authenticator: %w", err)
		}

		effectiveConfig = rest.CopyConfig(restConfig)
		effectiveConfig.ExecProvider = nil
		effectiveConfig.Wrap(execAuth.WrapTransport)

		tcfg, err := effectiveConfig.TransportConfig()
		if err != nil {
			execAuth.Close()
			return nil, nil, nil, nil, nil, fmt.Errorf("failed to build transport config: %w", err)
		}
		if !tcfg.HasCertCallback() {
			tcfg.TLS.GetCertHolder = &transport.GetCertHolder{GetCert: execAuth.GetClientCert}
			tcfg.DialHolder = execAuth.dial()
		}
		rt, err = transport.New(tcfg)
		if err != nil {
			execAuth.Close()
			return nil, nil, nil, nil, nil, fmt.Errorf("failed to build HTTP transport: %w", err)
		}
	} else {
		effectiveConfig = rest.CopyConfig(restConfig)
		hasProvider := effectiveConfig.AuthProvider != nil
		if hasProvider {
			// Wrapped here instead of by client-go, which would put it around the gate
			provider, err := rest.GetAuthProvider(effectiveConfig.Host, effectiveConfig.AuthProvider, effectiveConfig.AuthConfigPersister)
			if err != nil {
				return nil, nil, nil, nil, nil, fmt.Errorf("failed to instantiate auth provider: %w", err)
			}
			effectiveConfig.AuthProvider = nil
			effectiveConfig.Wrap(provider.WrapTransport)
		}
		effectiveConfig.Wrap(authGateWrapper(cm.authGate, hasProvider, retired))
		var err error
		rt, err = rest.TransportFor(effectiveConfig)
		if err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("failed to build HTTP transport: %w", err)
		}
	}

	httpClient := &http.Client{
		Transport: rt,
		Timeout:   effectiveConfig.Timeout,
	}
	clientset, err := kubernetes.NewForConfigAndClient(effectiveConfig, httpClient)
	if err != nil {
		if execAuth != nil {
			execAuth.Close()
		}
		return nil, nil, nil, nil, nil, fmt.Errorf("failed to instantiate kubernetes.Clientset: %w", err)
	}

	// Disable HTTP client timeout for streaming operations (logs, port-forward)
	streamConfig := rest.CopyConfig(effectiveConfig)
	streamConfig.Timeout = 0
	streamHTTPClient := &http.Client{
		Transport: rt,
		Timeout:   0,
	}
	streamingClientset, err := kubernetes.NewForConfigAndClient(streamConfig, streamHTTPClient)
	if err != nil {
		if execAuth != nil {
			execAuth.Close()
		}
		return nil, nil, nil, nil, nil, fmt.Errorf("failed to instantiate streaming kubernetes.Clientset: %w", err)
	}

	// Initialize metrics clientset if supported by cluster
	metricsClientset, err := metricsv1beta1.NewForConfigAndClient(effectiveConfig, httpClient)
	if err != nil {
		slog.Warn("[METRICS] Failed to instantiate metrics clientset", "error", err)
	}

	return effectiveConfig, clientset, streamingClientset, metricsClientset, execAuth, nil
}

// AuthGate returns the ClientManager's authentication lifecycle gate.
func (cm *ClientManager) AuthGate() *AuthGate {
	return cm.authGate
}

// SetAppFocused notifies the auth gate whether the desktop application currently has focus.
func (cm *ClientManager) SetAppFocused(focused bool) {
	if cm.authGate != nil {
		cm.authGate.SetFocused(focused)
	}
}

// SetSystemAsleep notifies the auth gate whether the computer is entering or waking from sleep.
func (cm *ClientManager) SetSystemAsleep(asleep bool) {
	if cm.authGate != nil {
		cm.authGate.SetSystemAsleep(asleep)
	}
}

// SetScreenAsleep notifies the auth gate whether the display is asleep.
func (cm *ClientManager) SetScreenAsleep(asleep bool) {
	if cm.authGate != nil {
		cm.authGate.SetScreenAsleep(asleep)
	}
}

// SetScreenLocked notifies the auth gate whether the screen is locked.
func (cm *ClientManager) SetScreenLocked(locked bool) {
	if cm.authGate != nil {
		cm.authGate.SetScreenLocked(locked)
	}
}

// AllowAuthRetry allows an explicit user-triggered refresh to retry authentication when focused and awake.
func (cm *ClientManager) AllowAuthRetry() bool {
	if cm.authGate == nil {
		return false
	}
	return cm.authGate.AllowManualRetry()
}

// Close terminates any in-flight exec authentication child processes and releases resources.
func (cm *ClientManager) Close() {
	cm.mu.Lock()
	execAuth := cm.execAuth
	cm.execAuth = nil
	cancel := cm.lifecycleCancel
	cm.mu.Unlock()

	if execAuth != nil {
		execAuth.Close()
	}
	if cancel != nil {
		cancel()
	}
}

// ErrContextChanged is returned when an operation targets a context that is not the active one.
var ErrContextChanged = errors.New("active context changed")

// SwitchContext updates the active Kubernetes context, rebuilds the Clientset,
// and resets cached clients in a thread-safe manner.
func (cm *ClientManager) SwitchContext(contextName string) error {
	// Reload raw config to pick up any external changes to kubeconfig. Not under mu, as it reads files
	rawConfig, err := cm.loadingRules.Load()
	if err != nil {
		slog.Error("Failed to reload kubeconfig during context switch", "error", err)
		return fmt.Errorf("failed to reload kubeconfig: %w", err)
	}
	if rawConfig == nil {
		slog.Error("Loaded kubeconfig is nil during context switch")
		return fmt.Errorf("loaded kubeconfig is nil")
	}

	cm.mu.Lock()
	defer cm.unlock()

	oldContext := cm.currentContext
	slog.Debug("Switching context", "from", oldContext, "to", contextName)
	cm.rawConfig = *rawConfig

	if _, exists := cm.rawConfig.Contexts[contextName]; !exists {
		slog.Error("Target context not found in kubeconfig", "context", contextName)
		return fmt.Errorf("context %q not found in kubeconfig", contextName)
	}

	if err := cm.buildClientsetLocked(cm.rawConfig, contextName); err != nil {
		slog.Error("Failed to build clientset for context", "context", contextName, "error", err)
		return fmt.Errorf("failed to switch context to %q: %w", contextName, err)
	}

	cm.activeNamespace = ""
	slog.Info("Active context successfully switched", "from", oldContext, "to", contextName)
	return nil
}

// buildMissingClientset builds the clientsets of the active context if that failed before.
func (cm *ClientManager) buildMissingClientset() error {
	rawConfig, err := cm.loadingRules.Load() // not under mu, as it reads files
	if err != nil {
		return fmt.Errorf("failed to load kubeconfig: %w", err)
	}
	cm.mu.Lock()
	defer cm.unlock()
	if cm.clientset != nil {
		return nil
	}
	return cm.buildClientsetLocked(*rawConfig, cm.currentContext)
}

// GetClientset returns the active kubernetes.Clientset in a thread-safe manner.
func (cm *ClientManager) GetClientset() (*kubernetes.Clientset, error) {
	cm.mu.RLock()
	cs := cm.clientset
	ctxName := cm.currentContext
	cm.mu.RUnlock()

	if cs != nil {
		return cs, nil
	}

	if ctxName == "" {
		return nil, fmt.Errorf("no active Kubernetes context configured")
	}

	if err := cm.buildMissingClientset(); err != nil {
		return nil, err
	}
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.clientset, nil
}

// GetClientsetForContext returns the active Clientset, or ErrContextChanged when contextName is no
// longer the active context. Mutations use it so they cannot reach a cluster the user has left or
// not yet seen.
func (cm *ClientManager) GetClientsetForContext(contextName string) (*kubernetes.Clientset, error) {
	clientset, _, err := cm.clientsetsForContext(contextName)
	return clientset, err
}

// GetStreamingClientsetForContext is GetClientsetForContext for long-lived connections.
func (cm *ClientManager) GetStreamingClientsetForContext(contextName string) (*kubernetes.Clientset, error) {
	_, streaming, err := cm.clientsetsForContext(contextName)
	return streaming, err
}

func (cm *ClientManager) clientsetsForContext(contextName string) (clientset, streaming *kubernetes.Clientset, err error) {
	if _, err := cm.GetClientset(); err != nil {
		return nil, nil, err
	}
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	if cm.currentContext != contextName {
		return nil, nil, fmt.Errorf("%w: expected %q, active is %q", ErrContextChanged, contextName, cm.currentContext)
	}
	return cm.clientset, cm.streamingClientset, nil
}

// GetStreamingClientset returns a kubernetes.Clientset configured with Timeout: 0,
// specifically intended for long-lived streaming operations (such as container logs)
// where client-go should not forcibly terminate connections after 10 seconds.
func (cm *ClientManager) GetStreamingClientset() (*kubernetes.Clientset, error) {
	cm.mu.RLock()
	cs := cm.streamingClientset
	ctxName := cm.currentContext
	cm.mu.RUnlock()

	if cs != nil {
		return cs, nil
	}

	if ctxName == "" {
		return nil, fmt.Errorf("no active Kubernetes context configured")
	}

	if err := cm.buildMissingClientset(); err != nil {
		return nil, err
	}
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.streamingClientset, nil
}

// GetRestConfig returns a rest.Config for connections that don't go through the clientsets: shells and
// file copy. Those build their own TLS setup from it, so a client certificate that the login plugin
// issued must be in the config itself. This can wait for the login, for as long as ctx allows.
// It returns ErrContextChanged when contextName is no longer the active context.
func (cm *ClientManager) GetRestConfig(ctx context.Context, contextName string) (*rest.Config, error) {
	cm.mu.RLock()
	config, execAuth, active := cm.restConfig, cm.execAuth, cm.currentContext
	cm.mu.RUnlock()
	if active != contextName {
		return nil, fmt.Errorf("%w: expected %q, active is %q", ErrContextChanged, contextName, active)
	}
	if config == nil {
		return nil, fmt.Errorf("no active rest.Config available")
	}
	if execAuth == nil {
		return config, nil
	}
	creds, err := execAuth.getCredentials(ctx)
	if err != nil {
		return nil, fmt.Errorf("getting credentials: %w", err)
	}
	if creds.cert == nil {
		return config, nil
	}
	config = rest.CopyConfig(config)
	config.CertData, config.KeyData = creds.certPEM, creds.keyPEM
	return config, nil
}

// GetCurrentContext returns the name of the currently active context.
func (cm *ClientManager) GetCurrentContext() string {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.currentContext
}

// GetCurrentNamespace returns the namespace defined for the active context,
// or "default" if omitted or unavailable.
func (cm *ClientManager) GetCurrentNamespace() string {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	if cm.clientConfig == nil {
		return "default"
	}
	ns, _, err := cm.clientConfig.Namespace()
	if err != nil || ns == "" {
		return "default"
	}
	return ns
}

// SetActiveNamespace updates the session-active namespace.
func (cm *ClientManager) SetActiveNamespace(namespace string) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.activeNamespace = namespace
}

// GetActiveNamespace returns the session-active namespace if set,
// otherwise falling back to the active context's configured namespace.
func (cm *ClientManager) GetActiveNamespace() string {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	if cm.activeNamespace != "" {
		return cm.activeNamespace
	}
	if cm.clientConfig == nil {
		return "default"
	}
	ns, _, err := cm.clientConfig.Namespace()
	if err != nil || ns == "" {
		return "default"
	}
	return ns
}

// GetRawConfig returns a fresh copy of the raw parsed kubeconfig.
func (cm *ClientManager) GetRawConfig() (clientcmdapi.Config, error) {
	rawConfig, err := cm.loadingRules.Load() // not under mu, as it reads files

	cm.mu.Lock()
	defer cm.mu.Unlock()
	if err != nil {
		return *cm.rawConfig.DeepCopy(), err
	}
	if rawConfig != nil {
		cm.rawConfig = *rawConfig
	}
	return *cm.rawConfig.DeepCopy(), nil
}

// KubeconfigPaths returns the files that the contexts are read from, whether they exist or not.
func (cm *ClientManager) KubeconfigPaths() []string {
	// An empty one, as from KUBECONFIG=$KUBECONFIG:path, is not read
	return slices.DeleteFunc(cm.loadingRules.GetLoadingPrecedence(), func(path string) bool { return path == "" })
}

// GetMetricsClientset returns the cached metrics.k8s.io Clientset if available.
func (cm *ClientManager) GetMetricsClientset() (*metricsv1beta1.Clientset, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	if cm.metricsClientset == nil {
		return nil, fmt.Errorf("metrics clientset is not initialized")
	}
	return cm.metricsClientset, nil
}

// authIdentityLocked returns who the kubeconfig says the user of the active context is, or "".
func (cm *ClientManager) authIdentityLocked() string {
	ctxObj := cm.rawConfig.Contexts[cm.currentContext]
	if ctxObj == nil {
		return ""
	}
	authInfo := cm.rawConfig.AuthInfos[ctxObj.AuthInfo]
	if authInfo == nil {
		return ctxObj.AuthInfo
	}
	if authInfo.Username != "" {
		return authInfo.Username
	}
	if authInfo.Exec != nil {
		// Search for IAM role or identity in exec args/env
		for _, arg := range authInfo.Exec.Args {
			if len(arg) > 8 && (arg[:4] == "arn:" || arg[:3] == "k8s") {
				return arg
			}
		}
		if len(authInfo.Exec.Args) > 0 && authInfo.Exec.Command != "" {
			return authInfo.Exec.Command
		}
	}
	return ctxObj.AuthInfo
}

// GetHealthDetails queries the Kubernetes API server for the active context,
// measuring round-trip latency, reading server version, endpoint URL, and active auth identity.
func (cm *ClientManager) GetHealthDetails(ctx context.Context) (endpoint string, serverVersion string, latencyMs int64, authIdentity string, err error) {
	cm.mu.RLock()
	clientset := cm.clientset
	restConfig := cm.restConfig
	authIdentity = cm.authIdentityLocked()
	cm.mu.RUnlock()

	if clientset == nil || restConfig == nil {
		return "", "", 0, "", fmt.Errorf("no active cluster connection")
	}

	endpoint = restConfig.Host

	if authIdentity == "" {
		authIdentity = restConfig.Username
	}
	if authIdentity == "" {
		authIdentity = "default"
	}

	// Ping cluster and measure round-trip latency via context-aware discovery request
	start := time.Now()
	timeoutCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	rawBody, reqErr := clientset.Discovery().RESTClient().Get().AbsPath("/version").Do(timeoutCtx).Raw()
	latencyMs = time.Since(start).Milliseconds()
	if reqErr != nil {
		return endpoint, "", latencyMs, authIdentity, reqErr
	}

	var verInfo version.Info
	if unmarshalErr := json.Unmarshal(rawBody, &verInfo); unmarshalErr != nil {
		return endpoint, "", latencyMs, authIdentity, unmarshalErr
	}
	return endpoint, verInfo.GitVersion, latencyMs, authIdentity, nil
}
