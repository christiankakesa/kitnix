// SPDX-License-Identifier: Apache-2.0

// Command release packs the binaries built by `make dist` into release
// archives and writes SHA256SUMS:
//
//	dist/kx-<os>-<arch>[.exe] -> dist/kx-<version>-<os>-<arch>.tar.gz (.zip on windows)
//
// Each archive holds one folder, kx-<version>-<os>-<arch>/, with the binary,
// the licenses, README.md and the pages it links to. Archives are
// reproducible: fixed file order, owner and modes, and every timestamp set
// to $SOURCE_DATE_EPOCH (the commit time from the Makefile), so the same
// commit gives the same bytes and the same checksums.
package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// rootDocs go into every archive, from the repository root.
var rootDocs = []string{
	"LICENSE", "NOTICE", "THIRD_PARTY_NOTICES",
	"README.md", "CONTRIBUTING.md", "DEPENDENCIES.md", "SECURITY.md",
}

// archiveDocs returns rootDocs and every page and SVG under docs/, so the
// links and the logo of the packed README work. Names are relative to root, with slashes, in a
// fixed order.
func archiveDocs(root string) ([]string, error) {
	names := slices.Clone(rootDocs)
	err := fs.WalkDir(os.DirFS(root), "docs", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		page := strings.HasSuffix(p, ".md") && !strings.HasSuffix(p, ".local.md")
		if !d.IsDir() && (page || strings.HasSuffix(p, ".svg")) {
			names = append(names, p)
		}
		return nil
	})
	return names, err
}

func main() {
	version := flag.String("version", "", "version in archive names, e.g. v1.0.0")
	flag.Parse()
	if *version == "" || flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: go run ./ci/release -version V <dist dir>")
		os.Exit(2)
	}
	if err := run(*version, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(version, dir string) error {
	mtime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if s := os.Getenv("SOURCE_DATE_EPOCH"); s != "" {
		sec, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return fmt.Errorf("SOURCE_DATE_EPOCH: %w", err)
		}
		mtime = time.Unix(sec, 0).UTC()
	}
	bins, err := filepath.Glob(filepath.Join(dir, "kx-*-*"))
	if err != nil {
		return err
	}
	docs, err := archiveDocs(".")
	if err != nil {
		return err
	}
	var names []string
	for _, b := range bins {
		base := filepath.Base(b)
		if strings.HasSuffix(base, ".tar.gz") || strings.HasSuffix(base, ".zip") {
			continue
		}
		target := strings.TrimSuffix(strings.TrimPrefix(base, "kx-"), ".exe") // os-arch
		folder := "kx-" + version + "-" + target
		files := []entry{{name: "kx", src: b, mode: 0o755}}
		if strings.HasSuffix(base, ".exe") {
			files[0].name = "kx.exe"
		}
		for _, d := range docs {
			files = append(files, entry{name: d, src: filepath.FromSlash(d), mode: 0o644})
		}
		var out string
		if strings.HasPrefix(target, "windows-") {
			out = folder + ".zip"
			err = writeZip(filepath.Join(dir, out), folder, files, mtime)
		} else {
			out = folder + ".tar.gz"
			err = writeTarGz(filepath.Join(dir, out), folder, files, mtime)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", out, err)
		}
		names = append(names, out)
	}
	if len(names) == 0 {
		return fmt.Errorf("no binaries named kx-<os>-<arch> in %s", dir)
	}
	sort.Strings(names)
	var sums strings.Builder
	for _, n := range names {
		h, err := hashFile(filepath.Join(dir, n))
		if err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%s  %s\n", h, n) // the format sha256sum -c reads
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sums.String()), 0o644); err != nil {
		return err
	}
	fmt.Print(sums.String())
	return nil
}

type entry struct {
	name, src string
	mode      int64
}

func writeTarGz(path, folder string, files []entry, mtime time.Time) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewWriterLevel(f, gzip.BestCompression)
	if err != nil {
		return err
	}
	gz.ModTime = mtime // the gzip header has a time too
	tw := tar.NewWriter(gz)
	hdr := func(name string, mode int64, size int64, typ byte) *tar.Header {
		return &tar.Header{Name: name, Mode: mode, Size: size, Typeflag: typ, ModTime: mtime,
			Uname: "root", Gname: "root", Format: tar.FormatPAX}
	}
	if err := tw.WriteHeader(hdr(folder+"/", 0o755, 0, tar.TypeDir)); err != nil {
		return err
	}
	for _, e := range files {
		data, err := os.ReadFile(e.src)
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(hdr(folder+"/"+e.name, e.mode, int64(len(data)), tar.TypeReg)); err != nil {
			return err
		}
		if _, err := tw.Write(data); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	return f.Close()
}

func writeZip(path, folder string, files []entry, mtime time.Time) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for _, e := range files {
		data, err := os.ReadFile(e.src)
		if err != nil {
			return err
		}
		h := &zip.FileHeader{Name: folder + "/" + e.name, Method: zip.Deflate, Modified: mtime}
		h.SetMode(os.FileMode(e.mode))
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return f.Close()
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
