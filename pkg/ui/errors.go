package ui

import (
	"errors"
	"regexp"
	"slices"

	"github.com/teeaa/kermitt/pkg/ipc"
)

// causes are problems a user can act on, by the Go or Kubernetes text that reveals them. Sign-in comes
// first: its failures can wrap network ones.
var causes = []struct {
	re          *regexp.Regexp
	explanation string
}{
	{regexp.MustCompile(`(?i)authentication is already in progress`), "Finish signing in in your browser, then refresh."},
	{regexp.MustCompile(`(?i)authentication is paused`), "Sign-in is paused. Bring Kermitt to the front and refresh to try again."},
	{regexp.MustCompile(`getting credentials|\bUnauthorized\b|must be logged in`), "Signing in to the cluster failed. Your session may have expired, or the sign-in tool set in your kubeconfig isn't working."},
	{regexp.MustCompile(`context deadline exceeded|i/o timeout|Client\.Timeout|TLS handshake timeout`), "The cluster didn't respond in time. Check that it's running and that your network or VPN is connected."},
	{regexp.MustCompile(`connection refused|connection reset|no route to host|network is unreachable|host is down`), "Can't reach the cluster. Check that it's running and that your network or VPN is connected."},
	{regexp.MustCompile(`no such host`), "The cluster's address couldn't be found. Check your network or VPN, and the server address in your kubeconfig."},
	{regexp.MustCompile(`x509:`), "The cluster's certificate isn't trusted or has expired. Check the certificate settings in your kubeconfig."},
}

// reportedByClusterRe is for when the cluster answered, and reports a problem of its own with a webhook or a node.
var reportedByClusterRe = regexp.MustCompile(`Internal error occurred|:10250/`)

// explainError replaces a well-known technical error with a plain explanation.
func explainError(raw string) string {
	if !reportedByClusterRe.MatchString(raw) {
		for _, c := range causes {
			if c.re.MatchString(raw) {
				return c.explanation
			}
		}
	}
	return raw
}

// describeError splits an error into what to tell the user and the original text.
func describeError(err error) (message, details string, forbidden bool) {
	details = err.Error()
	var appErr *ipc.AppError
	if errors.As(err, &appErr) {
		forbidden = appErr.Code == ipc.ErrCodeForbidden
		details = appErr.Message
		if appErr.Details != "" {
			details += ": " + appErr.Details
		}
	}
	return explainError(details), details, forbidden || forbiddenRe.MatchString(details)
}

var forbiddenRe = regexp.MustCompile(`(?i)forbidden|access denied`)

// errorText is what to tell the user about an error.
func errorText(err error) string {
	message, _, _ := describeError(err)
	return message
}

const maxErrors = 5

type errorAlert struct {
	action    string // what failed, such as "load pods"
	message   string
	details   string // the original text, if message is something else
	forbidden bool
}

func (a errorAlert) title() string { return "Could not " + a.action }

// errorAlerts are the errors on screen, newest first, one for each action.
type errorAlerts []errorAlert

// report adds the error of an action, in place of an earlier one of the same action or with the same
// cause, so one outage is one alert. A nil error means that the action worked, and removes its alert.
func (all errorAlerts) report(action, namespace string, err error) errorAlerts {
	if err == nil {
		return slices.DeleteFunc(slices.Clone(all), func(a errorAlert) bool { return a.action == action })
	}
	message, details, forbidden := describeError(err)
	if forbidden {
		message = "You don't have permission to do this."
		if namespace == "all" {
			message = "You don't have permission to do this across all namespaces. Try selecting a single namespace."
		} else if namespace != "" {
			message = `You don't have permission to do this in namespace "` + namespace + `".`
		}
	}
	if details == message {
		details = ""
	}
	added := errorAlerts{{action, message, details, forbidden}}
	for _, a := range all {
		// Permission errors differ per resource even when they read the same, so each keeps its alert
		if a.action != action && (a.forbidden || a.message != message) && len(added) < maxErrors {
			added = append(added, a)
		}
	}
	return added
}
