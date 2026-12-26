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
		"containers":   func() error { _, err := bridge.GetContainerDetails("", "default", "pod"); return err },
	}
	for name, list := range lists {
		if appErr, ok := errors.AsType[*AppError](list()); !ok || appErr.Code != ErrCodeConnectionRefused {
			t.Errorf("%s: expected a connection error, got %v", name, appErr)
		}
	}

	// 6. Counts
	counts, err := bridge.GetClusterConfigCounts("default")
	if err == nil {
		t.Fatal("expected error for nil client manager")
	}
	if counts != (ClusterConfigCounts{-1, -1, -1, -1, -1, -1, -1, -1, -1}) {
		t.Errorf("expected only unknown counts, got %+v", counts)
	}

	// 7. GetConfigMapData
	_, err = bridge.GetConfigMapData("", "default", "test-cm")
	if err == nil {
		t.Fatal("expected error for nil client manager")
	}

	// 8. GetSecretData
	_, err = bridge.GetSecretData("", "default", "test-sec")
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
	_, err = bridge.GetResourceYAML("", "node", "", "node-1")
	if err == nil {
		t.Fatal("expected error for nil client manager")
	}
}

func TestKubeBridge_ClusterConfig_WithClientManager(t *testing.T) {
	cm := kube.NewClientManager()

	bridge := NewKubeBridge(cm)

	// Test fallback and methods against live or offline cluster
	_, _ = bridge.GetNodes()
	_, _ = bridge.GetServices("all")
	_, _ = bridge.GetIngresses("default")
	_, _ = bridge.GetConfigMaps("kube-system")
	_, _ = bridge.GetSecrets("default")
	_, _ = bridge.GetClusterConfigCounts("all")

	// Unsupported kind test
	_, err := bridge.GetResourceYAML("", "unsupported-kind", "default", "item")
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
		"details":   func(b *KubeBridge) error { _, err := b.GetContainerDetails("a", "shop", "p"); return err },
		"delete":    func(b *KubeBridge) error { return b.DeletePod("a", "shop", "p", nil) },
		"restart":   func(b *KubeBridge) error { return b.RestartPod("a", "shop", "p") },
		"job pod":   func(b *KubeBridge) error { _, err := b.GetJobLatestPod("a", "Job", "shop", "j"); return err },
		"cron pod":  func(b *KubeBridge) error { _, err := b.GetJobLatestPod("a", "CronJob", "shop", "c"); return err },
		"ctrl pods": func(b *KubeBridge) error { _, err := b.GetControllerPods("a", "shop", "Deployment", "d"); return err },
		"configmap": func(b *KubeBridge) error { _, err := b.GetConfigMapData("a", "shop", "c"); return err },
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
		if r.URL.Query().Get("limit") != "1" {
			t.Errorf("%s downloads the whole list", r.URL.Path)
		}
		remaining := "" // "shop" has one item of everything
		if !strings.Contains(r.URL.Path, "/namespaces/shop/") {
			remaining = `"remainingItemCount":4` // everywhere else has five
		}
		io.WriteString(w, `{"metadata":{`+remaining+`},"items":[{"metadata":{"name":"x"}}]}`)
	})
	b := newBridgeFor(t, apiContext{"a", api})

	for ns, want := range map[string]ClusterConfigCounts{
		"all":  {5, 5, 5, 5, 5, 5, 5, 5, 5},
		"shop": {1, 1, 1, 1, 5, 1, 1, 1, 1}, // nodes belong to no namespace
	} {
		if got, err := b.GetClusterConfigCounts(ns); err != nil || got != want {
			t.Errorf("%s: got %+v, %v; want %+v", ns, got, err, want)
		}
	}
}

func TestConfigLists_LeaveTheValuesOnTheServer(t *testing.T) {
	created := time.Now().Add(-49 * time.Hour).UTC().Format(time.RFC3339)
	meta := `"metadata":{"name":"db","namespace":"shop","creationTimestamp":"` + created + `"}`
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept"), "as=Table") {
			t.Errorf("%s asks for the values too", r.URL.Path)
		}
		switch r.URL.Path {
		case "/api/v1/secrets":
			io.WriteString(w, `{"kind":"Table","apiVersion":"meta.k8s.io/v1",
"columnDefinitions":[{"name":"Name"},{"name":"Type"},{"name":"Data"},{"name":"Age"}],
"rows":[{"cells":["db","Opaque",3,"2d"],"object":{"kind":"PartialObjectMetadata",`+meta+`}}]}`)
		case "/api/v1/namespaces/shop/configmaps":
			io.WriteString(w, `{"kind":"Table","apiVersion":"meta.k8s.io/v1",
"columnDefinitions":[{"name":"Name"},{"name":"Data"},{"name":"Age"}],
"rows":[{"cells":["db",2,"2d"],"object":{"kind":"PartialObjectMetadata",`+meta+`}}]}`)
		case "/api/v1/namespaces/empty/secrets":
			io.WriteString(w, `{"kind":"Table","apiVersion":"meta.k8s.io/v1","columnDefinitions":[{"name":"Data"}],"rows":[]}`)
		case "/api/v1/namespaces/secret/secrets":
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"not yours"}`)
		default: // something in between that ignores the Accept header
			io.WriteString(w, `{"kind":"SecretList","apiVersion":"v1","items":[{`+meta+`}]}`)
		}
	})
	b := newBridgeFor(t, apiContext{"a", api})

	secrets, err := b.GetSecrets("all")
	if want := (SecretSummary{Name: "db", Namespace: "shop", Type: "Opaque", KeysCount: 3, Age: "2d"}); err != nil || len(secrets) != 1 || secrets[0] != want {
		t.Errorf("got %+v, %v; want %+v", secrets, err, want)
	}
	configMaps, err := b.GetConfigMaps("shop")
	if want := (ConfigMapSummary{Name: "db", Namespace: "shop", KeysCount: 2, Age: "2d"}); err != nil || len(configMaps) != 1 || configMaps[0] != want {
		t.Errorf("got %+v, %v; want %+v", configMaps, err, want)
	}
	if empty, err := b.GetSecrets("empty"); err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("expected an empty list, got %v, %v", empty, err)
	}
	_, err = b.GetSecrets("secret")
	if appErr, ok := errors.AsType[*AppError](err); !ok || appErr.Code != ErrCodeForbidden || !strings.Contains(appErr.Details, "not yours") {
		t.Errorf("expected FORBIDDEN with the server's reason, got %v", err)
	}
	if _, err := b.GetSecrets("odd"); err == nil {
		t.Error("an answer that is not a table must not look like an empty list")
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

func TestGetClusterConfigCounts_UsesFreshLists(t *testing.T) {
	api := newFakeAPI(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"metadata":{"remainingItemCount":4},"items":[{"metadata":{"name":"x"}}]}`)
	})
	b := newBridgeFor(t, apiContext{"a", api})
	b.workloadCache.SetDeployments("shop", []DeploymentSummary{{Name: "a"}, {Name: "b"}})
	b.workloadCache.SetJobs("shop", nil) // an empty list counts too
	b.workloadCache.SetServices("other", []ServiceSummary{{Name: "a"}})

	got, err := b.GetClusterConfigCounts("shop")
	if err != nil {
		t.Fatal(err)
	}
	want := ClusterConfigCounts{DeploymentCount: 2, StatefulSetCount: 5, JobCount: 0, CronJobCount: 5, NodeCount: 5, ServiceCount: 5, IngressCount: 5, ConfigMapCount: 5, SecretCount: 5}
	if got != want {
		t.Errorf("counts %+v, want %+v", got, want)
	}
	if api.find(http.MethodGet, "/apis/apps/v1/namespaces/shop/deployments") != nil {
		t.Error("the deployments were counted again")
	}
}
