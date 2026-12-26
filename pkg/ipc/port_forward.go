package ipc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
)

// portForwards are the open port forwards. The interface is told of changes while mu is held, which keeps
// the events in order.
type portForwards struct {
	mu     sync.Mutex
	count  int
	active []PortForward
	cancel map[string]context.CancelFunc
}

// StartPortForward makes a port of a pod or service available on 127.0.0.1. For a service, it is that of
// one of its ready pods.
func (b *KubeBridge) StartPortForward(req PortForwardRequest) (*PortForward, error) {
	slog.Info("StartPortForward called", "context", req.ContextName, "kind", req.Kind, "namespace", req.Namespace, "name", req.Name, "port", req.Port, "localPort", req.LocalPort)
	if req.Port < 1 || req.Port > 65535 || req.LocalPort < 0 || req.LocalPort > 65535 {
		return nil, NewAppError(ErrCodeInvalidRequest, "A port is a number from 1 to 65535.", "", false)
	}
	clientset, config, err := b.execClientFor(req.ContextName)
	if err != nil {
		return nil, err
	}

	pod, podPort := req.Name, req.Port
	if req.Kind == "Service" {
		ctx, cancel := context.WithTimeout(b.getContext(), 10*time.Second)
		pod, podPort, err = kube.ServicePod(ctx, clientset, req.Namespace, req.Name, req.Port)
		cancel()
		if err != nil {
			return nil, forwardError(err, req)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	localPort, done, err := kube.ForwardPort(ctx, clientset, config, req.Namespace, pod, req.LocalPort, podPort)
	if err != nil {
		cancel()
		return nil, forwardError(err, req)
	}

	b.forwards.mu.Lock()
	defer b.forwards.mu.Unlock()
	// A switch while this was connecting has not stopped it, as it was not in the list yet
	if _, err := b.clientManager.GetStreamingClientsetForContext(req.ContextName); err != nil {
		cancel()
		return nil, clientError(err)
	}
	b.forwards.count++
	forward := PortForward{
		ID: fmt.Sprintf("forward-%d", b.forwards.count), Namespace: req.Namespace, Kind: req.Kind, Name: req.Name, Port: req.Port, LocalPort: localPort,
	}
	if b.forwards.cancel == nil {
		b.forwards.cancel = map[string]context.CancelFunc{}
	}
	b.forwards.active = append(b.forwards.active, forward)
	b.forwards.cancel[forward.ID] = cancel
	b.forwardsChangedLocked(nil)
	go func() {
		err := <-done
		b.forwards.mu.Lock()
		defer b.forwards.mu.Unlock()
		if b.dropForwardLocked(forward.ID) { // nobody stopped it
			slog.Warn("[FORWARD] Port forward ended", "name", forward.Name, "port", forward.Port, "error", err)
			b.forwardsChangedLocked(&forward)
		}
	}()
	slog.Info("StartPortForward returned", "id", forward.ID, "pod", pod, "podPort", podPort, "localPort", localPort)
	return &forward, nil
}

func forwardError(err error, req PortForwardRequest) error {
	slog.Error("StartPortForward failed", "kind", req.Kind, "namespace", req.Namespace, "name", req.Name, "port", req.Port, "error", err)
	switch {
	case errors.Is(err, kube.ErrLocalPort):
		return NewAppError(ErrCodeInvalidRequest, fmt.Sprintf("Port %d on this computer can't be used. Another program may be using it. Choose another port.", req.LocalPort), "", false)
	case errors.Is(err, kube.ErrNotForwardable):
		_, reason, _ := strings.Cut(err.Error(), ": ")
		return NewAppError(ErrCodeInvalidRequest, fmt.Sprintf("Can't forward to service %q: %s.", req.Name, reason), "", false)
	}
	return resourceError(err, "forward a port of", req.Kind, req.Namespace, req.Name)
}

// StopPortForward ends a port forward. It does nothing if it has already ended.
func (b *KubeBridge) StopPortForward(id string) error {
	slog.Info("StopPortForward called", "id", id)
	b.forwards.mu.Lock()
	defer b.forwards.mu.Unlock()
	if b.dropForwardLocked(id) {
		b.forwardsChangedLocked(nil)
	}
	return nil
}

func (b *KubeBridge) stopAllForwards() {
	b.forwards.mu.Lock()
	defer b.forwards.mu.Unlock()
	if len(b.forwards.active) == 0 {
		return
	}
	for _, f := range slices.Clone(b.forwards.active) {
		b.dropForwardLocked(f.ID)
	}
	b.forwardsChangedLocked(nil)
}

func (b *KubeBridge) dropForwardLocked(id string) bool {
	cancel, ok := b.forwards.cancel[id]
	if !ok {
		return false
	}
	cancel()
	delete(b.forwards.cancel, id)
	b.forwards.active = slices.DeleteFunc(b.forwards.active, func(f PortForward) bool { return f.ID == id })
	return true
}

func (b *KubeBridge) forwardsChangedLocked(lost *PortForward) {
	b.emit(EventPortForwardsChanged, PortForwardsChanged{Active: slices.Clone(b.forwards.active), Lost: lost})
}
