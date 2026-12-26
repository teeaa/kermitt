package kube

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	utilexec "k8s.io/client-go/util/exec"
	"k8s.io/streaming/pkg/httpstream"
	"k8s.io/streaming/pkg/httpstream/spdy"
)

func TestTarRoundTripSingleFile(t *testing.T) {
	tmpDir := t.TempDir()
	srcFile := filepath.Join(tmpDir, "config.yaml")
	content := []byte("apiVersion: v1\nkind: ConfigMap\n")
	if err := os.WriteFile(srcFile, content, 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	written, count, _, err := makeTarFromLocalPath(srcFile, "renamed.yaml", &buf)
	if err != nil {
		t.Fatalf("makeTarFromLocalPath failed: %v", err)
	}
	if count != 1 || written != int64(len(content)) {
		t.Fatalf("unexpected tar metrics: written=%d count=%d", written, count)
	}

	destFile := filepath.Join(tmpDir, "out", "downloaded.yaml")
	extracted, extCount, _, err := extractTarToLocalPath(&buf, destFile)
	if err != nil {
		t.Fatalf("extractTarToLocalPath failed: %v", err)
	}
	if extCount != 1 || extracted != int64(len(content)) {
		t.Fatalf("unexpected extract metrics: extracted=%d count=%d", extracted, extCount)
	}

	got, err := os.ReadFile(destFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("content mismatch: got %q, want %q", got, content)
	}
}

func TestTarEntryNameStaysInside(t *testing.T) {
	for entry, want := range map[string]string{
		"../../etc/passwd": filepath.Join("etc", "passwd"), "/etc/passwd": filepath.Join("etc", "passwd"),
		`..\\..\\x`: "x", "./": ".", "logs/": "logs",
	} {
		if got := tarEntryName(entry); got != want {
			t.Errorf("tarEntryName(%q) = %q, want %q", entry, got, want)
		}
	}
}

func writeTar(t *testing.T, headers ...tar.Header) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, h := range headers {
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len("from pod"))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			_, _ = io.WriteString(tw, "from pod")
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

// Links that are already in the folder on this computer must not lead a download out of it.
func TestExtractTarDoesNotFollowLinksOut(t *testing.T) {
	outside, dest := t.TempDir(), t.TempDir()
	secret := filepath.Join(outside, "secret")
	writeTestFile(t, secret, "precious")
	for link, target := range map[string]string{"dir": outside, "file": secret} {
		if err := os.Symlink(target, filepath.Join(dest, link)); err != nil {
			t.Fatal(err)
		}
	}

	folder := tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755}
	if _, _, _, err := extractTarToLocalPath(writeTar(t, folder, tar.Header{Name: "./dir/secret", Typeflag: tar.TypeReg, Mode: 0o644}), dest); err == nil {
		t.Error("expected an error for a folder that is a link to somewhere else")
	}
	if _, files, _, err := extractTarToLocalPath(writeTar(t, folder, tar.Header{Name: "./file", Typeflag: tar.TypeReg, Mode: 0o644}), dest); err != nil || files != 1 {
		t.Errorf("got %d files, %v", files, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "file")); string(got) != "from pod" {
		t.Errorf("the link was not replaced: %q", got)
	}
	if got, _ := os.ReadFile(secret); string(got) != "precious" {
		t.Errorf("a file outside the folder was changed to %q", got)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Errorf("files were written outside the folder: %v", entries)
	}
}

func TestParseLsOutput(t *testing.T) {
	sample := `total 24
drwxr-xr-x 1 root root 4096 Dec 16 10:00 .
drwxr-xr-x 1 root root 4096 Dec 16 10:00 ..
drwxr-xr-x 2 root root 4096 Dec 16 09:30 logs
-rw-r--r-- 1 app  app  1024 Dec 16 09:45 app.sqlite
lrwxrwxrwx 1 root root   11 Dec 16 09:00 latest.log -> logs/a.log
`
	entries := parseLsOutput(sample, "/app")
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d: %+v", len(entries), entries)
	}
	if !entries[0].IsDir || entries[0].Name != "logs" || entries[0].Path != "/app/logs" {
		t.Fatalf("expected first entry to be dir logs, got %+v", entries[0])
	}
	if entries[1].Name != "app.sqlite" || entries[1].Size != "1024" {
		t.Fatalf("unexpected second entry: %+v", entries[1])
	}
	if entries[2].Name != "latest.log" || entries[2].Path != "/app/latest.log" {
		t.Fatalf("expected symlink target stripped, got %+v", entries[2])
	}
}

func TestParseLsOutput_DevicesAndISODates(t *testing.T) {
	for line, want := range map[string]ContainerFileEntry{
		"crw-rw-rw- 1 root root 1, 3 Dec 16 10:00 null":                     {Name: "null", Size: "1, 3", Modified: "Dec 16 10:00"},
		"brw-rw----    1 root     disk        8,   0 Dec 16 10:00 sda":      {Name: "sda", Size: "8, 0", Modified: "Dec 16 10:00"},
		"-rw-r--r-- 1 root root 12 2026-12-16 10:00 a b":                    {Name: "a b", Size: "12", Modified: "2026-12-16 10:00"},
		"crw-rw-rw- 1 root root 1, 3 2026-12-16 10:00 null":                 {Name: "null", Size: "1, 3", Modified: "2026-12-16 10:00"},
		"-rw-r--r-- 1 root root 12 2026-12-16 10:00:00.000000000 +0000 a b": {Name: "a b", Size: "12", Modified: "2026-12-16 10:00:00.000000000 +0000"},
	} {
		want.Path, want.Permissions = "/dev/"+want.Name, line[:10]
		if got := parseLsOutput(line, "/dev"); len(got) != 1 || got[0] != want {
			t.Errorf("%q gives %+v, want %+v", line, got, want)
		}
	}
}

// newExecServer serves the pod exec endpoint by handing each command to run, which returns its exit code.
func newExecServer(t *testing.T, run func(cmd []string, stdout, stderr io.Writer) int) (kubernetes.Interface, *rest.Config) {
	t.Helper()
	return newExecStreamServer(t, 3, func(cmd []string, streams map[string]httpstream.Stream) int { // error, stdout and stderr
		return run(cmd, streams[corev1.StreamTypeStdout], streams[corev1.StreamTypeStderr])
	})
}

// newExecStreamServer is newExecServer for commands that need other streams than stdout and stderr.
func newExecStreamServer(t *testing.T, streamCount int, run func(cmd []string, streams map[string]httpstream.Stream) int) (kubernetes.Interface, *rest.Config) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := httpstream.Handshake(r, w, []string{"v4.channel.k8s.io"}); err != nil {
			return
		}
		incoming := make(chan httpstream.Stream, streamCount)
		conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(s httpstream.Stream, _ <-chan struct{}) error {
			incoming <- s
			return nil
		})
		if conn == nil {
			return
		}
		defer conn.Close()
		streams := map[string]httpstream.Stream{}
		for range streamCount {
			select {
			case s := <-incoming:
				streams[s.Headers().Get(corev1.StreamType)] = s
			case <-time.After(5 * time.Second):
				return
			}
		}
		status := metav1.Status{Status: metav1.StatusSuccess}
		if code := run(r.URL.Query()["command"], streams); code != 0 {
			status = metav1.Status{
				Status: metav1.StatusFailure,
				Reason: "NonZeroExitCode",
				Details: &metav1.StatusDetails{Causes: []metav1.StatusCause{
					{Type: "ExitCode", Message: fmt.Sprint(code)},
				}},
			}
		}
		_ = json.NewEncoder(streams[corev1.StreamTypeError]).Encode(status)
		for _, s := range streams {
			_ = s.Close()
		}
		<-conn.CloseChan()
	}))
	t.Cleanup(srv.Close)
	cfg := &rest.Config{Host: srv.URL}
	clientset, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return clientset, cfg
}

func runLocally(cmd []string, stdout, stderr io.Writer) int {
	c := exec.Command(cmd[0], cmd[1:]...)
	c.Stdout, c.Stderr = stdout, stderr
	err := c.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	if err != nil {
		return 126
	}
	return 0
}

func runWithoutTar(cmd []string, stdout, stderr io.Writer) int {
	if cmd[0] == "tar" {
		_, _ = io.WriteString(stderr, `exec: "tar": executable file not found in $PATH`)
		return 127
	}
	return runLocally(cmd, stdout, stderr)
}

func runTruncatedTar(cmd []string, stdout, stderr io.Writer) int {
	var full bytes.Buffer
	runLocally(cmd, &full, stderr)
	_, _ = stdout.Write(full.Bytes()[:bytes.Index(full.Bytes(), []byte("from pod"))+4])
	return 0
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCopyFromPod(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar is not installed")
	}
	t.Setenv("COPYFILE_DISABLE", "1") // keeps macOS tar from adding "._" metadata files
	// Laid out like a mounted ConfigMap: app.yaml -> ..data/app.yaml, ..data -> ..2026
	remote := t.TempDir()
	writeTestFile(t, filepath.Join(remote, "..2026", "app.yaml"), "from pod")
	if err := os.Mkdir(filepath.Join(remote, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{"..data": "..2026", "app.yaml": "..data/app.yaml"} {
		if err := os.Symlink(target, filepath.Join(remote, link)); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name, remote string
		run          func([]string, io.Writer, io.Writer) int
		want         string // local content afterwards
		wantErr      bool
	}{
		{"regular file", "..2026/app.yaml", runLocally, "from pod", false},
		{"mounted config file", "app.yaml", runLocally, "from pod", false},
		{"no tar in container", "app.yaml", runWithoutTar, "from pod", false},
		{"missing remote file", "typo.yaml", runLocally, "precious", true},
		{"missing remote file, no tar", "typo.yaml", runWithoutTar, "precious", true},
		{"connection lost midway", "..2026/app.yaml", runTruncatedTar, "precious", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clientset, cfg := newExecServer(t, tc.run)
			dir := t.TempDir()
			local := filepath.Join(dir, "local.yaml")
			writeTestFile(t, local, "precious")

			res, err := CopyFromPod(context.Background(), clientset, cfg, CopyFromPodOptions{
				Namespace: "ns", PodName: "p", ContainerName: "c",
				RemotePath: filepath.Join(remote, tc.remote), LocalPath: local,
			})
			if (err != nil) != tc.wantErr {
				t.Fatalf("unexpected error: %v", err)
			}
			if err == nil && (res.FilesCount != 1 || res.BytesTransferred != int64(len(tc.want))) {
				t.Errorf("unexpected result: %+v", res)
			}
			got, readErr := os.ReadFile(local)
			if readErr != nil || string(got) != tc.want {
				t.Errorf("local file = %q (%v), want %q", got, readErr, tc.want)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 1 {
				t.Errorf("temporary files left behind: %v", entries)
			}
		})
	}

	t.Run("empty folder", func(t *testing.T) {
		clientset, cfg := newExecServer(t, runLocally)
		local := filepath.Join(t.TempDir(), "out")
		res, err := CopyFromPod(context.Background(), clientset, cfg, CopyFromPodOptions{
			Namespace: "ns", PodName: "p", ContainerName: "c", RemotePath: filepath.Join(remote, "empty"), LocalPath: local,
		})
		if err != nil || res.FilesCount != 0 {
			t.Fatalf("got %+v, %v", res, err)
		}
		if info, err := os.Stat(filepath.Join(local, "empty")); err != nil || !info.IsDir() {
			t.Errorf("the folder was not created: %v", err)
		}
	})

	t.Run("links in a folder are not followed", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(remote, "links"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("nowhere", filepath.Join(remote, "links", "broken")); err != nil {
			t.Fatal(err)
		}
		var runs atomic.Int32
		clientset, cfg := newExecServer(t, func(cmd []string, stdout, stderr io.Writer) int {
			runs.Add(1)
			return runLocally(cmd, stdout, stderr)
		})
		local := filepath.Join(t.TempDir(), "out")
		_, err := CopyFromPod(context.Background(), clientset, cfg, CopyFromPodOptions{
			Namespace: "ns", PodName: "p", ContainerName: "c", RemotePath: filepath.Join(remote, "links"), LocalPath: local,
		})
		if err != nil || runs.Load() != 1 {
			t.Errorf("ran %d commands, want 1 (%v)", runs.Load(), err)
		}
	})

	for name, run := range map[string]func([]string, io.Writer, io.Writer) int{"tar": runLocally, "no tar": runWithoutTar} {
		t.Run("into an existing folder, "+name, func(t *testing.T) {
			clientset, cfg := newExecServer(t, run)
			local := t.TempDir()
			_, err := CopyFromPod(context.Background(), clientset, cfg, CopyFromPodOptions{
				Namespace: "ns", PodName: "p", ContainerName: "c", RemotePath: filepath.Join(remote, "..2026", "app.yaml"), LocalPath: local,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(filepath.Join(local, "app.yaml")); string(got) != "from pod" {
				t.Errorf("got %q, %v", got, err)
			}
		})
	}

	t.Run("nothing to copy is an error", func(t *testing.T) {
		clientset, cfg := newExecServer(t, func(_ []string, stdout, _ io.Writer) int { // as for a socket
			_ = tar.NewWriter(stdout).Close()
			return 0
		})
		_, err := CopyFromPod(context.Background(), clientset, cfg, CopyFromPodOptions{
			Namespace: "ns", PodName: "p", ContainerName: "c", RemotePath: "/run/app.sock", LocalPath: filepath.Join(t.TempDir(), "out"),
		})
		if err == nil || !strings.Contains(err.Error(), "no files found") {
			t.Fatalf("expected a 'no files found' error, got %v", err)
		}
	})
}

func TestPathsThatLookLikeOptions(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar is not installed")
	}
	t.Setenv("COPYFILE_DISABLE", "1")
	remote := t.TempDir()
	writeTestFile(t, filepath.Join(remote, "-dir", "-report.log"), "from pod")
	if err := os.Symlink("-report.log", filepath.Join(remote, "-dir", "-link")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(remote, "-dir")) // where the commands run, so that relative paths work

	for name, run := range map[string]func([]string, io.Writer, io.Writer) int{"tar": runLocally, "cat": runWithoutTar} {
		for _, file := range []string{"-report.log", "-link"} {
			t.Run(name+file, func(t *testing.T) {
				clientset, cfg := newExecServer(t, run)
				local := filepath.Join(t.TempDir(), "local")
				_, err := CopyFromPod(context.Background(), clientset, cfg, CopyFromPodOptions{
					Namespace: "ns", PodName: "p", ContainerName: "c", RemotePath: file, LocalPath: local,
				})
				if err != nil {
					t.Fatal(err)
				}
				if got, err := os.ReadFile(local); string(got) != "from pod" {
					t.Errorf("got %q, %v", got, err)
				}
			})
		}
	}
	t.Run("ls", func(t *testing.T) {
		t.Chdir(remote)
		clientset, cfg := newExecServer(t, runLocally)
		entries, err := ListContainerFiles(context.Background(), clientset, cfg, "ns", "p", "c", "-dir")
		if err != nil || len(entries) != 2 {
			t.Errorf("got %v, %v", entries, err)
		}
	})
}

// The container has far more to send than the test could wait for.
func TestCopyFromPod_StopsWhenItCannotSave(t *testing.T) {
	endless := func(stdout io.Writer) int {
		chunk := make([]byte, 32<<10)
		for began := time.Now(); time.Since(began) < 20*time.Second; {
			if _, err := stdout.Write(chunk); err != nil {
				break
			}
		}
		return 0
	}
	for name, run := range map[string]func([]string, io.Writer, io.Writer) int{
		"tar": func(_ []string, stdout, _ io.Writer) int {
			_ = tar.NewWriter(stdout).WriteHeader(&tar.Header{Name: "big", Typeflag: tar.TypeReg, Mode: 0o644, Size: 1 << 40})
			return endless(stdout)
		},
		"cat": func(cmd []string, stdout, stderr io.Writer) int {
			if cmd[0] == "tar" {
				return runWithoutTar(cmd, stdout, stderr)
			}
			return endless(stdout)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			clientset, cfg := newExecServer(t, run)
			file := filepath.Join(t.TempDir(), "file")
			writeTestFile(t, file, "precious")
			began := time.Now()
			_, err := CopyFromPod(context.Background(), clientset, cfg, CopyFromPodOptions{
				Namespace: "ns", PodName: "p", ContainerName: "c", RemotePath: "/big", LocalPath: filepath.Join(file, "big"),
			})
			if err == nil || !strings.Contains(err.Error(), "failed saving") {
				t.Errorf("expected the reason it could not be saved, got %v", err)
			}
			if took := time.Since(began); took > 10*time.Second {
				t.Errorf("it took %v to stop", took)
			}
		})
	}
}

func TestIsTarNotFound(t *testing.T) {
	for stderr, want := range map[string]bool{
		`exec: "tar": executable file not found in $PATH`:                     true,
		"executable file `tar` not found in $PATH: No such file or directory": true,
		"tar: x: Cannot stat: No such file or directory":                      false,
		"tar: can't change directory to '/nope': No such file or directory":   false,
	} {
		if got := isTarNotFound(errors.New("command terminated with exit code 2"), stderr); got != want {
			t.Errorf("isTarNotFound(%q) = %t, want %t", stderr, got, want)
		}
	}
	if !isTarNotFound(errors.New("command terminated with exit code 127"), "") {
		t.Error("exit code 127 means the binary is missing")
	}
}

func TestCopyToPod_ReportsWhyTheContainerRefused(t *testing.T) {
	// error, stdin, stdout and stderr; tar gives up without reading its input
	clientset, cfg := newExecStreamServer(t, 4, func(_ []string, streams map[string]httpstream.Stream) int {
		_, _ = io.WriteString(streams[corev1.StreamTypeStderr], "tar: app.bin: Cannot open: Permission denied")
		return 2
	})
	local := filepath.Join(t.TempDir(), "app.bin")
	writeTestFile(t, local, strings.Repeat("x", 4<<20))

	_, err := CopyToPod(context.Background(), clientset, cfg, CopyToPodOptions{
		Namespace: "ns", PodName: "p", ContainerName: "c", LocalPath: local, RemotePath: "/etc/app.bin",
	})
	if err == nil || !strings.Contains(err.Error(), "Permission denied") {
		t.Fatalf("expected the container's reason, got %v", err)
	}
	if _, ok := errors.AsType[utilexec.ExitError](err); !ok {
		t.Errorf("the error of the command itself is lost: %v", err)
	}
}

func TestCopyToPod_LinkedFolder(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar is not installed")
	}
	local, remote := t.TempDir(), t.TempDir()
	writeTestFile(t, filepath.Join(local, "v2", "sub", "app.yaml"), "from laptop")
	for link, target := range map[string]string{"current": "v2", "v2/latest.yaml": "sub/app.yaml", "v2/loop": "."} {
		if err := os.Symlink(target, filepath.Join(local, link)); err != nil {
			t.Fatal(err)
		}
	}
	// error, stdin, stdout and stderr
	clientset, cfg := newExecStreamServer(t, 4, func(cmd []string, streams map[string]httpstream.Stream) int {
		c := exec.Command(cmd[0], cmd[1:]...)
		c.Stdin, c.Stderr = streams[corev1.StreamTypeStdin], streams[corev1.StreamTypeStderr]
		if c.Run() != nil {
			return 1
		}
		return 0
	})

	res, err := CopyToPod(context.Background(), clientset, cfg, CopyToPodOptions{
		Namespace: "ns", PodName: "p", ContainerName: "c", LocalPath: filepath.Join(local, "current"), RemotePath: remote,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.FilesCount != 1 || res.SkippedLinks != 2 {
		t.Errorf("expected 1 file and 2 skipped links, got %+v", res)
	}
	// It keeps the name that was picked, not the name of the folder behind the link
	if got, err := os.ReadFile(filepath.Join(remote, "current", "sub", "app.yaml")); string(got) != "from laptop" {
		t.Errorf("the folder's content did not arrive: %q, %v", got, err)
	}
}

func TestListContainerFiles_LinksAndSpaces(t *testing.T) {
	if _, err := exec.LookPath("ls"); err != nil {
		t.Skip("ls is not installed")
	}
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "real", "inside.txt"), "x")
	writeTestFile(t, filepath.Join(dir, "two  spaces -> odd.txt"), "x")
	for link, target := range map[string]string{"to-dir": "real", "to-file": "real/inside.txt", "broken": "nowhere"} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	clientset, cfg := newExecServer(t, runLocally)
	list := func(path string) string {
		entries, err := ListContainerFiles(context.Background(), clientset, cfg, "ns", "p", "c", path)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range entries {
			if e.IsDir {
				e.Name += "/"
			}
			names = append(names, e.Name)
		}
		return strings.Join(names, "|")
	}

	if got, want := list(dir), "real/|to-dir/|broken|to-file|two  spaces -> odd.txt"; got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := list(filepath.Join(dir, "to-dir")); got != "inside.txt" {
		t.Errorf("expected the linked folder's content, got %q", got)
	}
}

func TestResolveContainerName(t *testing.T) {
	client := fake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "p", Namespace: "ns", Annotations: map[string]string{"kubectl.kubernetes.io/default-container": "app"}},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "istio-proxy"}, {Name: "app"}}},
	})
	for chosen, want := range map[string]string{"": "app", "istio-proxy": "istio-proxy"} {
		if got, err := resolveContainerName(t.Context(), client, "ns", "p", chosen); err != nil || got != want {
			t.Errorf("chosen %q: got %q, %v, want %q", chosen, got, err, want)
		}
	}
}
