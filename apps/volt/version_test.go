package main

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func TestFromBuildInfo(t *testing.T) {
	rev := []debug.BuildSetting{{Key: "vcs.revision", Value: "b4a20f63b93d9ea44b147512050662957153c58f"}}
	cases := []struct {
		name                    string
		version, commit         string
		main                    string
		settings                []debug.BuildSetting
		wantVersion, wantCommit string
	}{
		{"go install of a tag", "dev", "unknown", "v0.3.6", nil, "v0.3.6", "unknown"},
		{"build in a checkout", "dev", "unknown", "v0.3.6-0.20261212120000-b4a20f63b93d", rev, "v0.3.6-0.20261212120000-b4a20f63b93d", "b4a20f6"},
		{"test binary / no module version", "dev", "unknown", "(devel)", nil, "dev", "unknown"},
		{"empty main version", "dev", "unknown", "", nil, "dev", "unknown"},
		{"release stamp wins", "v0.3.5", "b4a20f6", "v0.0.0-20260101000000-000000000000", []debug.BuildSetting{{Key: "vcs.revision", Value: "ffffffffffff"}}, "v0.3.5", "b4a20f6"},
		{"task install stamp wins", "v0.0.0-dev.b4a20f6", "b4a20f6", "v0.3.6", nil, "v0.0.0-dev.b4a20f6", "b4a20f6"},
	}
	for _, c := range cases {
		bi := &debug.BuildInfo{Main: debug.Module{Version: c.main}, Settings: c.settings}
		v, cm := fromBuildInfo(c.version, c.commit, bi)
		if v != c.wantVersion || cm != c.wantCommit {
			t.Errorf("%s: got %q %q, want %q %q", c.name, v, cm, c.wantVersion, c.wantCommit)
		}
	}
}

// TestVersion_GoInstallOfATagPrintsIt replays `go install …/apps/volt@vX`:
// this module is served at v0.99.99 from a file-based module proxy and
// installed with no ldflags, exactly as the go command builds a fetched
// version. Before the build-info fallback it printed "dev (unknown)". The
// install uses its own module cache, so the made-up version never reaches
// the machine's; dependencies come from the machine's cache, read as a
// proxy, then from the usual proxy.
func TestVersion_GoInstallOfATagPrintsIt(t *testing.T) {
	if testing.Short() {
		t.Skip("installs the binary")
	}
	const mod, ver = "github.com/ubgo/voltkit/apps/volt", "v0.99.99"
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "proxy", mod, "@v")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gomod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("list", []byte(ver+"\n"))
	write(ver+".info", []byte(`{"Version":"`+ver+`","Time":"2026-12-12T00:00:00Z"}`))
	write(ver+".mod", gomod)
	write(ver+".zip", moduleZip(t, mod+"@"+ver))

	gobin := filepath.Join(tmp, "bin")
	upstream := os.Getenv("GOPROXY")
	if upstream == "" {
		upstream = "https://proxy.golang.org,direct"
	}
	if cache, err := exec.Command("go", "env", "GOMODCACHE").Output(); err == nil {
		upstream = "file://" + filepath.ToSlash(filepath.Join(strings.TrimSpace(string(cache)), "cache", "download")) + "," + upstream
	}
	install := exec.Command("go", "install", mod+"@"+ver)
	install.Env = append(os.Environ(), "GOBIN="+gobin, "GOWORK=off", "GOMODCACHE="+filepath.Join(tmp, "modcache"), "GOFLAGS=-modcacherw", "CGO_ENABLED=0",
		"GOPROXY=file://"+filepath.ToSlash(filepath.Join(tmp, "proxy"))+","+upstream,
		"GONOSUMDB="+mod, "GONOSUMCHECK=1", "GOPRIVATE=", "GONOPROXY=")
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("go install: %v\n%s", err, out)
	}
	out, err := exec.Command(filepath.Join(gobin, "volt"), "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("--version: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "volt version v0.99.99 (unknown)" {
		t.Fatalf("got %q, want the installed version", got)
	}
}

// moduleZip zips this module's files under prefix (module@version/), the
// layout the go command expects from a proxy. Build output is left out.
func moduleZip(t *testing.T, prefix string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != "." && (d.Name() == "dist" || d.Name() == "bin" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		w, err := zw.Create(prefix + "/" + filepath.ToSlash(path))
		if err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
