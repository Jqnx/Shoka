package archive

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	externalToolTimeout   = 2 * time.Minute
	externalToolWaitDelay = 5 * time.Second
	maxToolOutput         = 2048
	maxInt64              = int64(1<<63 - 1)
)

// archiveEntry identifies a non-directory archive entry for validation.
type archiveEntry struct {
	name string
	size int64
}

type archiveStateEntry struct {
	name  string
	size  int64
	isDir bool
	open  func() (io.ReadCloser, error)
}

func validateRootEntryName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("entry name must be at archive root: %q", name)
	}

	return nil
}

func normalizeRootEntryName(name string) string {
	for strings.HasPrefix(name, "./") {
		name = strings.TrimPrefix(name, "./")
	}

	return name
}

func isRootMetadataName(name, metadataName string) bool {
	if metadataName == "" {
		return false
	}

	return strings.EqualFold(normalizeRootEntryName(name), metadataName)
}

func findExecutable(candidates ...string) (string, error) {
	for _, candidate := range candidates {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
	}

	return "", fmt.Errorf("none of %s found on PATH", strings.Join(candidates, ", "))
}

// tempArchivePath creates a hidden temporary directory beside srcPath and
// returns it with a path inside it ending in ext. Canonical extensions keep
// external tools from inferring a format from source extensions such as .cb7.
func tempArchivePath(srcPath, ext string) (string, string, error) {
	absPath, err := filepath.Abs(srcPath)
	if err != nil {
		return "", "", fmt.Errorf("resolve archive path: %w", err)
	}

	tmpDir, err := os.MkdirTemp(filepath.Dir(absPath), ".shoka-write-*")
	if err != nil {
		return "", "", fmt.Errorf("create temp directory: %w", err)
	}

	return tmpDir, filepath.Join(tmpDir, "archive"+ext), nil
}

func archiveMode(path string) (os.FileMode, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, fmt.Errorf("stat archive: %w", err)
	}

	return info.Mode().Perm(), nil
}

func copyArchiveFile(ctx context.Context, srcPath, dstPath string) (err error) {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("copy archive: %w", err)
	}

	//nolint:gosec // archive paths come from the user's library
	src, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer func() { _ = src.Close() }()

	//nolint:gosec // archive paths come from the user's library
	dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create temp archive: %w", err)
	}
	defer func() {
		if closeErr := dst.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("close temp archive: %w", closeErr)
		}
	}()

	if _, copyErr := copyWithContext(ctx, dst, src); copyErr != nil {
		return fmt.Errorf("copy archive: %w", copyErr)
	}

	return nil
}

// rootMetadataNames returns the distinct entry names matching metadataName at
// the archive root, preserving their original casing for tool delete commands.
func rootMetadataNames(entries []archiveEntry, metadataName string) []string {
	var names []string

	seen := make(map[string]struct{})

	for _, entry := range entries {
		if !isRootMetadataName(entry.name, metadataName) {
			continue
		}

		if _, ok := seen[entry.name]; ok {
			continue
		}

		seen[entry.name] = struct{}{}
		names = append(names, entry.name)
	}

	return names
}

func readEntryContents(rc io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read entry: %w", err)
	}

	return data, nil
}

func readFilePreferExact(
	count int,
	nameAt func(int) string,
	openAt func(int) (io.ReadCloser, error),
	file string,
) ([]byte, error) {
	for _, exact := range []bool{true, false} {
		data, found, err := readArchiveFileMatching(count, nameAt, openAt, file, exact)
		if err != nil || found {
			return data, err
		}
	}

	return nil, nil
}

func prepareToolUpdate(ctx context.Context, srcPath, archiveExt, name string, data []byte) (tmpDir, tmpPath, stageDir string, mode os.FileMode, err error) {
	if err := ctx.Err(); err != nil {
		return "", "", "", 0, fmt.Errorf("prepare archive update: %w", err)
	}

	createdDir, createdPath, err := tempArchivePath(srcPath, archiveExt)
	if err != nil {
		return "", "", "", 0, err
	}

	defer func() {
		if err != nil {
			_ = os.RemoveAll(createdDir)
		}
	}()

	tmpDir, tmpPath = createdDir, createdPath

	mode, err = archiveMode(srcPath)
	if err != nil {
		return "", "", "", 0, err
	}

	if copyErr := copyArchiveFile(ctx, srcPath, tmpPath); copyErr != nil {
		return "", "", "", 0, copyErr
	}

	if err := ctx.Err(); err != nil {
		return "", "", "", 0, fmt.Errorf("prepare archive update: %w", err)
	}

	stageDir = filepath.Join(tmpDir, "stage")
	if mkdirErr := os.Mkdir(stageDir, 0o700); mkdirErr != nil {
		return "", "", "", 0, fmt.Errorf("create staging directory: %w", mkdirErr)
	}

	if writeErr := os.WriteFile(filepath.Join(stageDir, name), data, 0o600); writeErr != nil {
		return "", "", "", 0, fmt.Errorf("stage %s: %w", name, writeErr)
	}

	return tmpDir, tmpPath, stageDir, mode, nil
}

func collectArchiveState(entries []archiveStateEntry, metadataName string, metadataLimit int64) ([]archiveEntry, [][]byte, error) {
	snapshot := make([]archiveEntry, 0, len(entries))

	var metadata [][]byte

	for _, entry := range entries {
		if entry.isDir {
			continue
		}

		snapshot = append(snapshot, archiveEntry{name: entry.name, size: entry.size})

		if !isRootMetadataName(entry.name, metadataName) {
			continue
		}

		rc, err := entry.open()
		if err != nil {
			return nil, nil, fmt.Errorf("open %s: %w", metadataName, err)
		}

		data, readErr := readEntryContents(rc, metadataLimit)
		_ = rc.Close()

		if readErr != nil {
			return nil, nil, readErr
		}

		metadata = append(metadata, data)
	}

	return snapshot, metadata, nil
}

func replaceArchiveFile[R io.Closer](
	ctx context.Context,
	tmpPath, destPath, label string,
	mode os.FileMode,
	old R,
	openNew func(string) (R, error),
	assign func(R),
) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("write %s archive: %w", label, err)
	}

	if err := os.Chmod(tmpPath, mode); err != nil {
		return fmt.Errorf("restore %s archive mode: %w", label, err)
	}

	replacement, err := openNew(tmpPath)
	if err != nil {
		return fmt.Errorf("open replacement %s archive: %w", label, err)
	}

	if err := old.Close(); err != nil {
		_ = replacement.Close()

		return fmt.Errorf("close %s reader: %w", label, err)
	}

	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = replacement.Close()

		if r, reopenErr := openNew(destPath); reopenErr == nil {
			assign(r)
		}

		return fmt.Errorf("replace %s archive: %w", label, err)
	}

	assign(replacement)

	return nil
}

func readArchiveFileMatching(
	count int,
	nameAt func(int) string,
	openAt func(int) (io.ReadCloser, error),
	file string,
	exact bool,
) ([]byte, bool, error) {
	lowerFile := strings.ToLower(file)

	for i := range count {
		name := nameAt(i)

		matches := strings.ToLower(filepath.Base(name)) == lowerFile
		if exact {
			matches = strings.EqualFold(normalizeRootEntryName(name), normalizeRootEntryName(file))
		}

		if !matches {
			continue
		}

		rc, err := openAt(i)
		if err != nil {
			return nil, false, err
		}

		data, err := io.ReadAll(rc)
		_ = rc.Close()

		if err != nil {
			return nil, false, err
		}

		return data, true, nil
	}

	return nil, false, nil
}

// validateArchiveEntries rejects a rewritten archive unless every original
// non-directory entry survives with the same size and the exact root metadata
// entry is present with the requested bytes.
func validateArchiveEntries(original, updated []archiveEntry, metadataName string, metadataContents [][]byte, want []byte) error {
	expected := make(map[archiveEntry]int, len(original))
	for _, entry := range original {
		if isRootMetadataName(entry.name, metadataName) {
			continue
		}

		expected[entry]++
	}

	actual := make(map[archiveEntry]int, len(updated))

	for _, entry := range updated {
		if isRootMetadataName(entry.name, metadataName) {
			continue
		}

		actual[entry]++
	}

	if !maps.Equal(expected, actual) {
		missing, unexpected := 0, 0

		for entry, count := range expected {
			if actual[entry] < count {
				missing += count - actual[entry]
			}
		}

		for entry, count := range actual {
			if expected[entry] < count {
				unexpected += count - expected[entry]
			}
		}

		return fmt.Errorf("updated archive changed entries: %d missing, %d unexpected", missing, unexpected)
	}

	if len(metadataContents) != 1 {
		return fmt.Errorf("updated archive must contain exactly one root %s entry, found %d", metadataName, len(metadataContents))
	}

	if !bytes.Equal(metadataContents[0], want) {
		return fmt.Errorf("updated archive root %s does not match written metadata", metadataName)
	}

	return nil
}

func runExternalTool(ctx context.Context, tool, dir string, args ...string) error {
	//nolint:gosec // tool path is resolved via exec.LookPath from fixed candidates
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = dir
	cmd.WaitDelay = externalToolWaitDelay

	output, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}

	name := filepath.Base(tool)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("%s: %w", name, ctxErr)
	}

	msg := strings.TrimSpace(string(output))
	if len(msg) > maxToolOutput {
		msg = msg[len(msg)-maxToolOutput:]
	}

	if msg == "" {
		return fmt.Errorf("%s: %w", name, err)
	}

	return fmt.Errorf("%s: %w: %s", name, err, msg)
}
