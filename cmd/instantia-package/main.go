// Command instantia-package builds deterministic release archives for an exact
// tagged Instantia revision, excluding local files and run data.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var tagRe = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)

var platforms = []string{
	"darwin-arm64",
	"darwin-amd64",
	"linux-amd64",
	"linux-arm64",
}

func gitOutput(repo string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func extractTar(data []byte, dst string) error {
	tr := tar.NewReader(bytes.NewReader(data))
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeXHeader {
			continue
		}
		clean := filepath.Clean(hdr.Name)
		if clean == "." || strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			return fmt.Errorf("invalid archive path: %q", hdr.Name)
		}
		target := filepath.Join(dst, clean)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			mode := fs.FileMode(0644)
			if hdr.Mode&0111 != 0 {
				mode = 0755
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(f, tr)
			closeErr := f.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("refusing link in source archive: %q", hdr.Name)
		}
	}
}

func writeDeterministicArchive(archivePath, prefix, srcRoot string, entries []string, stamp time.Time) (string, error) {
	f, err := os.OpenFile(archivePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return "", err
	}
	defer f.Close()

	hasher := sha256.New()
	mw := io.MultiWriter(f, hasher)
	gz := gzip.NewWriter(mw)
	gz.Name = ""
	gz.ModTime = time.Time{}
	tw := tar.NewWriter(gz)

	for _, item := range entries {
		rootPath := filepath.Join(srcRoot, filepath.FromSlash(item))
		info, err := os.Lstat(rootPath)
		if err != nil {
			return "", err
		}
		var files []string
		if info.IsDir() {
			err = filepath.WalkDir(rootPath, func(p string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if d.Type()&os.ModeSymlink != 0 {
					return errors.New("refusing symlink in release")
				}
				if d.Type().IsRegular() {
					files = append(files, p)
				}
				return nil
			})
			if err != nil {
				return "", err
			}
			sort.Strings(files)
		} else {
			if info.Mode()&os.ModeSymlink != 0 {
				return "", errors.New("refusing symlink in release")
			}
			if info.Mode().IsRegular() {
				files = []string{rootPath}
			}
		}

		for _, filePath := range files {
			fi, err := os.Lstat(filePath)
			if err != nil {
				return "", err
			}
			if fi.Mode()&os.ModeSymlink != 0 {
				return "", errors.New("refusing symlink in release")
			}
			rel, err := filepath.Rel(srcRoot, filePath)
			if err != nil {
				return "", err
			}
			mode := int64(0644)
			if fi.Mode()&0111 != 0 {
				mode = 0755
			}
			hdr := &tar.Header{
				Name:    prefix + "/" + filepath.ToSlash(rel),
				Mode:    mode,
				Size:    fi.Size(),
				ModTime: stamp,
				Uid:     0,
				Gid:     0,
				Uname:   "",
				Gname:   "",
			}
			if err := tw.WriteHeader(hdr); err != nil {
				return "", err
			}
			in, err := os.Open(filePath)
			if err != nil {
				return "", err
			}
			_, copyErr := io.Copy(tw, in)
			closeErr := in.Close()
			if copyErr != nil {
				return "", copyErr
			}
			if closeErr != nil {
				return "", closeErr
			}
		}
	}

	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func buildRelease(repo, tag, destination string, stdout io.Writer) error {
	if !tagRe.MatchString(tag) {
		return errors.New("expected a release tag (vX.Y.Z)")
	}
	revBytes, err := gitOutput(repo, "rev-parse", "--verify", "refs/tags/"+tag+"^{commit}")
	if err != nil {
		return err
	}
	revision := strings.TrimSpace(string(revBytes))
	stampBytes, err := gitOutput(repo, "show", "-s", "--format=%ct", revision)
	if err != nil {
		return err
	}
	stampSec, err := strconv.ParseInt(strings.TrimSpace(string(stampBytes)), 10, 64)
	if err != nil {
		return err
	}
	stamp := time.Unix(stampSec, 0).UTC()

	if _, err := os.Stat(destination); err == nil {
		return fmt.Errorf("destination already exists: %s", destination)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	if err := os.Mkdir(destination, 0700); err != nil {
		return err
	}

	archiveBytes, err := gitOutput(repo, "archive", revision)
	if err != nil {
		return err
	}
	srcDir, err := os.MkdirTemp("", "instantia-pkg-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(srcDir)
	if err := extractTar(archiveBytes, srcDir); err != nil {
		return err
	}

	tools := []string{"instantia"}
	for _, candidate := range []string{"instantia-history", "instantia-samples", "instantia-research"} {
		if fi, err := os.Stat(filepath.Join(srcDir, "cmd", candidate)); err == nil && fi.IsDir() {
			tools = append(tools, candidate)
		}
	}

	var manifest strings.Builder
	for _, platform := range platforms {
		parts := strings.SplitN(platform, "-", 2)
		system, arch := parts[0], parts[1]
		env := append(os.Environ(),
			"GOOS="+system,
			"GOARCH="+arch,
			"GOAMD64=v1",
			"CGO_ENABLED=0",
			"GOWORK=off",
			"GOFLAGS=",
			"GOENV=off",
			"GOPROXY=off",
		)
		for _, tool := range tools {
			cmd := exec.Command("go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
				"-ldflags=-s -w -buildid=", "-o", filepath.Join("bin", tool), "./cmd/"+tool)
			cmd.Dir = srcDir
			cmd.Env = env
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("build %s (%s): %w", tool, platform, err)
			}
		}
		if err := os.WriteFile(filepath.Join(srcDir, "VERSION"), []byte(tag+"\n"+revision+"\n"), 0644); err != nil {
			return err
		}
		name := fmt.Sprintf("instantia-%s-%s", tag, platform)
		archivePath := filepath.Join(destination, name+".tar.gz")
		entries := []string{"README.md", "LICENSE", "VERSION", "docs", "bin", "examples/nectere",
			"scripts/rehearse.sh", "scripts/check-nectere.sh"}
		if fi, err := os.Stat(filepath.Join(srcDir, "research")); err == nil && fi.IsDir() {
			entries = append(entries, "research", "history/README.md")
		}
		digest, err := writeDeterministicArchive(archivePath, name, srcDir, entries, stamp)
		if err != nil {
			return err
		}
		fmt.Fprintf(&manifest, "%s  %s\n", digest, filepath.Base(archivePath))
		fmt.Fprintf(stdout, "%s %s\n", filepath.Base(archivePath), digest)
	}
	return os.WriteFile(filepath.Join(destination, "SHA256SUMS"), []byte(manifest.String()), 0644)
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: instantia-package TAG DIRECTORY")
		os.Exit(2)
	}
	repo, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	dest, err := filepath.Abs(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := buildRelease(repo, os.Args[1], dest, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
