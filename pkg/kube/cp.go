package kube

import (
	"archive/tar"
	"bytes"
	"cmp"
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

// tarEntryName is the local name of an archive entry, relative to the folder it is extracted into.
func tarEntryName(name string) string {
	cleaned := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(name, "\\", "/")), "/")
	return cmp.Or(filepath.FromSlash(cleaned), ".")
}

// writeLocalFile writes to a temporary file next to name and renames it into place on success,
// so a failed transfer never damages a file that already exists there. It returns the file size.
// A link called name is replaced, not followed.
func writeLocalFile(root *os.Root, name string, mode os.FileMode, r io.Reader) (int64, error) {
	tmp := filepath.Join(filepath.Dir(name), fmt.Sprintf(".kermitt-%d.tmp", time.Now().UnixNano()))
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return 0, err
	}
	defer func() { _ = root.Remove(tmp) }() // no-op once renamed

	_, writeErr := io.Copy(f, r)
	info, statErr := f.Stat()
	closeErr := f.Close()
	if err := errors.Join(writeErr, statErr, closeErr); err != nil {
		return 0, err
	}
	if existing, err := root.Lstat(name); err == nil && existing.Mode().IsRegular() {
		if err := root.Chmod(tmp, existing.Mode().Perm()); err != nil {
			return 0, err
		}
	}
	return info.Size(), root.Rename(tmp, name)
}

// saveFile writes r to the file that the user chose. If that is a link, the file behind it is written.
func saveFile(localPath string, mode os.FileMode, r io.Reader) (int64, error) {
	if resolved, err := filepath.EvalSymlinks(localPath); err == nil {
		localPath = resolved
	}
	dir := filepath.Dir(localPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	return writeLocalFile(root, filepath.Base(localPath), mode, r)
}

// extractTarToLocalPath extracts a tar stream from r to localPath.
// If the tar contains a single regular file and localPath does not exist as a directory,
// it writes directly to localPath. Otherwise it extracts into localPath as a directory, and never outside
// it: a link there that leads out is an error.
// It returns the bytes and files written, and whether the archive has a folder.
func extractTarToLocalPath(r io.Reader, localPath string) (totalBytes int64, filesCount int, hasFolder bool, err error) {
	tr := tar.NewReader(r)
	destStat, destErr := os.Stat(localPath)
	destIsExistingDir := destErr == nil && destStat.IsDir()

	var root *os.Root // localPath as a directory
	defer func() {
		if root != nil {
			_ = root.Close()
		}
	}()

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return totalBytes, filesCount, hasFolder, nil
		}
		if err != nil {
			return totalBytes, filesCount, hasFolder, fmt.Errorf("failed reading tar stream: %w", err)
		}
		// Links and special files are skipped before anything is created on disk for them
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeDir {
			continue
		}

		// Fast path: single file downloaded to explicit destination file path
		if root == nil && filesCount == 0 && !destIsExistingDir && hdr.Typeflag == tar.TypeReg {
			n, err := saveFile(localPath, os.FileMode(hdr.Mode)&0o777|0o600, tr)
			if err != nil {
				return totalBytes, filesCount, hasFolder, err
			}
			totalBytes += n
			filesCount++
			continue
		}

		if root == nil {
			if err := os.MkdirAll(localPath, 0o755); err != nil {
				return totalBytes, filesCount, hasFolder, err
			}
			if root, err = os.OpenRoot(localPath); err != nil {
				return totalBytes, filesCount, hasFolder, err
			}
		}
		name := tarEntryName(hdr.Name)
		if hdr.Typeflag == tar.TypeDir {
			hasFolder = true
			if err := root.MkdirAll(name, 0o755); err != nil {
				return totalBytes, filesCount, hasFolder, err
			}
			continue
		}
		if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return totalBytes, filesCount, hasFolder, err
		}
		mode := os.FileMode(hdr.Mode) & 0o777
		if mode == 0 {
			mode = 0o644
		}
		n, err := writeLocalFile(root, name, mode, tr)
		if err != nil {
			return totalBytes, filesCount, hasFolder, err
		}
		totalBytes += n
		filesCount++
	}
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
			return nil, fmt.Errorf("copy to pod failed: %s (%w)", detail, execErr)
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
	member := "./" + remoteBase // or else tar takes a name that starts with a dash for an option

	var totalBytes int64
	var filesCount int
	var hasFolder bool
	var stderrBuf bytes.Buffer
	// download runs a command in the container and passes its output to save. The output ends with an error
	// if the command fails.
	download := func(save func(io.Reader) error, cmd ...string) (execErr, saveErr error) {
		execCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		pr, pw := io.Pipe()
		saved := make(chan struct{})
		go func() {
			defer close(saved)
			if saveErr = save(pr); saveErr != nil {
				cancel() // or else the rest would still be downloaded
				_ = pr.CloseWithError(saveErr)
				return
			}
			// Drain any trailing bytes so SPDY writer never blocks
			_, _ = io.Copy(io.Discard, pr)
		}()

		stderrBuf.Reset()
		execErr = runExecCommand(execCtx, clientset, restConfig, opts.Namespace, opts.PodName, containerName, cmd, nil, pw, &stderrBuf)
		_ = pw.CloseWithError(execErr)
		<-saved
		if saveErr != nil && !errors.Is(saveErr, execErr) && ctx.Err() == nil {
			execErr = nil // saving failed by itself, which stopped the command
		}
		return execErr, saveErr
	}
	extract := func(r io.Reader) (err error) {
		totalBytes, filesCount, hasFolder, err = extractTarToLocalPath(r, opts.LocalPath)
		return err
	}

	execErr, saveErr := download(extract, "tar", "cf", "-", "-C", remoteDir, member)
	if execErr == nil && saveErr == nil && filesCount == 0 && !hasFolder {
		// The path is probably a symlink, as every mounted ConfigMap or Secret file is. Links are not
		// followed up front: a dangling one fails a whole directory, and a loop inflates it endlessly.
		execErr, saveErr = download(extract, "tar", "chf", "-", "-C", remoteDir, member)
	}

	// Fallback to `cat <remotePath>` if container lacks `tar`
	if execErr != nil && isTarNotFound(execErr, stderrBuf.String()) {
		slog.Info("[CP] Container missing tar binary; falling back to cat download", "pod", opts.PodName, "container", containerName)
		filesCount = 1
		local := opts.LocalPath
		if info, err := os.Stat(local); err == nil && info.IsDir() {
			local = filepath.Join(local, tarEntryName(remoteBase))
		}
		execErr, saveErr = download(func(r io.Reader) (err error) {
			totalBytes, err = saveFile(local, 0o644, r)
			return err
		}, "cat", "--", cleanedRemote)
	}

	if execErr != nil {
		detail := strings.TrimSpace(stderrBuf.String())
		if detail != "" {
			return nil, fmt.Errorf("copy from pod failed: %s (%w)", detail, execErr)
		}
		return nil, fmt.Errorf("copy from pod failed: %w", execErr)
	}
	if saveErr != nil {
		return nil, fmt.Errorf("failed saving downloaded files: %w", saveErr)
	}
	if filesCount == 0 && !hasFolder {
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
	if namespace == "" || podName == "" {
		return nil, fmt.Errorf("namespace and podName are required")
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
		[]string{"ls", "-la", "--", lsTarget},
		nil,
		&stdoutBuf,
		&stderrBuf,
	)
	if execErr != nil {
		detail := strings.TrimSpace(stderrBuf.String())
		if detail != "" {
			return nil, fmt.Errorf("failed listing %s: %s (%w)", cleanedDir, detail, execErr)
		}
		return nil, fmt.Errorf("failed listing %s: %w", cleanedDir, execErr)
	}

	entries := parseLsOutput(stdoutBuf.String(), cleanedDir)
	if slices.ContainsFunc(entries, isSymlink) {
		// -L follows links and -p ends folder names with a slash. ls also fails when any link is broken,
		// but still lists the others, so the error is ignored.
		var followed bytes.Buffer
		_ = runExecCommand(ctx, clientset, restConfig, namespace, podName, resolvedContainer,
			[]string{"ls", "-1aLp", "--", lsTarget}, nil, &followed, io.Discard)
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
	names := map[string]bool{}
	for name := range strings.SplitSeq(followed, "\n") {
		names[name] = true
	}
	for i := range entries {
		if isSymlink(entries[i]) && names[entries[i].Name+"/"] {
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
		// perms links owner group size, then the time and the name. The time is "Dec 16 10:00", or an ISO date
		// where the container's TIME_STYLE asks for that.
		if len(fields) < 8 {
			continue
		}
		perms := fields[0]
		timeAt := 5
		if strings.HasSuffix(fields[4], ",") { // a device has "major, minor" for a size
			timeAt++
		}
		nameAt := timeAt + 3
		if _, err := time.Parse(time.DateOnly, fields[timeAt]); err == nil && !strings.Contains(fields[timeAt+1], ".") {
			nameAt-- // long-iso; full-iso has a fraction of a second and then a time zone
		}
		if len(fields) <= nameAt {
			continue
		}
		size := strings.Join(fields[4:timeAt], " ")
		modified := strings.Join(fields[timeAt:nameAt], " ")
		// The name is the rest of the line after one space, because it can hold spaces itself
		name := line
		for range nameAt {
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
