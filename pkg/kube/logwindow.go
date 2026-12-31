package kube

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// LogWindowOptions say which part of a container's log to read.
type LogWindowOptions struct {
	Namespace     string
	PodName       string
	ContainerName string    // the pod's default one if empty
	At            time.Time // the moment to read around; zero reads the newest lines
	Around        time.Duration
	MaxLines      int // on each side of At
}

// LogWindow is a part of a container's log.
type LogWindow struct {
	Container   string
	Lines       []string // as Kubernetes sends them, each with its time in front
	EarlierLeft bool     // there are more lines before these than MaxLines
	LaterLeft   bool     // the same for after them
	Note        string   // why the log does not go back as far as asked, if it doesn't
}

// SplitLogTime splits a line that was read with timestamps. Without one, the time is empty.
func SplitLogTime(raw string) (stamp, line string, at time.Time) {
	stamp, line, ok := strings.Cut(raw, " ")
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if !ok && err == nil { // an empty line
		return stamp, "", at
	}
	if err != nil {
		return "", raw, time.Time{}
	}
	return stamp, line, at
}

// ReadLogWindow reads the lines around a moment. They can come from the run of the container before its last
// restart, as that is where a crash is.
func ReadLogWindow(ctx context.Context, clientset kubernetes.Interface, opts LogWindowOptions) (*LogWindow, error) {
	if clientset == nil {
		return nil, errors.New("kubernetes clientset is nil")
	}
	if opts.Namespace == "" || opts.PodName == "" || opts.MaxLines <= 0 {
		return nil, errors.New("namespace, podName and maxLines are required")
	}
	pod, err := clientset.CoreV1().Pods(opts.Namespace).Get(ctx, opts.PodName, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}
	container, status := containerIn(pod, cmp.Or(opts.ContainerName, DefaultContainer(pod)))
	if container.Name == "" {
		return nil, fmt.Errorf("pod %s/%s has no container %q", opts.Namespace, opts.PodName, opts.ContainerName)
	}
	w := &LogWindow{Container: container.Name}
	read := func(previous bool) (more bool, err error) {
		return w.read(ctx, clientset, opts, previous)
	}
	if opts.At.IsZero() {
		_, err := read(false)
		if len(w.Lines) > opts.MaxLines {
			w.Lines, w.EarlierLeft = w.Lines[1:], true
		}
		return w, err
	}

	from := opts.At.Add(-opts.Around)
	started := runStarted(status)
	before := status.LastTerminationState.Terminated
	w.Note = missingBefore(pod, status, from)
	// While a container waits to start again, its log is that of the run that ended
	if before != nil && status.State.Waiting == nil && started.After(from) {
		more, err := read(true)
		if err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			w.Note = "The log from before the last restart could not be read: " + err.Error()
		} else if !more {
			return w, nil
		}
	}
	if status.State.Waiting != nil && before == nil {
		w.Note = "The container has not started yet, so it has no log."
		return w, nil
	}
	if started.After(opts.At.Add(opts.Around)) {
		return w, nil
	}
	_, err = read(false)
	return w, err
}

// runStarted is when the run whose log can be read now started, or zero if that is not known.
func runStarted(status corev1.ContainerStatus) time.Time {
	switch {
	case status.State.Running != nil:
		return status.State.Running.StartedAt.Time
	case status.State.Terminated != nil:
		return status.State.Terminated.StartedAt.Time
	case status.LastTerminationState.Terminated != nil:
		return status.LastTerminationState.Terminated.StartedAt.Time
	}
	return time.Time{}
}

// missingBefore explains why there is no log from a moment on, or is empty.
func missingBefore(pod *corev1.Pod, status corev1.ContainerStatus, from time.Time) string {
	stamp := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	if created := pod.CreationTimestamp.Time; created.After(from) {
		return fmt.Sprintf("This pod was created at %s. Kubernetes keeps no logs of pods that were there before it.", stamp(created))
	}
	oldest, kept := runStarted(status), int32(0)
	if before := status.LastTerminationState.Terminated; before != nil && status.State.Waiting == nil {
		oldest, kept = before.StartedAt.Time, 1
	}
	if status.RestartCount > kept && oldest.After(from) {
		return fmt.Sprintf("This container restarted %d times. Kubernetes keeps only the log of its last runs, which starts at %s.", status.RestartCount, stamp(oldest))
	}
	return ""
}

// read adds the lines of one run of the container. more is whether the next run can have lines in the window too.
func (w *LogWindow) read(ctx context.Context, clientset kubernetes.Interface, opts LogWindowOptions, previous bool) (more bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	request := &corev1.PodLogOptions{Container: w.Container, Timestamps: true, Previous: previous}
	if opts.At.IsZero() {
		tail := int64(opts.MaxLines) + 1 // the extra one tells whether there are more
		request.TailLines = &tail
	} else {
		since := metav1.NewTime(opts.At.Add(-opts.Around).Truncate(time.Second)) // the server knows only whole seconds
		request.SinceTime = &since
	}
	stream, err := clientset.CoreV1().Pods(opts.Namespace).GetLogs(opts.PodName, request).Stream(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = stream.Close() }()

	reader := newLogReader(stream)
	from, until := opts.At.Add(-opts.Around), opts.At.Add(opts.Around)
	before, after := 0, 0
	for _, line := range w.Lines {
		if _, _, at := SplitLogTime(line); at.Before(opts.At) {
			before++
		} else {
			after++
		}
	}
	for {
		raw, err := readLogLine(reader)
		if err == nil {
			err = ctx.Err()
		}
		if errors.Is(err, io.EOF) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if opts.At.IsZero() {
			w.Lines = append(w.Lines, raw)
			continue
		}
		_, _, at := SplitLogTime(raw)
		switch {
		case at.Before(from):
			continue
		case at.After(until):
			return false, nil
		case at.Before(opts.At):
			if before++; before > opts.MaxLines { // there is none after At yet, so the oldest goes
				w.Lines[0] = ""
				w.Lines, w.EarlierLeft = w.Lines[1:], true
				before--
			}
		default:
			if after++; after > opts.MaxLines {
				w.LaterLeft = true
				return false, nil
			}
		}
		w.Lines = append(w.Lines, raw)
	}
}
