package kube

import (
	"cmp"
	"context"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// What LogStreamOptions.OnStatus is told about a stream that reconnects.
const (
	LogReconnecting = "reconnecting"
	LogReconnected  = "reconnected"
	LogRestarted    = "restarted" // reconnected, to a new run of the container
)

const (
	reconnectFirst = time.Second
	reconnectMax   = 10 * time.Second
)

// logFollower goes on with the log of a container after its stream ended.
type logFollower struct {
	opts   LogStreamOptions
	first  corev1.PodLogOptions // what the stream was opened with
	opened time.Time
	delay  time.Duration

	last      time.Time // of the newest line, zero before there is one
	same      int       // how many lines have that time
	repeating bool      // the server is sending lines again that were read before
	skip      int       // how many lines with the time of the newest one are still to come again
	run       string    // the ID of the container being read, empty before the first reconnect
}

func newLogFollower(opts LogStreamOptions, first corev1.PodLogOptions) *logFollower {
	return &logFollower{opts: opts, first: first, opened: time.Now(), delay: reconnectFirst}
}

// isNew reports whether a line was not read before. The server can only start at a whole second, so
// after a reconnect it sends the lines of that second again.
func (f *logFollower) isNew(line string) bool {
	stamp, _, _ := strings.Cut(line, " ")
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return true
	}
	if f.repeating && at.Before(f.last) {
		return false
	}
	if f.repeating && at.Equal(f.last) && f.skip > 0 {
		f.skip--
		return false
	}
	f.repeating, f.delay = false, reconnectFirst
	if at.After(f.last) {
		f.last, f.same = at, 1
	} else if at.Equal(f.last) {
		f.same++
	}
	return true
}

func (f *logFollower) status(status string) {
	if f.opts.OnStatus != nil {
		f.opts.OnStatus(status)
	}
}

// reopen waits until the container can have more to say and opens its log after the newest line. complete is
// whether the last stream was read to its end. It returns nil when no more lines will come, or ctx is cancelled.
// shortcut: what a container wrote just before a restart is missed if the connection was lost by then; read its
// previous log too if that matters.
func (f *logFollower) reopen(ctx context.Context, complete bool) io.ReadCloser {
	f.status(LogReconnecting)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(f.delay):
		}
		f.delay = min(2*f.delay, reconnectMax)

		clientset, err := f.opts.Reconnect()
		if err != nil { // for example while another context is active
			slog.Debug("[LOGS] Not reconnecting yet", "pod", f.opts.PodName, "error", err)
			continue
		}
		pods := clientset.CoreV1().Pods(f.opts.Namespace)
		getCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		pod, err := pods.Get(getCtx, f.opts.PodName, metav1.GetOptions{})
		cancel()
		if apierrors.IsNotFound(err) || apierrors.IsForbidden(err) {
			return nil
		}
		if err != nil {
			slog.Debug("[LOGS] Could not reconnect", "pod", f.opts.PodName, "error", err)
			continue
		}
		container, status := containerIn(pod, cmp.Or(f.opts.ContainerName, DefaultContainer(pod)))
		if container.Name == "" { // the pod was replaced by one without this container
			return nil
		}
		// Without an ID the container is being replaced, and its log is still that of the run that ended
		replaced := status.ContainerID == ""
		if complete && (f.run == "" || replaced || f.run == status.ContainerID) {
			if containerFinished(pod, container, status) {
				return nil
			}
			if (f.run != "" || replaced) && status.State.Running == nil {
				continue // it has not started again
			}
		}

		options := f.first
		if !f.last.IsZero() {
			since := metav1.NewTime(f.last)
			options.SinceTime, options.SinceSeconds, options.TailLines = &since, nil, nil
			f.repeating, f.skip = true, f.same
		}
		stream, err := pods.GetLogs(f.opts.PodName, &options).Stream(ctx)
		if apierrors.IsForbidden(err) {
			return nil
		}
		if err != nil {
			slog.Debug("[LOGS] Could not reconnect", "pod", f.opts.PodName, "error", err)
			continue
		}
		if f.restarted(status) {
			f.status(LogRestarted)
		} else {
			f.status(LogReconnected)
		}
		f.run = cmp.Or(status.ContainerID, f.run)
		slog.Info("[LOGS] Reconnected log stream", "pod", f.opts.PodName, "container", container.Name)
		return stream
	}
}

// restarted is whether another run of the container is being read than before.
func (f *logFollower) restarted(status corev1.ContainerStatus) bool {
	if status.ContainerID == "" {
		return false
	}
	if f.run != "" {
		return status.ContainerID != f.run
	}
	// Which run was read first is not known, but the one before this ended after the newest line
	before, since := status.LastTerminationState.Terminated, f.last
	if since.IsZero() {
		since = f.opened
	}
	return before != nil && before.ContainerID != status.ContainerID && !before.FinishedAt.Time.Before(since.Truncate(time.Second))
}

// containerIn finds a container of any type, with its status. What is not known yet is left empty.
func containerIn(pod *corev1.Pod, name string) (container corev1.Container, status corev1.ContainerStatus) {
	for _, c := range slices.Concat(pod.Spec.Containers, pod.Spec.InitContainers) {
		if c.Name == name {
			container = c
		}
	}
	for _, c := range pod.Spec.EphemeralContainers {
		if c.Name == name {
			never := corev1.ContainerRestartPolicyNever // the pod's policy is not for these either
			container = corev1.Container(c.EphemeralContainerCommon)
			container.RestartPolicy = &never
		}
	}
	for _, s := range slices.Concat(pod.Status.ContainerStatuses, pod.Status.InitContainerStatuses, pod.Status.EphemeralContainerStatuses) {
		if s.Name == name {
			status = s
		}
	}
	return container, status
}

// containerFinished is whether a container has stopped and will not start again.
func containerFinished(pod *corev1.Pod, container corev1.Container, status corev1.ContainerStatus) bool {
	if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
		return true
	}
	if status.State.Running != nil {
		return false
	}
	if pod.DeletionTimestamp != nil {
		return true
	}
	ended := status.State.Terminated
	if ended == nil {
		return false
	}
	policy := pod.Spec.RestartPolicy
	if policy == corev1.RestartPolicyAlways && slices.ContainsFunc(pod.Spec.InitContainers, func(c corev1.Container) bool { return c.Name == container.Name }) {
		policy = corev1.RestartPolicyOnFailure // the pod's policy is not for its init containers
	}
	if container.RestartPolicy != nil {
		policy = corev1.RestartPolicy(*container.RestartPolicy)
	}
	return policy == corev1.RestartPolicyNever || policy == corev1.RestartPolicyOnFailure && ended.ExitCode == 0
}
