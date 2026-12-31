package kube

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

func TestReadLogWindow(t *testing.T) {
	at := func(minute int) time.Time { return time.Date(2026, 1, 1, 10, minute, 0, 5, time.UTC) }
	log := func(minutes ...int) string { // each line says its minute
		var out strings.Builder
		for _, m := range minutes {
			out.WriteString(at(m).Format(time.RFC3339Nano) + " " + at(m).Format("04") + "\n")
		}
		return out.String()
	}
	runs := func(from int) corev1.ContainerState {
		return corev1.ContainerState{Running: &corev1.ContainerStateRunning{StartedAt: metav1.NewTime(at(from))}}
	}
	ended := func(from int) corev1.ContainerState {
		return corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{StartedAt: metav1.NewTime(at(from))}}
	}
	waits := corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}

	for name, tt := range map[string]struct {
		now, before       corev1.ContainerState
		restarts          int32
		created           int
		previous, current string // the logs of the two runs
		at, around        int    // minutes; no moment if at is 0
		max               int
		want              string
		earlier, later    bool
		note              string
	}{
		"only the lines in range":         {now: runs(0), current: log(1, 5, 8, 10, 12, 20), at: 10, around: 5, max: 9, want: "05 08 10 12"},
		"over a restart":                  {now: runs(10), before: ended(0), restarts: 1, previous: log(1, 7, 9), current: log(11, 12, 30), at: 10, around: 5, max: 9, want: "07 09 11 12"},
		"before a restart":                {now: runs(30), before: ended(0), restarts: 1, previous: log(9, 10), current: log(31), at: 10, around: 5, max: 9, want: "09 10"},
		"previous run is too old":         {now: runs(2), before: ended(0), restarts: 1, previous: log(1), current: log(9, 10), at: 10, around: 5, max: 9, want: "09 10"},
		"waiting to start again":          {now: waits, before: ended(5), restarts: 1, previous: log(9), current: log(9), at: 10, around: 5, max: 9, want: "09"},
		"nearest lines if there are many": {now: runs(0), current: log(6, 7, 8, 9, 10, 11, 12), at: 10, around: 5, max: 2, want: "08 09 10 11", earlier: true, later: true},
		"limit over a restart":            {now: runs(9), before: ended(0), restarts: 1, previous: log(6, 7, 8), current: log(9, 10), at: 10, around: 5, max: 2, want: "08 09 10", earlier: true},
		"newest":                          {now: runs(0), current: log(1, 2), max: 9, want: "01 02"},
		"newest of many":                  {now: runs(0), current: log(1, 2, 3), max: 2, want: "02 03", earlier: true},
		"pod is newer":                    {now: runs(8), created: 8, current: log(9), at: 10, around: 5, max: 9, want: "09", note: "created at 2026-01-01T10:08:00Z"},
		"too many restarts":               {now: runs(9), before: ended(8), restarts: 5, previous: log(8), current: log(9), at: 10, around: 5, max: 9, want: "08 09", note: "restarted 5 times"},
		"never started":                   {now: waits, at: 10, around: 5, max: 9, note: "has not started yet"},
	} {
		t.Run(name, func(t *testing.T) {
			clientset := fake.NewClientset()
			clientset.PrependReactor("get", "pods", func(a clienttesting.Action) (bool, runtime.Object, error) {
				if a.GetSubresource() == "log" {
					o := a.(clienttesting.GenericAction).GetValue().(*corev1.PodLogOptions)
					if o.Container != "app" || !o.Timestamps || (o.TailLines != nil) != (tt.at == 0) || (o.SinceTime != nil) != (tt.at != 0) {
						t.Errorf("asked for %+v", o)
					}
					if o.Previous {
						return true, &runtime.Unknown{Raw: []byte(tt.previous)}, nil
					}
					return true, &runtime.Unknown{Raw: []byte(tt.current)}, nil
				}
				return true, &corev1.Pod{
					ObjectMeta: metav1.ObjectMeta{CreationTimestamp: metav1.NewTime(at(tt.created))},
					Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}},
					Status:     corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{Name: "app", RestartCount: tt.restarts, State: tt.now, LastTerminationState: tt.before}}},
				}, nil
			})
			o := LogWindowOptions{Namespace: "ns", PodName: "api", MaxLines: tt.max}
			if tt.at > 0 {
				o.At, o.Around = at(tt.at), time.Duration(tt.around)*time.Minute
			}
			w, err := ReadLogWindow(context.Background(), clientset, o)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, raw := range w.Lines {
				_, line, _ := SplitLogTime(raw)
				got = append(got, line)
			}
			if !slices.Equal(got, strings.Fields(tt.want)) || w.EarlierLeft != tt.earlier || w.LaterLeft != tt.later {
				t.Errorf("got %q, earlier %v, later %v", got, w.EarlierLeft, w.LaterLeft)
			}
			if (tt.note == "") != (w.Note == "") || !strings.Contains(w.Note, tt.note) {
				t.Errorf("note %q", w.Note)
			}
		})
	}
}

func TestReadLogWindow_UnknownContainer(t *testing.T) {
	clientset := fake.NewClientset(&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "api"}, Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}}})
	_, err := ReadLogWindow(context.Background(), clientset, LogWindowOptions{Namespace: "ns", PodName: "api", ContainerName: "proxy", MaxLines: 1})
	if err == nil || !strings.Contains(err.Error(), `no container "proxy"`) {
		t.Errorf("got %v", err)
	}
}

func TestSplitLogTime(t *testing.T) {
	const stamp = "2026-01-01T10:00:00.5Z"
	for raw, want := range map[string][2]string{
		stamp + " a b": {stamp, "a b"},
		stamp + " ":    {stamp, ""},
		stamp:          {stamp, ""},
		"no time here": {"", "no time here"},
		"":             {"", ""},
	} {
		if s, line, at := SplitLogTime(raw); s != want[0] || line != want[1] || at.IsZero() != (s == "") {
			t.Errorf("%q: got %q, %q, %v", raw, s, line, at)
		}
	}
}
