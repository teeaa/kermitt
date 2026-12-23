package ipc

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
)

func TestKubeBridge_ClusterConfig_NilClientManager(t *testing.T) {
	bridge := NewKubeBridge(nil)

	// Lists report the missing connection instead of looking empty
	lists := map[string]func() error{
		"nodes":        func() error { _, err := bridge.GetNodes(); return err },
		"services":     func() error { _, err := bridge.GetServices("default"); return err },
		"ingresses":    func() error { _, err := bridge.GetIngresses("default"); return err },
		"configmaps":   func() error { _, err := bridge.GetConfigMaps("default"); return err },
		"secrets":      func() error { _, err := bridge.GetSecrets("default"); return err },
		"deployments":  func() error { _, err := bridge.GetDeployments("default"); return err },
		"statefulsets": func() error { _, err := bridge.GetStatefulSets("default"); return err },
		"jobs":         func() error { _, err := bridge.GetJobs("default"); return err },
		"cronjobs":     func() error { _, err := bridge.GetCronJobs("default"); return err },
		"containers":   func() error { _, err := bridge.GetContainerDetails("default", "pod"); return err },
	}
	for name, list := range lists {
		if appErr, ok := errors.AsType[*AppError](list()); !ok || appErr.Code != ErrCodeConnectionRefused {
			t.Errorf("%s: expected a connection error, got %v", name, appErr)
		}
	}

	// 6. Counts
	counts, err := bridge.GetClusterConfigCounts("default")
	if err != nil {
		t.Fatalf("expected nil error for nil client manager, got %v", err)
	}
	if counts.NodeCount != 0 || counts.ServiceCount != 0 || counts.IngressCount != 0 || counts.ConfigMapCount != 0 || counts.SecretCount != 0 {
		t.Errorf("expected all 0 counts, got %+v", counts)
	}

	// 7. GetConfigMapData
	_, err = bridge.GetConfigMapData("default", "test-cm")
	if err == nil {
		t.Fatal("expected error for nil client manager")
	}

	// 8. GetSecretData
	_, err = bridge.GetSecretData("default", "test-sec")
	if err == nil {
		t.Fatal("expected error for nil client manager")
	}

	// 9. DeleteConfigMap
	err = bridge.DeleteConfigMap("", "default", "test-cm")
	if err == nil {
		t.Fatal("expected error for nil client manager")
	}

	// 10. DeleteSecret
	err = bridge.DeleteSecret("", "default", "test-sec")
	if err == nil {
		t.Fatal("expected error for nil client manager")
	}

	// 11. GetResourceYAML
	_, err = bridge.GetResourceYAML("node", "", "node-1")
	if err == nil {
		t.Fatal("expected error for nil client manager")
	}
}

func TestKubeBridge_ClusterConfig_WithClientManager(t *testing.T) {
	cm, err := kube.NewClientManager()
	if err != nil {
		t.Fatalf("unexpected error creating client manager: %v", err)
	}

	bridge := NewKubeBridge(cm)

	// Test fallback and methods against live or offline cluster
	_, _ = bridge.GetNodes()
	_, _ = bridge.GetServices("all")
	_, _ = bridge.GetIngresses("default")
	_, _ = bridge.GetConfigMaps("kube-system")
	_, _ = bridge.GetSecrets("default")
	_, _ = bridge.GetClusterConfigCounts("all")

	// Unsupported kind test
	_, err = bridge.GetResourceYAML("unsupported-kind", "default", "item")
	if err == nil {
		t.Fatal("expected error for unsupported kind")
	}
}

func TestPodErrors_KeepTheirCause(t *testing.T) {
	status := func(code int, reason string) *KubeBridge {
		api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"`+reason+`"}`)
		})
		return newBridgeFor(t, apiContext{"a", api})
	}
	forbidden, missing := status(http.StatusForbidden, "Forbidden"), status(http.StatusNotFound, "NotFound")

	calls := map[string]func(b *KubeBridge) error{
		"details":   func(b *KubeBridge) error { _, err := b.GetContainerDetails("shop", "p"); return err },
		"delete":    func(b *KubeBridge) error { return b.DeletePod("a", "shop", "p", nil) },
		"restart":   func(b *KubeBridge) error { return b.RestartPod("a", "shop", "p") },
		"job pod":   func(b *KubeBridge) error { _, err := b.GetJobLatestPod("Job", "shop", "j"); return err },
		"cron pod":  func(b *KubeBridge) error { _, err := b.GetJobLatestPod("CronJob", "shop", "c"); return err },
		"ctrl pods": func(b *KubeBridge) error { _, err := b.GetControllerPods("shop", "Deployment", "d"); return err },
		"configmap": func(b *KubeBridge) error { _, err := b.GetConfigMapData("shop", "c"); return err },
		"secret":    func(b *KubeBridge) error { return b.DeleteSecret("a", "shop", "s") },
	}
	for name, call := range calls {
		if appErr, ok := errors.AsType[*AppError](call(forbidden)); !ok || appErr.Code != ErrCodeForbidden {
			t.Errorf("%s: expected FORBIDDEN, got %v", name, appErr)
		}
	}
	if appErr, ok := errors.AsType[*AppError](calls["details"](missing)); !ok || appErr.Code != ErrCodePodNotFound {
		t.Errorf("expected POD_NOT_FOUND for a missing pod, got %v", appErr)
	}
}

func TestGetClusterConfigCounts_PerNamespaceAndLive(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		remaining := "" // "shop" has one item of everything
		if !strings.Contains(r.URL.Path, "/namespaces/shop/") {
			remaining = `"remainingItemCount":4` // everywhere else has five
		}
		io.WriteString(w, `{"metadata":{`+remaining+`},"items":[{"metadata":{"name":"x"}}]}`)
	})
	b := newBridgeFor(t, apiContext{"a", api})

	for ns, want := range map[string]ClusterConfigCounts{
		"all":  {NodeCount: 5, ServiceCount: 5, IngressCount: 5, ConfigMapCount: 5, SecretCount: 5},
		"shop": {NodeCount: 5, ServiceCount: 1, IngressCount: 1, ConfigMapCount: 1, SecretCount: 1},
	} {
		if got, err := b.GetClusterConfigCounts(ns); err != nil || got != want {
			t.Errorf("%s: got %+v, %v; want %+v", ns, got, err, want)
		}
	}
}

func TestWorkloadCache_ClusterListsExpire(t *testing.T) {
	c := NewWorkloadCache()
	c.SetNodes([]NodeSummary{{Name: "n"}})
	c.SetServices("shop", []ServiceSummary{{Name: "s"}})
	c.SetIngresses("shop", []IngressSummary{{Name: "i"}})
	for key := range c.workloadsUpdatedAt {
		c.workloadsUpdatedAt[key] = time.Now().Add(-workloadCacheTTL - time.Second)
	}

	_, nodes := c.GetNodes()
	_, services := c.GetServices("shop")
	_, ingresses := c.GetIngresses("shop")
	if nodes || services || ingresses {
		t.Errorf("expected expired lists to miss: nodes=%v services=%v ingresses=%v", nodes, services, ingresses)
	}
}

func TestNewConfigData_KeepsBinaryValuesIntact(t *testing.T) {
	binary := []byte{0x1f, 0x8b, 0xff, 0x00}
	got := newConfigData(map[string][]byte{"text": []byte("pää"), "gz": binary})
	if got.Values["text"] != "pää" {
		t.Errorf("text changed to %q", got.Values["text"])
	}
	if decoded, err := base64.StdEncoding.DecodeString(got.Values["gz"]); err != nil || !bytes.Equal(decoded, binary) {
		t.Errorf("binary value changed to %q (%v)", got.Values["gz"], err)
	}
	if len(got.BinaryKeys) != 1 || got.BinaryKeys[0] != "gz" {
		t.Errorf("expected only gz to be marked binary, got %v", got.BinaryKeys)
	}
}
