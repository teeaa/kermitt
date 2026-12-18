package kube

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestTarRoundTripSingleFile(t *testing.T) {
	tmpDir := t.TempDir()
	srcFile := filepath.Join(tmpDir, "config.yaml")
	content := []byte("apiVersion: v1\nkind: ConfigMap\n")
	if err := os.WriteFile(srcFile, content, 0o644); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	written, count, err := makeTarFromLocalPath(srcFile, "renamed.yaml", &buf)
	if err != nil {
		t.Fatalf("makeTarFromLocalPath failed: %v", err)
	}
	if count != 1 || written != int64(len(content)) {
		t.Fatalf("unexpected tar metrics: written=%d count=%d", written, count)
	}

	destFile := filepath.Join(tmpDir, "out", "downloaded.yaml")
	extracted, extCount, err := extractTarToLocalPath(&buf, destFile)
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

func TestSanitizeTarEntryPathBlocksTraversal(t *testing.T) {
	dest := t.TempDir()
	got, err := sanitizeTarEntryPath(dest, "../../etc/passwd")
	if err != nil {
		t.Fatalf("unexpected error for normalized path: %v", err)
	}
	want := filepath.Join(dest, "etc", "passwd")
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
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
