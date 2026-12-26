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

// portForwards are the open port forwards.
type portForwards struct {
	mu     sync.Mutex
	count  int
	active []PortForward
	cancel map[string]context.CancelFunc

	all     context.Context // of all forwards, including those still connecting, until the next stopAllForwards
	stopAll context.CancelFunc

	changes []PortForwardsChanged // what the interface has not been told yet
	telling bool                  // a goroutine is sending the changes
}

// StartPortForward makes a port of a pod or service available on 127.0.0.1. For a service, it is that of
// one of its ready pods.
func (b *KubeBridge) StartPortForward(req PortForwardRequest) (*PortForward, error) {
	slog.Info("StartPortForward called", "context", req.ContextName, "kind", req.Kind, "namespace", req.Namespace, "name", req.Name, "port", req.Port, "localPort", req.LocalPort)
	if req.Port < 1 || req.Port > 65535 || req.LocalPort < 0 || req.LocalPort > 65535 {
		return nil, NewAppError(ErrCodeInvalidRequest, "A port is a number from 1 to 65535.", "", false)
	}
	kind, err := canonicalKind(req.Kind)
	if err != nil {
		return nil, err
	}
	if kind != "Pod" && kind != "Service" {
		return nil, NewAppError(ErrCodeInvalidRequest, fmt.Sprintf("Can't forward to a %s, only to a pod or service.", kind), "", false)
	}
	req.Kind = kind
	all := b.forwardsContext() // before the context is checked, so that any later switch cancels it
	clientset, config, err := b.execClientFor(req.ContextName)
	if err != nil {
		return nil, err
	}

	pod, podPort := req.Name, req.Port
	if req.Kind == "Service" {
		ctx, cancel := context.WithTimeout(all, 10*time.Second)
		pod, podPort, err = kube.ServicePod(ctx, clientset, req.Namespace, req.Name, req.Port)
		cancel()
		if err != nil {
			if all.Err() != nil {
				return nil, clientError(kube.ErrContextChanged)
			}
			return nil, forwardError(err, req)
		}
	}

	ctx, cancel := context.WithCancel(all)
	localPort, done, err := kube.ForwardPort(ctx, clientset, config, req.Namespace, pod, req.LocalPort, podPort)
	if err != nil {
		cancel()
		if all.Err() != nil {
			return nil, clientError(kube.ErrContextChanged)
		}
		return nil, forwardError(err, req)
	}

	b.forwards.mu.Lock()
	if all.Err() != nil {
		b.forwards.mu.Unlock()
		cancel()
		return nil, clientError(kube.ErrContextChanged)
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
	b.unlockForwards()
	go func(forward PortForward) { // a copy, as the caller gets the other one
		err := <-done
		b.forwards.mu.Lock()
		lost := b.dropForwardLocked(forward.ID) && all.Err() == nil // otherwise it was stopped
		if lost {
			b.forwardsChangedLocked(&forward)
		}
		b.unlockForwards()
		if lost {
			slog.Warn("[FORWARD] Port forward ended", "name", forward.Name, "port", forward.Port, "error", err)
		}
	}(forward)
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
	defer b.unlockForwards()
	if b.dropForwardLocked(id) {
		b.forwardsChangedLocked(nil)
	}
	return nil
}

// forwardsContext is cancelled by the next stopAllForwards, and when the bridge is closed.
func (b *KubeBridge) forwardsContext() context.Context {
	b.forwards.mu.Lock()
	defer b.forwards.mu.Unlock()
	if b.forwards.all == nil {
		b.forwards.all, b.forwards.stopAll = context.WithCancel(b.getContext())
	}
	return b.forwards.all
}

// stopAllForwards ends all port forwards, including those that are still connecting.
func (b *KubeBridge) stopAllForwards() {
	b.forwards.mu.Lock()
	defer b.unlockForwards()
	if b.forwards.all == nil {
		return
	}
	b.forwards.stopAll()
	b.forwards.all = nil
	if len(b.forwards.active) > 0 {
		b.forwards.active, b.forwards.cancel = nil, nil
		b.forwardsChangedLocked(nil)
	}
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

// forwardsChangedLocked notes a change, which unlockForwards tells the interface.
func (b *KubeBridge) forwardsChangedLocked(lost *PortForward) {
	b.forwards.changes = append(b.forwards.changes, PortForwardsChanged{Active: slices.Clone(b.forwards.active), Lost: lost})
}

// unlockForwards releases mu and tells the interface of the changes. One goroutine at a time does that, which
// keeps them in order, and without holding mu, so what gets them may start or stop forwards itself.
func (b *KubeBridge) unlockForwards() {
	f := &b.forwards
	defer f.mu.Unlock()
	if f.telling {
		return
	}
	f.telling = true
	for len(f.changes) > 0 {
		next := f.changes[0]
		f.changes = f.changes[1:]
		f.mu.Unlock()
		b.emit(EventPortForwardsChanged, next)
		f.mu.Lock()
	}
	f.telling = false
}
