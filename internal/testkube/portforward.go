package testkube

import (
	"io"
	"net/http"
	"sync"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/streaming/pkg/httpstream"
	"k8s.io/streaming/pkg/httpstream/spdy"
)

// ServePortForward answers a request to the portforward endpoint of a pod. What a connection sends comes
// back, after the number of the port it is for. It returns when the client has gone or stop is closed.
func ServePortForward(w http.ResponseWriter, r *http.Request, stop <-chan struct{}) {
	if _, err := httpstream.Handshake(r, w, []string{"portforward.k8s.io"}); err != nil {
		return
	}
	var mu sync.Mutex
	failures := map[string]httpstream.Stream{} // the error streams, by request
	conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(s httpstream.Stream, replied <-chan struct{}) error {
		mu.Lock()
		defer mu.Unlock()
		id := s.Headers().Get(corev1.PortForwardRequestIDHeader)
		if s.Headers().Get(corev1.StreamType) == corev1.StreamTypeError {
			failures[id] = s
			return nil
		}
		failure := failures[id]
		go func() {
			<-replied
			_, _ = io.WriteString(s, s.Headers().Get(corev1.PortHeader)+":")
			_, _ = io.Copy(s, s)
			_ = failure.Close()
			_ = s.Close()
		}()
		return nil
	})
	if conn == nil {
		return
	}
	defer conn.Close()
	select {
	case <-conn.CloseChan():
	case <-stop:
	}
}
