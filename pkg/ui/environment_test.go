package ui

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

func TestClassifyEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name  string
		env   environment
		badge string
	}{
		{"gke_acme_europe-west1_prod", envProduction, "PROD"},
		{"arn:aws:eks:eu-west-1:1234:cluster/PRD-core", envProduction, "PROD"},
		{"shop-live", envProduction, "LIVE"},
		{"acme-staging", envStaging, "STAGE"},
		{"qa-cluster", envStaging, "QA"},
		{"non-prod", envStaging, "STAGE"},
		{"acme-non-prod-eu", envStaging, "STAGE"},
		{"acmeNonProd", envStaging, "STAGE"},
		{"nonprod2", envStaging, "STAGE"},
		{"pre-prod", envStaging, "STAGE"},
		{"preprod", envStaging, "STAGE"},
		{"shop-pre", envStaging, "STAGE"},
		{"uat", envStaging, "STAGE"},
		{"nonprod-dev", envDev, "DEV"},
		{"prod-non-pci", envProduction, "PROD"},
		{"minikube", envLocal, "LOCAL"},
		{"kind-kind", envLocal, "LOCAL"},
		{"team-dev", envDev, "DEV"},
		{"prod2-eu", envProduction, "PROD"},
		{"acmeProd", envProduction, "PROD"},
		{"dev01", envDev, "DEV"},
		{"k3d-demo", envLocal, "LOCAL"},
		{"prod-latest", envProduction, "PROD"},
		{"acme-eu-1", envUnknown, ""},
		{"delivery-eu", envUnknown, ""},
		{"", envUnknown, ""},
	} {
		if env, badge := classifyEnvironment(tc.name); env != tc.env || badge != tc.badge {
			t.Errorf("classifyEnvironment(%q) = %q, %q, want %q, %q", tc.name, env, badge, tc.env, tc.badge)
		}
	}
	for _, name := range []string{"prod-test", "staging-main", "dev-prod-copy"} {
		if env, _ := classifyEnvironment(name); env == envProduction {
			t.Errorf("%q is taken for production", name)
		}
	}
}

func TestChosenEnvironmentWinsOverTheName(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the contexts", func() bool { return len(m.contexts) > 1 && !m.loadingContexts })
	const context = "acme-staging"
	m.openPicker("context")
	at := slices.IndexFunc(m.contexts, func(c ipc.KubeContext) bool { return c.Name == context })
	settle := func() {
		t.Helper()
		frames := 0
		m.until(t, "a few frames", func() bool { frames++; return frames > 4 })
	}
	settle()
	list, _ := m.ui.Bounds("picker-scroll")
	b, ok := m.ui.Bounds(fmt.Sprintf("environment-%d", at))
	if !ok {
		t.Fatal("no button for the environment")
	}
	m.ui.PointerDown(b.X+5, b.Y+5)
	settle()
	m.ui.PointerUp(b.X+5, b.Y+5)
	m.until(t, "room for the choice", func() bool { now, _ := m.ui.Bounds("picker-scroll"); return now.H > list.H })
	if !m.isOpen(pickerID+"context") || m.context == context {
		t.Fatal("the button chose the context")
	}

	for env, want := range map[environment]string{envProduction: "PROD", envStaging: "STAGE", envDev: "DEV", envLocal: "LOCAL", envUnknown: "", guessEnvironment: "STAGE"} {
		m.prefs.setEnvironment(context, env)
		if _, label := m.prefs.environment(context); label != want || m.prefs.chosenEnvironment(context) != env {
			t.Errorf("%q gives %q, want %q", env, label, want)
		}
	}
	if env, _ := m.prefs.environment("acme-prod"); env != envProduction {
		t.Errorf("another context became %q", env)
	}
}

func TestDeletingInProductionNeedsTheName(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	pod := fakePods()[0]
	typed := func() bool { _, ok := m.ui.Lookup("confirm-name"); return ok }
	ask := func() {
		t.Helper()
		m.runTool("kill", pod)
		m.until(t, "the question", func() bool { b, _ := m.ui.Bounds("confirm-do"); return b.H > 0 })
	}

	ask()
	if typed() {
		t.Error("asks for the name although the option is off")
	}
	m.close("confirm")
	m.prefs.set(typeToDeleteKey, "true")
	m.prefs.setEnvironment("acme-prod", envDev)
	ask()
	if typed() {
		t.Error("asks for the name in development")
	}
	m.close("confirm")

	m.prefs.setEnvironment("acme-prod", guessEnvironment)
	ask()
	disabled := func() bool { w, _ := m.ui.Lookup("confirm-do"); return w.Disabled }
	if !typed() || !disabled() || m.ui.Focused() != "confirm-name" {
		t.Fatalf("field %v, button disabled %v, focus on %q", typed(), disabled(), m.ui.Focused())
	}
	m.ui.TextInput(pod.Name[:5])
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	settle := func() {
		t.Helper()
		frames := 0
		m.until(t, "a few frames", func() bool { frames++; return frames > 4 })
	}
	settle()
	if !disabled() || !m.isOpen("confirm") {
		t.Error("a part of the name is enough")
	}
	m.ui.TextInput(pod.Name[5:])
	m.until(t, "the button", func() bool { return !disabled() })
	_ = m.ui.Focus("confirm-do")
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	m.until(t, "the dialog to close", func() bool { return !m.isOpen("confirm") })
	if !b.has("delete acme-prod default/" + pod.Name) {
		t.Errorf("calls %q", b.calls)
	}
}

func TestEnterSubmitsADialogOnce(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the context", func() bool { return m.context == "acme-prod" })

	m.newPin()
	m.until(t, "the name", func() bool { return len(m.dirty) == 0 && m.ui.Focus("pin-name") == nil })
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	m.ui.Flush()
	if got := len(m.prefs.pins()); got != 1 || m.isOpen("pin") {
		t.Errorf("%d pins, want 1; still open: %v", got, m.isOpen("pin"))
	}

	done := 0
	m.openScale(workload{kind: "Deployment", name: "api", namespace: "default", total: 2}, func() { done++ })
	m.until(t, "the field", func() bool { return len(m.dirty) == 0 && m.ui.Focus("scale-count") == nil })
	_ = m.ui.SetSelection("scale-count", 0, 100)
	m.ui.TextInput("1")
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	m.until(t, "one replica", func() bool { return done > 0 })
	settled := time.Now().Add(50 * time.Millisecond) // a second call would run at the same time
	m.until(t, "other calls", func() bool { return time.Now().After(settled) })
	if done != 1 {
		t.Errorf("scaled %d times, want once", done)
	}
}

func TestStoppingAWorkloadInProductionIsConfirmed(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the context", func() bool { return m.context == "acme-prod" })
	m.prefs.set(typeToDeleteKey, "true")
	done := 0
	scale := func(to string) {
		t.Helper()
		m.openScale(workload{kind: "Deployment", name: "api", namespace: "default", total: 2}, func() { done++ })
		m.until(t, "the field", func() bool { return len(m.dirty) == 0 && m.ui.Focus("scale-count") == nil })
		_ = m.ui.SetSelection("scale-count", 0, 100)
		m.ui.TextInput(to)
		m.until(t, "the button", func() bool { return len(m.dirty) == 0 && m.ui.Focus("scale-do") == nil })
		press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	}

	scale("1")
	m.until(t, "one replica", func() bool { return done == 1 })
	if m.isOpen("confirm") || !b.has("scale acme-prod Deployment default/api to 1") {
		t.Errorf("calls %q", b.calls)
	}

	scale("0")
	m.until(t, "the question", func() bool { return m.isOpen("confirm") && m.ui.Focused() == "confirm-name" })
	if m.isOpen("scale") || b.has("scale acme-prod Deployment default/api to 0") {
		t.Fatalf("calls %q before the answer", b.calls)
	}
	m.ui.TextInput("api")
	m.until(t, "the button", func() bool { w, _ := m.ui.Lookup("confirm-do"); return len(m.dirty) == 0 && !w.Disabled })
	_ = m.ui.Focus("confirm-do")
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	m.until(t, "no replicas", func() bool { return done == 2 })
	if m.isOpen("confirm") || !b.has("scale acme-prod Deployment default/api to 0") {
		t.Errorf("calls %q", b.calls)
	}

	m.prefs.setEnvironment("acme-prod", envDev)
	scale("0")
	m.until(t, "no replicas in development", func() bool { return done == 3 })
}

func TestUploadingToProductionIsConfirmed(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the context", func() bool { return m.context == "acme-prod" })
	const call = "upload acme-prod default/api-1 app /home/me/a.txt to /tmp/"
	f := m.openFiles("default", "api-1", "app", []string{"app"})
	f.upload = true
	f.local.Set("/home/me/a.txt")

	m.switching = true
	f.copy()
	if m.switching = false; f.running || m.isOpen("confirm") {
		t.Fatal("uploads during a context switch")
	}
	f.copy()
	if !m.isOpen("confirm") || f.running {
		t.Fatal("uploads without asking")
	}
	m.until(t, "the question", func() bool { return len(m.dirty) == 0 && m.ui.Focus("confirm-do") == nil })
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	m.until(t, "the upload", func() bool { return len(f.done) == 1 })
	if !b.has(call) || m.isOpen("confirm") || !m.isOpen(filesID) {
		t.Errorf("calls %q", b.calls)
	}

	m.prefs.setEnvironment("acme-prod", envDev)
	f.copy()
	m.until(t, "the upload in development", func() bool { return len(f.done) == 2 })
}

func TestAConfirmationStaysOpenWhileItRuns(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the context", func() bool { return m.context == "acme-prod" })
	answer := make(chan struct{})
	m.confirm(confirmation{title: "Delete pod", name: "api", run: func(string, bool) (string, error) {
		<-answer
		return "deleted", nil
	}})
	m.until(t, "the button", func() bool { return len(m.dirty) == 0 && m.ui.Focus("confirm-do") == nil })
	press(t, m.win, fluidui.KeyEnter, fluidui.Modifiers{})
	frames := 0
	m.until(t, "the action to start", func() bool { frames++; return frames > 4 && len(m.dirty) == 0 })
	press(t, m.win, fluidui.KeyEscape, fluidui.Modifiers{})
	frames = 0
	m.until(t, "a few frames", func() bool { frames++; return frames > 4 })
	if !m.isOpen("confirm") {
		t.Error("Escape closed it while the action ran")
	}
	close(answer)
	m.until(t, "the dialog to close", func() bool { return !m.isOpen("confirm") })

	m.confirm(confirmation{title: "Delete pod", name: "api"})
	m.until(t, "the dialog", func() bool { return len(m.dirty) == 0 })
	press(t, m.win, fluidui.KeyEscape, fluidui.Modifiers{})
	m.until(t, "Escape to close it", func() bool { return !m.isOpen("confirm") })
}
