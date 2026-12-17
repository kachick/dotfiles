package safeguard

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ParseLocalPort validates a decimal TCP port string (1-65535), falling back to
// defaultPort when raw is empty. Rejects signs, whitespace, and non-ASCII digits
// so values cannot alter URL authority or path components.
func ParseLocalPort(raw, defaultPort string) (int, error) {
	s := raw
	if s == "" {
		s = defaultPort
	}
	if s == "" {
		return 0, fmt.Errorf("invalid port %q: empty", raw)
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("invalid port %q: must be digits in 1-65535", raw)
		}
	}
	port, err := strconv.Atoi(s)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("invalid port %q: must be in 1-65535", raw)
	}
	return port, nil
}

// LocalLoopbackURL returns an http://127.0.0.1:<port> base URL after validating rawPort.
func LocalLoopbackURL(rawPort, defaultPort string) (string, error) {
	port, err := ParseLocalPort(rawPort, defaultPort)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port), nil
}

// SafeChildPath joins root and a single path segment name, rejecting empty names,
// dot segments, path separators, NUL bytes, or any result that escapes root.
func SafeChildPath(root, name string) (string, error) {
	if root == "" {
		return "", fmt.Errorf("invalid root directory: empty")
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`+"\x00") {
		return "", fmt.Errorf("invalid child name: %q", name)
	}
	cleanRoot := filepath.Clean(root)
	target := filepath.Join(cleanRoot, name)
	if target == cleanRoot || filepath.Dir(target) != cleanRoot || filepath.Base(target) != name {
		return "", fmt.Errorf("child path %q escapes root %q", name, cleanRoot)
	}
	return target, nil
}

// WriteFileAtomic writes data to a temporary file in dstPath's directory and
// renames it into place. Using os.Rename on the same filesystem avoids partial
// writes and replaces an existing symlink without following it.
func WriteFileAtomic(dstPath string, data []byte, perm, dirPerm fs.FileMode) error {
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return fmt.Errorf("creating parent directory for %s: %w", dstPath, err)
	}

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(dstPath)+".tmp-*")
	if err != nil {
		return fmt.Errorf("creating temp file for %s: %w", dstPath, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing temp file for %s: %w", dstPath, err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file for %s: %w", dstPath, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("syncing temp file for %s: %w", dstPath, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp file for %s: %w", dstPath, err)
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return fmt.Errorf("replacing %s: %w", dstPath, err)
	}
	cleanup = false
	return nil
}
