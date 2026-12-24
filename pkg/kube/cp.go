package kube

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

// CopyToPodOptions configures a local-to-container file or directory transfer.
type CopyToPodOptions struct {
	Namespace     string
	PodName       string
	ContainerName string
	LocalPath     string
	RemotePath    string
}

// CopyFromPodOptions configures a container-to-local file or directory transfer.
type CopyFromPodOptions struct {
	Namespace     string
	PodName       string
	ContainerName string
	RemotePath    string
	LocalPath     string
}

// CopyTransferResult reports metadata about a completed file transfer.
type CopyTransferResult struct {
	LocalPath        string
	RemotePath       string
	BytesTransferred int64
	FilesCount       int
	SkippedLinks     int // counted for uploads only
	DurationMs       int64
}

// ContainerFileEntry represents one item returned by ListContainerFiles.
type ContainerFileEntry struct {
	Name        string
	Path        string
	IsDir       bool
	Size        string
	Permissions string
	Modified    string
}

func resolveContainerName(ctx context.Context, clientset kubernetes.Interface, namespace, podName, containerName string) (string, error) {
	if containerName != "" {
		return containerName, nil
	}
	pod, err := clientset.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("failed to resolve container for pod %s/%s: %w", namespace, podName, err)
	}
	if len(pod.Spec.Containers) == 0 {
		return "", fmt.Errorf("pod %s/%s has no containers", namespace, podName)
	}
	return DefaultContainer(pod), nil
}

// DefaultContainer returns the container to open when none is chosen: the one the pod names for that, as
// kubectl does, or else the first. It is empty for a pod without containers.
func DefaultContainer(pod *corev1.Pod) string {
	named := pod.Annotations["kubectl.kubernetes.io/default-container"]
	for _, c := range pod.Spec.Containers {
		if c.Name == named {
			return named
		}
	}
	if len(pod.Spec.Containers) == 0 {
		return ""
	}
	return pod.Spec.Containers[0].Name
}

func runExecCommand(
	ctx context.Context,
	clientset kubernetes.Interface,
	restConfig *rest.Config,
	namespace, podName, containerName string,
	cmd []string,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
) error {
	streamConfig := rest.CopyConfig(restConfig)
	streamConfig.Timeout = 0

	req := clientset.CoreV1().RESTClient().Post().
		Resource("pods").
		Namespace(namespace).
		Name(podName).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: containerName,
			Command:   cmd,
			Stdin:     stdin != nil,
			Stdout:    stdout != nil,
			Stderr:    stderr != nil,
			TTY:       false,
		}, scheme.ParameterCodec)

	executor, err := remotecommand.NewSPDYExecutor(streamConfig, "POST", req.URL())
	if err != nil {
		return fmt.Errorf("failed to create SPDY executor: %w", err)
	}

	return executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdin:  stdin,
		Stdout: stdout,
		Stderr: stderr,
		Tty:    false,
	})
}

// isTarNotFound reports whether the container has no tar binary. A missing remote file must not
// match: tar reports that as "tar: x: Cannot stat: No such file or directory".
func isTarNotFound(err error, stderr string) bool {
	combined := strings.ToLower(stderr)
	if err != nil {
		combined += " " + strings.ToLower(err.Error())
	}
	return strings.Contains(combined, "executable file not found") || // runc
		strings.Contains(combined, "executable file `tar` not found") || // crun
		strings.Contains(combined, "exit code 127") ||
		strings.Contains(combined, "exit status 127")
}

// makeTarFromLocalPath writes a tar archive of localPath to w.
// When targetName is non-empty, the file or folder is called that in the archive.
// It returns the bytes and files written, and how many links inside a folder were left out.
func makeTarFromLocalPath(localPath string, targetName string, w io.Writer) (int64, int, int, error) {
	// A linked folder would otherwise be left out as a link itself
	localPath, err := filepath.EvalSymlinks(localPath)
	if err != nil {
		return 0, 0, 0, err
	}
	info, err := os.Stat(localPath)
	if err != nil {
		return 0, 0, 0, err
	}

	tw := tar.NewWriter(w)
	defer tw.Close()

	var totalBytes int64
	var filesCount, skippedLinks int

	if !info.IsDir() {
		name := targetName
		if name == "" {
			name = filepath.Base(localPath)
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return 0, 0, 0, err
		}
		header.Name = path.Clean(name)
		if err := tw.WriteHeader(header); err != nil {
			return 0, 0, 0, err
		}
		f, err := os.Open(localPath)
		if err != nil {
			return 0, 0, 0, err
		}
		n, copyErr := io.Copy(tw, f)
		_ = f.Close()
		if copyErr != nil {
			return 0, 0, 0, copyErr
		}
		return n, 1, 0, tw.Close()
	}

	baseDir := filepath.Dir(filepath.Clean(localPath))
	walkErr := filepath.WalkDir(localPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		// Links are not followed: they can loop or lead out of the folder
		if fi.Mode()&os.ModeSymlink != 0 {
			skippedLinks++
			return nil
		}
		rel, err := filepath.Rel(baseDir, p)
		if err != nil {
			return err
		}
		tarName := filepath.ToSlash(rel)
		if targetName != "" {
			origBase := filepath.Base(filepath.Clean(localPath))
			if tarName == origBase {
				tarName = targetName
			} else if strings.HasPrefix(tarName, origBase+"/") {
				tarName = targetName + tarName[len(origBase):]
			}
		}

		header, err := tar.FileInfoHeader(fi, "")
		if err != nil {
			return err
		}
		header.Name = path.Clean(tarName)
		if fi.IsDir() && !strings.HasSuffix(header.Name, "/") {
			header.Name += "/"
		}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if fi.Mode().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			n, copyErr := io.Copy(tw, f)
			_ = f.Close()
			if copyErr != nil {
				return copyErr
			}
			totalBytes += n
			filesCount++
		}
		return nil
	})
	if walkErr != nil {
		return totalBytes, filesCount, skippedLinks, walkErr
	}
	if err := tw.Close(); err != nil {
		return totalBytes, filesCount, skippedLinks, err
	}
	return totalBytes, filesCount, skippedLinks, nil
}

// sanitizeTarEntryPath prevents zip-slip / tar path traversal outside destDir.
func sanitizeTarEntryPath(destDir, entryName string) (string, error) {
	cleaned := path.Clean("/" + strings.ReplaceAll(entryName, "\\", "/"))
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "" || cleaned == "." {
		return destDir, nil
	}
	target := filepath.Join(destDir, filepath.FromSlash(cleaned))
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return "", err
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	if absTarget != absDest && !strings.HasPrefix(absTarget, absDest+string(filepath.Separator)) {
		return "", fmt.Errorf("unsafe tar archive path %q escapes destination", entryName)
	}
	return target, nil
}

// writeLocalFile writes to a temporary file next to target and renames it into place on success,
// so a failed transfer never damages a file that already exists there. It returns the file size.
func writeLocalFile(target string, mode os.FileMode, write func(io.Writer) error) (int64, error) {
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		target = resolved
	}
	tmp := filepath.Join(filepath.Dir(target), fmt.Sprintf(".kermitt-%d.tmp", time.Now().UnixNano()))
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.Remove(tmp) }() // no-op once renamed

	writeErr := write(f)
	info, statErr := f.Stat()
	closeErr := f.Close()
	if err := errors.Join(writeErr, statErr, closeErr); err != nil {
		return 0, err
	}
	if existing, err := os.Stat(target); err == nil {
		if err := os.Chmod(tmp, existing.Mode().Perm()); err != nil {
			return 0, err
		}
	}
	return info.Size(), os.Rename(tmp, target)
}

// extractTarToLocalPath extracts a tar stream from r to localPath.
// If the tar contains a single regular file and localPath does not exist as a directory,
// it writes directly to localPath. Otherwise it extracts into localPath as a directory.
func extractTarToLocalPath(r io.Reader, localPath string) (int64, int, error) {
	tr := tar.NewReader(r)
	writeEntry := func(w io.Writer) error {
		_, err := io.Copy(w, tr)
		return err
	}

	destStat, destErr := os.Stat(localPath)
	destIsExistingDir := destErr == nil && destStat.IsDir()

	var totalBytes int64
	var filesCount int
	var firstEntryHandled bool

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return totalBytes, filesCount, fmt.Errorf("failed reading tar stream: %w", err)
		}

		if hdr.Typeflag == tar.TypeXHeader || hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeGNULongName || hdr.Typeflag == tar.TypeGNULongLink {
			continue
		}
		// Links and special files are skipped before anything is created on disk for them
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeDir {
			continue
		}

		// Fast path: single file downloaded to explicit destination file path
		if !firstEntryHandled && !destIsExistingDir && hdr.Typeflag == tar.TypeReg {
			firstEntryHandled = true
			if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
				return totalBytes, filesCount, err
			}
			n, err := writeLocalFile(localPath, os.FileMode(hdr.Mode)&0o777|0o600, writeEntry)
			if err != nil {
				return totalBytes, filesCount, err
			}
			totalBytes += n
			filesCount++
			continue
		}

		firstEntryHandled = true
		if err := os.MkdirAll(localPath, 0o755); err != nil {
			return totalBytes, filesCount, err
		}

		targetPath, err := sanitizeTarEntryPath(localPath, hdr.Name)
		if err != nil {
			return totalBytes, filesCount, err
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return totalBytes, filesCount, err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return totalBytes, filesCount, err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			n, err := writeLocalFile(targetPath, mode, writeEntry)
			if err != nil {
				return totalBytes, filesCount, err
			}
			totalBytes += n
			filesCount++
		}
	}

	return totalBytes, filesCount, nil
}

// CopyToPod uploads a local file or directory into a running pod container via SPDY exec + tar.
func CopyToPod(
	ctx context.Context,
	clientset kubernetes.Interface,
	restConfig *rest.Config,
	opts CopyToPodOptions,
) (*CopyTransferResult, error) {
	if clientset == nil || restConfig == nil {
		return nil, fmt.Errorf("kubernetes client is not initialized")
	}
	if opts.Namespace == "" || opts.PodName == "" {
		return nil, fmt.Errorf("namespace and podName are required")
	}
	if strings.TrimSpace(opts.LocalPath) == "" {
		return nil, fmt.Errorf("localPath is required")
	}
	if strings.TrimSpace(opts.RemotePath) == "" {
		return nil, fmt.Errorf("remotePath is required")
	}

	start := time.Now()
	info, err := os.Stat(opts.LocalPath)
	if err != nil {
		return nil, fmt.Errorf("local path %q not accessible: %w", opts.LocalPath, err)
	}

	containerName, err := resolveContainerName(ctx, clientset, opts.Namespace, opts.PodName, opts.ContainerName)
	if err != nil {
		return nil, err
	}

	rawRemote := strings.TrimSpace(opts.RemotePath)
	var remoteDir string
	targetName := filepath.Base(filepath.Clean(opts.LocalPath))

	if !strings.HasSuffix(rawRemote, "/") {
		cleanedRemote := path.Clean(rawRemote)
		if !info.IsDir() {
			remoteDir = path.Dir(cleanedRemote)
			targetName = path.Base(cleanedRemote)
		} else {
			remoteDir = cleanedRemote
		}
	} else {
		remoteDir = path.Clean(rawRemote)
	}
	if remoteDir == "" || remoteDir == "." {
		remoteDir = "/"
	}

	pr, pw := io.Pipe()
	var bytesWritten int64
	var filesCount, skippedLinks int
	var tarErr error
	tarDone := make(chan struct{})
	go func() {
		defer close(tarDone)
		bytesWritten, filesCount, skippedLinks, tarErr = makeTarFromLocalPath(opts.LocalPath, targetName, pw)
		_ = pw.CloseWithError(tarErr)
	}()

	var stderrBuf bytes.Buffer
	var stdoutBuf bytes.Buffer
	execErr := runExecCommand(
		ctx,
		clientset,
		restConfig,
		opts.Namespace,
		opts.PodName,
		containerName,
		[]string{"tar", "-xf", "-", "-C", remoteDir},
		pr,
		&stdoutBuf,
		&stderrBuf,
	)
	_ = pr.Close()
	<-tarDone

	// Fallback to `sh -c 'cat > "$1"'` for single files if container lacks `tar`
	if execErr != nil && !info.IsDir() && isTarNotFound(execErr, stderrBuf.String()) {
		slog.Info("[CP] Container missing tar binary; falling back to sh cat upload", "pod", opts.PodName, "container", containerName)
		f, openErr := os.Open(opts.LocalPath)
		if openErr != nil {
			return nil, openErr
		}
		defer f.Close()

		destFile := rawRemote
		if strings.HasSuffix(rawRemote, "/") {
			destFile = path.Join(rawRemote, filepath.Base(opts.LocalPath))
		}
		var fbStderr bytes.Buffer
		fbErr := runExecCommand(
			ctx,
			clientset,
			restConfig,
			opts.Namespace,
			opts.PodName,
			containerName,
			[]string{"sh", "-c", `cat > "$1"`, "--", destFile},
			f,
			io.Discard,
			&fbStderr,
		)
		if fbErr != nil {
			detail := strings.TrimSpace(fbStderr.String())
			if detail != "" {
				return nil, fmt.Errorf("upload failed: %s (%w)", detail, fbErr)
			}
			return nil, fmt.Errorf("upload failed: %w", fbErr)
		}
		return &CopyTransferResult{
			LocalPath:        opts.LocalPath,
			RemotePath:       destFile,
			BytesTransferred: info.Size(),
			FilesCount:       1,
			DurationMs:       time.Since(start).Milliseconds(),
		}, nil
	}

	// A closed pipe only means the container stopped reading; execErr holds the reason
	if tarErr != nil && !errors.Is(tarErr, io.ErrClosedPipe) {
		return nil, fmt.Errorf("failed archiving local path: %w", tarErr)
	}
	if execErr != nil {
		detail := strings.TrimSpace(stderrBuf.String())
		if detail != "" {
			return nil, fmt.Errorf("copy to pod failed: %s", detail)
		}
		return nil, fmt.Errorf("copy to pod failed: %w", execErr)
	}

	return &CopyTransferResult{
		LocalPath:        opts.LocalPath,
		RemotePath:       opts.RemotePath,
		BytesTransferred: bytesWritten,
		FilesCount:       filesCount,
		SkippedLinks:     skippedLinks,
		DurationMs:       time.Since(start).Milliseconds(),
	}, nil
}

// CopyFromPod downloads a file or directory from a running pod container to local disk via SPDY exec + tar.
func CopyFromPod(
	ctx context.Context,
	clientset kubernetes.Interface,
	restConfig *rest.Config,
	opts CopyFromPodOptions,
) (*CopyTransferResult, error) {
	if clientset == nil || restConfig == nil {
		return nil, fmt.Errorf("kubernetes client is not initialized")
	}
	if opts.Namespace == "" || opts.PodName == "" {
		return nil, fmt.Errorf("namespace and podName are required")
	}
	if strings.TrimSpace(opts.RemotePath) == "" {
		return nil, fmt.Errorf("remotePath is required")
	}
	if strings.TrimSpace(opts.LocalPath) == "" {
		return nil, fmt.Errorf("localPath is required")
	}

	start := time.Now()
	containerName, err := resolveContainerName(ctx, clientset, opts.Namespace, opts.PodName, opts.ContainerName)
	if err != nil {
		return nil, err
	}

	cleanedRemote := path.Clean(strings.TrimSpace(opts.RemotePath))
	remoteDir := path.Dir(cleanedRemote)
	remoteBase := path.Base(cleanedRemote)
	if cleanedRemote == "/" {
		remoteDir = "/"
		remoteBase = "."
	}

	var totalBytes int64
	var filesCount int
	var stderrBuf bytes.Buffer
	download := func(tarFlags string) (execErr, extractErr error) {
		pr, pw := io.Pipe()
		extractDone := make(chan struct{})
		go func() {
			defer close(extractDone)
			totalBytes, filesCount, extractErr = extractTarToLocalPath(pr, opts.LocalPath)
			// Drain any trailing bytes so SPDY writer never blocks
			_, _ = io.Copy(io.Discard, pr)
		}()

		stderrBuf.Reset()
		execErr = runExecCommand(
			ctx,
			clientset,
			restConfig,
			opts.Namespace,
			opts.PodName,
			containerName,
			[]string{"tar", tarFlags, "-", "-C", remoteDir, remoteBase},
			nil,
			pw,
			&stderrBuf,
		)
		_ = pw.Close()
		<-extractDone
		return execErr, extractErr
	}

	execErr, extractErr := download("cf")
	if execErr == nil && extractErr == nil && filesCount == 0 {
		// The path is probably a symlink, as every mounted ConfigMap or Secret file is. Links are not
		// followed up front: a dangling one fails a whole directory, and a loop inflates it endlessly.
		execErr, extractErr = download("chf")
	}

	// Fallback to `cat <remotePath>` if container lacks `tar`
	if execErr != nil && isTarNotFound(execErr, stderrBuf.String()) {
		slog.Info("[CP] Container missing tar binary; falling back to cat download", "pod", opts.PodName, "container", containerName)
		if err := os.MkdirAll(filepath.Dir(opts.LocalPath), 0o755); err != nil {
			return nil, err
		}
		var fbStderr bytes.Buffer
		size, err := writeLocalFile(opts.LocalPath, 0o644, func(w io.Writer) error {
			return runExecCommand(
				ctx,
				clientset,
				restConfig,
				opts.Namespace,
				opts.PodName,
				containerName,
				[]string{"cat", cleanedRemote},
				nil,
				w,
				&fbStderr,
			)
		})
		if err != nil {
			detail := strings.TrimSpace(fbStderr.String())
			if detail != "" {
				return nil, fmt.Errorf("download failed: %s", detail)
			}
			return nil, fmt.Errorf("download failed: %w", err)
		}
		return &CopyTransferResult{
			LocalPath:        opts.LocalPath,
			RemotePath:       cleanedRemote,
			BytesTransferred: size,
			FilesCount:       1,
			DurationMs:       time.Since(start).Milliseconds(),
		}, nil
	}

	if execErr != nil {
		detail := strings.TrimSpace(stderrBuf.String())
		if detail != "" {
			return nil, fmt.Errorf("copy from pod failed: %s", detail)
		}
		return nil, fmt.Errorf("copy from pod failed: %w", execErr)
	}
	if extractErr != nil {
		return nil, fmt.Errorf("failed extracting downloaded files: %w", extractErr)
	}
	if filesCount == 0 {
		return nil, fmt.Errorf("no files found at %s", cleanedRemote)
	}

	return &CopyTransferResult{
		LocalPath:        opts.LocalPath,
		RemotePath:       cleanedRemote,
		BytesTransferred: totalBytes,
		FilesCount:       filesCount,
		DurationMs:       time.Since(start).Milliseconds(),
	}, nil
}

// ListContainerFiles runs `ls -la` inside a container directory and returns parsed entries.
func ListContainerFiles(
	ctx context.Context,
	clientset kubernetes.Interface,
	restConfig *rest.Config,
	namespace, podName, containerName, dirPath string,
) ([]ContainerFileEntry, error) {
	if clientset == nil || restConfig == nil {
		return nil, fmt.Errorf("kubernetes client is not initialized")
	}
	if dirPath == "" {
		dirPath = "/"
	}
	cleanedDir := path.Clean(dirPath)
	// The trailing slash makes ls list the folder behind a link instead of the link itself
	lsTarget := strings.TrimSuffix(cleanedDir, "/") + "/"
	resolvedContainer, err := resolveContainerName(ctx, clientset, namespace, podName, containerName)
	if err != nil {
		return nil, err
	}

	var stdoutBuf, stderrBuf bytes.Buffer
	execErr := runExecCommand(
		ctx,
		clientset,
		restConfig,
		namespace,
		podName,
		resolvedContainer,
		[]string{"ls", "-la", lsTarget},
		nil,
		&stdoutBuf,
		&stderrBuf,
	)
	if execErr != nil {
		detail := strings.TrimSpace(stderrBuf.String())
		if detail != "" {
			return nil, fmt.Errorf("failed listing %s: %s", cleanedDir, detail)
		}
		return nil, fmt.Errorf("failed listing %s: %w", cleanedDir, execErr)
	}

	entries := parseLsOutput(stdoutBuf.String(), cleanedDir)
	if slices.ContainsFunc(entries, isSymlink) {
		// -L follows links and -p ends folder names with a slash. ls also fails when any link is broken,
		// but still lists the others, so the error is ignored.
		var followed bytes.Buffer
		_ = runExecCommand(ctx, clientset, restConfig, namespace, podName, resolvedContainer,
			[]string{"ls", "-1aLp", lsTarget}, nil, &followed, io.Discard)
		markLinkedDirs(entries, followed.String())
	}
	sortFileEntries(entries)
	return entries, nil
}

func isSymlink(e ContainerFileEntry) bool {
	return strings.HasPrefix(e.Permissions, "l")
}

// markLinkedDirs marks the links that lead to folders, given the output of `ls -1aLp`.
func markLinkedDirs(entries []ContainerFileEntry, followed string) {
	names := strings.Split(followed, "\n")
	for i := range entries {
		if isSymlink(entries[i]) && slices.Contains(names, entries[i].Name+"/") {
			entries[i].IsDir = true
		}
	}
}

// sortFileEntries sorts folders first, then alphabetically.
func sortFileEntries(entries []ContainerFileEntry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return entries[i].Name < entries[j].Name
	})
}

// parseLsOutput parses GNU/BusyBox `ls -la` lines into structured ContainerFileEntry records.
func parseLsOutput(output, baseDir string) []ContainerFileEntry {
	lines := strings.Split(output, "\n")
	entries := make([]ContainerFileEntry, 0, len(lines))

	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		if line == "" || strings.HasPrefix(line, "total ") {
			continue
		}
		fields := strings.Fields(line)
		// Standard ls -la has at least 9 fields: perms links owner group size mon day time/year name...
		if len(fields) < 9 {
			continue
		}
		perms := fields[0]
		if len(perms) < 1 {
			continue
		}
		size := fields[4]
		modified := strings.Join(fields[5:8], " ")
		// The name is the rest of the line after one space, because it can hold spaces itself
		name := line
		for range 8 {
			_, name, _ = strings.Cut(strings.TrimLeft(name, " "), " ")
		}
		// Handle symlink display "foo -> /bar"
		if perms[0] == 'l' {
			name, _, _ = strings.Cut(name, " -> ")
		}
		if name == "." || name == ".." {
			continue
		}
		isDir := perms[0] == 'd'
		fullPath := path.Join(baseDir, name)
		entries = append(entries, ContainerFileEntry{
			Name:        name,
			Path:        fullPath,
			IsDir:       isDir,
			Size:        size,
			Permissions: perms,
			Modified:    modified,
		})
	}

	return entries
}
