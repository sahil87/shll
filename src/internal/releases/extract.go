package releases

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// maxExtractFileSize caps a single extracted archive member (512 MiB) to
	// defend against corrupt or adversarial tar bombs.
	maxExtractFileSize = 512 << 20
	execFilePerm       = 0o755
	regularFilePerm    = 0o644
)

// ExtractTarGz extracts a .tar.gz archive in pure Go into destDir, rejecting
// path traversal, absolute paths, escaping symlinks/hardlinks, and special
// device/FIFO entries. It preserves directory trees (such as tu's vendor/ and
// tu.default.conf), strips a single outer wrapper directory when none of
// execBins live at archive root, and verifies that every binary in execBins is
// present and executable (0755).
func ExtractTarGz(tarGzPath, destDir string, execBins []string) error {
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return fmt.Errorf("resolve dest dir: %w", err)
	}
	if err := os.MkdirAll(absDest, dirPerm); err != nil {
		return fmt.Errorf("create dest dir: %w", err)
	}

	stripPrefix, err := detectStripPrefix(tarGzPath, execBins)
	if err != nil {
		return err
	}

	f, err := os.Open(tarGzPath)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip stream: %w", err)
	}
	defer gz.Close()

	execSet := make(map[string]bool, len(execBins))
	for _, b := range execBins {
		execSet[b] = true
	}

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}
		if err := extractOneEntry(tr, hdr, absDest, stripPrefix, execSet); err != nil {
			return err
		}
	}

	for _, bin := range execBins {
		binPath := filepath.Join(absDest, bin)
		info, err := os.Stat(binPath)
		if err != nil || info.IsDir() {
			return fmt.Errorf("archive missing expected binary %q", bin)
		}
		if info.Mode()&0o111 == 0 {
			if err := os.Chmod(binPath, execFilePerm); err != nil {
				return fmt.Errorf("chmod %s: %w", bin, err)
			}
		}
	}
	return nil
}

// cleanArchivePath validates and normalizes a tar header path, rejecting
// absolute paths and '..' traversal segments. Returns "" for root '.' entries.
func cleanArchivePath(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("empty archive entry path")
	}
	slashed := strings.ReplaceAll(raw, `\`, "/")
	if strings.HasPrefix(slashed, "/") {
		return "", fmt.Errorf("archive entry has absolute path %q", raw)
	}
	for _, seg := range strings.Split(slashed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("archive entry escapes root: %q", raw)
		}
	}
	cleaned := path.Clean(slashed)
	if cleaned == "." || cleaned == "" {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("archive entry escapes root: %q", raw)
	}
	return cleaned, nil
}

// detectStripPrefix scans the archive once to validate paths and check whether
// all entries live inside a single top-level wrapper directory (e.g.
// foo-1.0.0/foo) rather than directly at archive root.
func detectStripPrefix(tarGzPath string, execBins []string) (string, error) {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return "", fmt.Errorf("open archive: %w", err)
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("open gzip stream: %w", err)
	}
	defer gz.Close()

	execSet := make(map[string]bool, len(execBins))
	for _, b := range execBins {
		execSet[b] = true
	}

	var topDirs []string
	hasRootFile := false
	hasRootExec := false
	hasNested := false

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("scan tar archive: %w", err)
		}
		rel, err := cleanArchivePath(hdr.Name)
		if err != nil {
			return "", err
		}
		if rel == "" {
			continue
		}
		if !strings.Contains(rel, "/") {
			if execSet[rel] {
				hasRootExec = true
			}
			if hdr.Typeflag != tar.TypeDir {
				hasRootFile = true
			}
			if !slices.Contains(topDirs, rel) {
				topDirs = append(topDirs, rel)
			}
			continue
		}
		hasNested = true
		top, _, _ := strings.Cut(rel, "/")
		if !slices.Contains(topDirs, top) {
			topDirs = append(topDirs, top)
		}
	}

	if !hasRootExec && !hasRootFile && hasNested && len(topDirs) == 1 {
		return topDirs[0] + "/", nil
	}
	return "", nil
}

func extractOneEntry(tr *tar.Reader, hdr *tar.Header, absDest, stripPrefix string, execSet map[string]bool) error {
	rel, err := cleanArchivePath(hdr.Name)
	if err != nil {
		return err
	}
	if rel == "" {
		return nil
	}
	if stripPrefix != "" {
		if rel+"/" == stripPrefix {
			return nil
		}
		rel = strings.TrimPrefix(rel, stripPrefix)
		rel, err = cleanArchivePath(rel)
		if err != nil || rel == "" {
			return err
		}
	}

	target := filepath.Join(absDest, filepath.FromSlash(rel))
	if target != absDest && !strings.HasPrefix(target, absDest+string(filepath.Separator)) {
		return fmt.Errorf("archive entry escapes destination: %q", hdr.Name)
	}

	switch hdr.Typeflag {
	case tar.TypeDir:
		if err := ensureRealParentDirs(absDest, rel); err != nil {
			return err
		}
		if err := os.MkdirAll(target, dirPerm); err != nil {
			return fmt.Errorf("mkdir %s: %w", rel, err)
		}
		return nil

	case tar.TypeReg:
		parentRel := path.Dir(rel)
		if parentRel != "." {
			if err := ensureRealParentDirs(absDest, parentRel); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(target), dirPerm); err != nil {
				return fmt.Errorf("mkdir parent %s: %w", rel, err)
			}
		}
		mode := os.FileMode(hdr.Mode) & 0o777
		if mode == 0 {
			mode = regularFilePerm
		}
		if execSet[rel] || execSet[path.Base(rel)] {
			mode |= execFilePerm
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
		if err != nil {
			return fmt.Errorf("create %s: %w", rel, err)
		}
		written, copyErr := io.Copy(out, io.LimitReader(tr, maxExtractFileSize+1))
		closeErr := out.Close()
		if copyErr != nil {
			return fmt.Errorf("write %s: %w", rel, copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close %s: %w", rel, closeErr)
		}
		if written > maxExtractFileSize {
			return fmt.Errorf("archive entry %q exceeds max size %d bytes", rel, maxExtractFileSize)
		}
		if err := os.Chmod(target, mode); err != nil {
			return fmt.Errorf("chmod %s: %w", rel, err)
		}
		return nil

	case tar.TypeSymlink:
		if err := validateSymlinkTarget(rel, hdr.Linkname); err != nil {
			return err
		}
		parentRel := path.Dir(rel)
		if parentRel != "." {
			if err := ensureRealParentDirs(absDest, parentRel); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(target), dirPerm); err != nil {
				return fmt.Errorf("mkdir parent %s: %w", rel, err)
			}
		}
		_ = os.Remove(target)
		if err := os.Symlink(hdr.Linkname, target); err != nil {
			return fmt.Errorf("symlink %s -> %s: %w", rel, hdr.Linkname, err)
		}
		return nil

	case tar.TypeLink:
		linkRel, err := cleanArchivePath(hdr.Linkname)
		if err != nil {
			return fmt.Errorf("invalid hardlink target %q: %w", hdr.Linkname, err)
		}
		if stripPrefix != "" {
			linkRel = strings.TrimPrefix(linkRel, stripPrefix)
			linkRel, err = cleanArchivePath(linkRel)
			if err != nil {
				return fmt.Errorf("invalid hardlink target %q: %w", hdr.Linkname, err)
			}
		}
		if linkRel == "" {
			return fmt.Errorf("empty hardlink target for %q", rel)
		}
		linkTarget := filepath.Join(absDest, filepath.FromSlash(linkRel))
		if !strings.HasPrefix(linkTarget, absDest+string(filepath.Separator)) {
			return fmt.Errorf("hardlink escapes destination: %q", hdr.Linkname)
		}
		parentRel := path.Dir(rel)
		if parentRel != "." {
			if err := ensureRealParentDirs(absDest, parentRel); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(target), dirPerm); err != nil {
				return fmt.Errorf("mkdir parent %s: %w", rel, err)
			}
		}
		_ = os.Remove(target)
		if err := os.Link(linkTarget, target); err != nil {
			return fmt.Errorf("hardlink %s -> %s: %w", rel, linkRel, err)
		}
		return nil

	default:
		return fmt.Errorf("unsupported tar entry type %q for %s", hdr.Typeflag, rel)
	}
}

// validateSymlinkTarget ensures a relative symlink stays inside the extract root.
func validateSymlinkTarget(entryRel, linkName string) error {
	if linkName == "" {
		return fmt.Errorf("empty symlink target for %q", entryRel)
	}
	slashed := strings.ReplaceAll(linkName, `\`, "/")
	if strings.HasPrefix(slashed, "/") {
		return fmt.Errorf("symlink %q has absolute target %q", entryRel, linkName)
	}
	resolved := path.Clean(path.Join(path.Dir(entryRel), slashed))
	if resolved == ".." || strings.HasPrefix(resolved, "../") {
		return fmt.Errorf("symlink %q -> %q escapes extract root", entryRel, linkName)
	}
	return nil
}

// ensureRealParentDirs checks that no existing component along rel inside
// absDest is a symlink (blocking symlink-parent traversal attacks).
func ensureRealParentDirs(absDest, rel string) error {
	if rel == "" || rel == "." {
		return nil
	}
	cur := absDest
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("stat parent %s: %w", cur, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("parent path %s is a symlink", cur)
		}
		if !info.IsDir() {
			return fmt.Errorf("parent path %s is not a directory", cur)
		}
	}
	return nil
}
