// SPDX-License-Identifier: Apache-2.0

package kap_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/christiankakesa/kitnix/internal/testutil"
)

// To look at a file on another computer, Windows logs in there with a hash of the password.
// There is no way to see each look on Windows. So this builds the parts of kx that look at files
// for Linux, with the package in testdata/spy in the place of os: for it, one folder is on another
// computer. The calls are in the tests of that package, which pass only in this way.
func TestNoOtherComputerIsAsked(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("stands for Windows on Linux")
	}
	root, dir := testutil.RepoRoot(), t.TempDir()
	replace := map[string]string{}
	looks := regexp.MustCompile(`\bos\.(Stat|Lstat|Readlink|ReadDir|Open|OpenRoot|OpenFile|Link|Mkdir|MkdirAll|Chmod|Remove|RemoveAll|Rename)\b|\bfilepath\.(VolumeName|EvalSymlinks)\b|\bruntime\.(GOOS)\b|\bexec\.(LookPath)\b`)
	known := strings.Fields(`File Root FileInfo PathError LinkError SameFile IsPathSeparator DevNull TempDir CreateTemp MkdirTemp Getwd Getuid LookupEnv UserHomeDir
		O_RDONLY O_WRONLY O_RDWR O_CREATE O_EXCL`) // that look at no path, or only at temporary files
	isOther := "func OtherComputer(volume string) bool {\n"
	seen := 0
	for _, pkg := range []string{"fsx", "gate", "gitignore"} {
		names, err := filepath.Glob(filepath.Join(root, "internal", pkg, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, "_windows.go") {
				continue
			}
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			before := string(b)
			text := looks.ReplaceAllString(before, "spy.$1$2$3$4")
			if strings.Contains(text, isOther) {
				text = strings.Replace(text, isOther, isOther+"\tif strings.HasPrefix(volume, spy.Net+\"/\") {\n\t\treturn true\n\t}\n", 1)
				seen++
			}
			code := regexp.MustCompile(`(?m)^\s*//.*$`).ReplaceAllString(text, "")
			for _, m := range regexp.MustCompile(`\bos\.([A-Z]\w*)`).FindAllStringSubmatch(code, -1) {
				if !slices.Contains(known, m[1]) {
					t.Errorf("%s uses os.%s: add it to testdata/spy/spy.go if it looks at a path", name, m[1])
				}
			}
			if text == before {
				continue
			}
			text = strings.Replace(text, "import (\n", "import (\n\t\""+module+"kap/testdata/spy\"\n", 1)
			for pkg, use := range map[string]string{"os": "os.Getwd", "path/filepath": "filepath.Join", "runtime": "runtime.NumCPU"} {
				if strings.Contains(before, "\t\""+pkg+"\"\n") {
					text += "\nvar _ = " + use + "\n"
				}
			}
			copied := filepath.Join(dir, pkg+"_"+filepath.Base(name))
			if err := os.WriteFile(copied, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			replace[name] = copied
		}
	}
	if seen != 1 || len(replace) < 10 {
		t.Fatalf("the copy is not complete: %d files", len(replace))
	}
	overlay, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "overlay.json"), overlay, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-vet=off", "-overlay", filepath.Join(dir, "overlay.json"), "./kap/testdata/spy")
	cmd.Dir, cmd.Env = root, append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
