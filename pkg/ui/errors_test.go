package ui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/teeaa/kermitt/pkg/ipc"
)

func TestExplainError(t *testing.T) {
	webhook := `Internal error occurred: failed calling webhook "x": context deadline exceeded`
	node := `Get "https://10.0.0.5:10250/containerLogs/ns/api-0/app": dial tcp 10.0.0.5:10250: i/o timeout`
	for raw, want := range map[string]string{
		"dial tcp 127.0.0.1:6443: connect: connection refused":              "Can't reach the cluster",
		"dial tcp: lookup eks.example.com: no such host":                    "address couldn't be found",
		"x509: certificate signed by unknown authority":                     "certificate",
		`getting credentials: exec plugin "aws" failed: connection refused`: "Signing in to the cluster failed",
		"getting credentials: authentication is already in progress":        "Finish signing in",
		webhook: webhook,
		node:    node,
	} {
		if got := explainError(raw); !strings.Contains(got, want) {
			t.Errorf("explainError(%q) = %q", raw, got)
		}
	}
}

func TestDescribeError(t *testing.T) {
	timeout := ipc.NewAppError(ipc.ErrCodeInternalError, "Failed to list pods", "context deadline exceeded", true)
	message, details, _ := describeError(fmt.Errorf("wrapped: %w", timeout))
	if !strings.Contains(message, "didn't respond in time") || details != "Failed to list pods: context deadline exceeded" {
		t.Errorf("%q, %q", message, details)
	}
	if got := errorText(ipc.NewAppError(ipc.ErrCodePodNotFound, "pod ns/api-0 not found", "", false)); got != "pod ns/api-0 not found" {
		t.Errorf("got %q", got)
	}
}

func TestReportForbidden(t *testing.T) {
	denied := ipc.NewAppError(ipc.ErrCodeForbidden, "nope", "", false)
	for namespace, want := range map[string]string{"all": "selecting a single namespace", "team-a": `in namespace "team-a".`, "": "to do this."} {
		got := errorAlerts{}.report("load pods", namespace, denied)
		if len(got) != 1 || got[0].title() != "Could not load pods" || !strings.Contains(got[0].message, want) || got[0].details != "nope" {
			t.Errorf("namespace %q: %+v", namespace, got)
		}
	}
	if got := (errorAlerts{}).report("load pods", "a", errors.New("pods is forbidden: User cannot list")); !got[0].forbidden {
		t.Errorf("not seen as forbidden: %+v", got)
	}
}

func TestReportKeepsOneAlertPerActionAndCause(t *testing.T) {
	var all errorAlerts
	for _, text := range []string{"timeout", "timeout", "refused"} {
		all = all.report("load pods", "a", errors.New(text))
	}
	if len(all) != 1 || all[0].message != "refused" || all[0].details != "" {
		t.Errorf("one action: %+v", all)
	}
	all = all.report("load jobs", "a", errors.New("refused"))
	if len(all) != 1 || all[0].action != "load jobs" {
		t.Errorf("one cause: %+v", all)
	}
	for _, kind := range []string{"secrets", "configmaps"} {
		all = all.report("load "+kind, "ns", ipc.NewAppError(ipc.ErrCodeForbidden, "", "", false))
	}
	if len(all) != 3 {
		t.Errorf("permission errors were merged: %+v", all)
	}
	if all = all.report("load jobs", "a", nil); len(all) != 2 {
		t.Errorf("success did not clear the alert: %+v", all)
	}
	for i := range 7 {
		all = all.report(fmt.Sprint("do ", i), "", fmt.Errorf("error %d", i))
	}
	if len(all) != maxErrors || all[0].message != "error 6" || all[4].message != "error 2" {
		t.Errorf("not the newest five: %+v", all)
	}
}
