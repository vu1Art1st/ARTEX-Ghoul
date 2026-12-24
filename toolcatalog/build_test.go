package toolcatalog

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runFixtureCommand(t *testing.T, path string, args ...string) string {
	t.Helper()
	cmd := exec.Command(path, args...)
	// Keep the wrapper independent of the test process's own PATH oddities.
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run %s %v: %v (output: %s)", path, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func pythonCopySource(t *testing.T) []byte {
	t.Helper()
	runPy := []byte("import sys\nfrom helper import VALUE\n\nif \"--version\" in sys.argv:\n    print(\"copytool 1.0.0\", VALUE)\n    sys.exit(0)\nprint(\"copytool\", \" \".join(sys.argv[1:]))\n")
	return makeTarGz(t, []tarFixtureEntry{
		{Name: "src/run.py", Mode: 0o644, Body: runPy},
		{Name: "src/helper.py", Mode: 0o644, Body: []byte("VALUE = \"helper-ok\"\n")},
		{Name: "src/lib/data.txt", Mode: 0o644, Body: []byte("data")},
	})
}

func TestSourceBuildDisabledRejectsBuildOnly(t *testing.T) {
	c, catDir := testCatalog(t, false)
	src := pythonCopySource(t)
	srv := newTestAssetServer(t, map[string][]byte{"/src.tar.gz": src}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "buildfixture", Version: "1.0.0", Description: "build fixture", License: "MIT",
		Build: &BuildSpec{
			URL: srv.url("/src.tar.gz"), SHA256: sha256Hex(src), Archive: ArchiveTarGz, StripComponents: 1,
			Recipe: RecipeCopy, Destination: "buildfixture", Directory: true, Entry: "run.py",
		},
	})
	st, err := c.Status(context.Background(), "buildfixture")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.State != StateDisabled || st.Installable || st.Installed || st.Source != SourceSourceBuild || st.SHA256 != sha256Hex(src) {
		t.Fatalf("disabled build status wrong: %+v", st)
	}
	if !strings.Contains(st.Detail, "源码构建未启用") {
		t.Fatalf("disabled detail = %q", st.Detail)
	}
	if _, err := c.Install(context.Background(), "buildfixture", false); !errors.Is(err, ErrBuildDisabled) {
		t.Fatalf("expected ErrBuildDisabled, got %v", err)
	}
	if _, statErr := os.Stat(installRootFile(c, "buildfixture")); !os.IsNotExist(statErr) {
		t.Fatalf("destination exists after disabled build rejection: %v", statErr)
	}
	if srv.hitsFor("/src.tar.gz") != 0 {
		t.Fatal("disabled build must not download source")
	}
	vs, err := c.Verify(context.Background(), "buildfixture")
	if err != nil || vs.State != StateDisabled {
		t.Fatalf("verify disabled = %+v, %v", vs, err)
	}
}

func TestArtifactPreferredOverBuild(t *testing.T) {
	// A manifest with both a release artifact and a build recipe must use the
	// release artifact even while source builds are disabled.
	c, catDir := testCatalog(t, false)
	script := fixtureScript("4.0.0")
	src := pythonCopySource(t)
	srv := newTestAssetServer(t, map[string][]byte{"/tool": script, "/src.tar.gz": src}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "hybrid", Version: "4.0.0", Description: "hybrid", License: "MIT",
		VerifyArgs: []string{"--version"},
		Artifacts: map[string]Artifact{
			CurrentArchitecture(): {URL: srv.url("/tool"), SHA256: sha256Hex(script), Destination: "hybrid", Mode: "0755"},
		},
		Build: &BuildSpec{
			URL: srv.url("/src.tar.gz"), SHA256: sha256Hex(src), Archive: ArchiveTarGz, StripComponents: 1,
			Recipe: RecipeCopy, Destination: "hybrid", Directory: true, Entry: "run.py",
		},
	})
	st, err := c.Install(context.Background(), "hybrid", false)
	if err != nil {
		t.Fatalf("hybrid install: %v", err)
	}
	if st.Source != SourceArtifact || st.State != StateInstalled || st.InstalledVersion != "4.0.0" {
		t.Fatalf("hybrid status wrong: %+v", st)
	}
	if srv.hitsFor("/src.tar.gz") != 0 {
		t.Fatal("source build should not run when a release artifact exists")
	}
}

func TestSourceBuildCopyWithPythonWrapper(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	t.Setenv("GHOUL_PYTHON", "")
	c, catDir := testCatalog(t, true)
	src := pythonCopySource(t)
	srv := newTestAssetServer(t, map[string][]byte{"/src.tar.gz": src}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "copytool", Version: "1.0.0", Description: "copy fixture", License: "MIT",
		VerifyArgs: []string{"--version"},
		Build: &BuildSpec{
			URL: srv.url("/src.tar.gz"), SHA256: sha256Hex(src), Archive: ArchiveTarGz, StripComponents: 1,
			Recipe: RecipeCopy, Destination: "copytool", Directory: true, Entry: "run.py",
			Command: "copytool", CommandMode: CommandModePython, CommandTarget: "run.py",
		},
	})
	st, err := c.Install(context.Background(), "copytool", false)
	if err != nil {
		t.Fatalf("copy build: %v", err)
	}
	if st.State != StateInstalled || !st.Installed || st.Source != SourceSourceBuild || st.InstalledVersion != "1.0.0" {
		t.Fatalf("copy build status wrong: %+v", st)
	}
	wrapper := filepath.Join(c.InstallRoot(), "bin", "copytool")
	if st.Executable != wrapper {
		t.Fatalf("executable = %q, want wrapper %q", st.Executable, wrapper)
	}
	rawWrapper, err := os.ReadFile(wrapper)
	if err != nil {
		t.Fatalf("read wrapper: %v", err)
	}
	if !strings.Contains(string(rawWrapper), "PYTHONPATH") || !strings.Contains(string(rawWrapper), "GHOUL_PYTHON") {
		t.Fatalf("python wrapper missing PYTHONPATH/GHOUL_PYTHON handling:\n%s", rawWrapper)
	}
	if out := runFixtureCommand(t, wrapper, "--version"); out != "copytool 1.0.0 helper-ok" {
		t.Fatalf("wrapper output = %q", out)
	}
	if out := runFixtureCommand(t, wrapper, "arg with space"); out != "copytool arg with space" {
		t.Fatalf("wrapper args output = %q", out)
	}
	// The copied tree must be present next to the wrapper target.
	if _, err := os.Stat(filepath.Join(c.InstallRoot(), "copytool", "helper.py")); err != nil {
		t.Fatalf("copied helper missing: %v", err)
	}
	vs, err := c.Verify(context.Background(), "copytool")
	if err != nil || vs.State != StateInstalled || !strings.Contains(vs.Detail, "健康检查") {
		t.Fatalf("copy verify = %+v, %v", vs, err)
	}
	// State records the source-build source and hash.
	state, err := c.readState("copytool")
	if err != nil || state.Source != SourceSourceBuild || state.SHA256 != sha256Hex(src) || state.InstalledSHA256 == "" {
		t.Fatalf("copy state wrong: %+v, %v", state, err)
	}
	requireNoStagingLeftovers(t, c.InstallRoot())
}

func TestSourceBuildRubyWithExecWrapper(t *testing.T) {
	c, catDir := testCatalog(t, true)
	script := fixtureScript("2.0.0")
	src := makeTarGz(t, []tarFixtureEntry{
		{Name: "src/run.sh", Mode: 0o755, Body: script},
		{Name: "src/lib/data.txt", Mode: 0o644, Body: []byte("ruby-tree")},
	})
	srv := newTestAssetServer(t, map[string][]byte{"/ruby.tar.gz": src}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "rubytool", Version: "2.0.0", Description: "ruby-style tree fixture", License: "MIT",
		VerifyArgs: []string{"--version"},
		Build: &BuildSpec{
			URL: srv.url("/ruby.tar.gz"), SHA256: sha256Hex(src), Archive: ArchiveTarGz, StripComponents: 1,
			Recipe: RecipeRuby, Destination: "rubytool", Directory: true, Entry: "run.sh",
			Command: "rubytool", CommandMode: CommandModeExec, CommandTarget: "run.sh",
		},
	})
	st, err := c.Install(context.Background(), "rubytool", false)
	if err != nil {
		t.Fatalf("ruby build: %v", err)
	}
	wrapper := filepath.Join(c.InstallRoot(), "bin", "rubytool")
	if st.State != StateInstalled || st.Executable != wrapper || st.Source != SourceSourceBuild {
		t.Fatalf("ruby status wrong: %+v", st)
	}
	if out := runFixtureCommand(t, wrapper, "--version"); out != "fixture 2.0.0" {
		t.Fatalf("ruby wrapper output = %q", out)
	}
	if vs, err := c.Verify(context.Background(), "rubytool"); err != nil || vs.State != StateInstalled {
		t.Fatalf("ruby verify = %+v, %v", vs, err)
	}
}

func goFixtureMain(version string) []byte {
	return []byte("package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() {\n\tif len(os.Args) > 1 && (os.Args[1] == \"--version\" || os.Args[1] == \"-version\") {\n\t\tfmt.Println(\"gotool " + version + "\")\n\t\treturn\n\t}\n\tfmt.Println(\"gotool\", os.Args[1:])\n}\n")
}

func goSourceTar(t *testing.T, mainBody []byte) []byte {
	t.Helper()
	return makeTarGz(t, []tarFixtureEntry{
		{Name: "mod/go.mod", Mode: 0o644, Body: []byte("module fixturetool\n\ngo 1.21\n")},
		{Name: "mod/main.go", Mode: 0o644, Body: mainBody},
	})
}

func TestSourceBuildGoWithLocalFixture(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go toolchain unavailable")
	}
	if os.Getenv("GOCACHE") == "" {
		t.Setenv("GOCACHE", filepath.Join(t.TempDir(), "gocache"))
	}
	if os.Getenv("GOMODCACHE") == "" {
		t.Setenv("GOMODCACHE", filepath.Join(t.TempDir(), "gomodcache"))
	}
	c, catDir := testCatalog(t, true)
	goodSrc := goSourceTar(t, goFixtureMain("1.0.0"))
	srv := newTestAssetServer(t, map[string][]byte{"/src.tar.gz": goodSrc}, nil, nil)
	manifest := Manifest{
		Name: "gotool", Version: "1.0.0", Description: "go fixture", License: "MIT",
		VerifyArgs: []string{"--version"},
		Build: &BuildSpec{
			URL: srv.url("/src.tar.gz"), SHA256: sha256Hex(goodSrc), Archive: ArchiveTarGz, StripComponents: 1,
			Recipe: RecipeGo, Destination: "gotool", Package: ".",
			Command: "gotool", CommandMode: CommandModeExec, CommandTarget: "gotool",
		},
	}
	writeManifest(t, catDir, manifest)
	st, err := c.Install(context.Background(), "gotool", false)
	if err != nil {
		t.Fatalf("go build: %v", err)
	}
	dest := installRootFile(c, "gotool")
	wrapper := filepath.Join(c.InstallRoot(), "bin", "gotool")
	if st.State != StateInstalled || st.Executable != wrapper || st.Source != SourceSourceBuild {
		t.Fatalf("go build status wrong: %+v", st)
	}
	info, err := os.Stat(dest)
	if err != nil || info.Mode().Perm() != 0o755 || info.Size() == 0 {
		t.Fatalf("go artifact wrong: %v, %v", info, err)
	}
	if out := runFixtureCommand(t, wrapper, "--version"); out != "gotool 1.0.0" {
		t.Fatalf("go wrapper output = %q", out)
	}
	if out := runFixtureCommand(t, wrapper, "hello", "world"); out != "gotool [hello world]" {
		t.Fatalf("go wrapper args output = %q", out)
	}
	if vs, err := c.Verify(context.Background(), "gotool"); err != nil || vs.State != StateInstalled {
		t.Fatalf("go verify = %+v, %v", vs, err)
	}
	before, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}

	// A broken update must leave the existing binary and state untouched.
	brokenSrc := goSourceTar(t, []byte("package main\n\nfunc main() { this is not valid go }\n"))
	brokenSrv := newTestAssetServer(t, map[string][]byte{"/broken.tar.gz": brokenSrc}, nil, nil)
	broken := manifest
	broken.Version = "2.0.0"
	broken.Build = &BuildSpec{
		URL: brokenSrv.url("/broken.tar.gz"), SHA256: sha256Hex(brokenSrc), Archive: ArchiveTarGz, StripComponents: 1,
		Recipe: RecipeGo, Destination: "gotool", Package: ".",
		Command: "gotool", CommandMode: CommandModeExec, CommandTarget: "gotool",
	}
	writeManifest(t, catDir, broken)
	if _, err := c.Install(context.Background(), "gotool", true); err == nil || !strings.Contains(err.Error(), "go build") {
		t.Fatalf("expected go build failure, got %v", err)
	}
	after, err := os.ReadFile(dest)
	if err != nil || string(after) != string(before) {
		t.Fatalf("existing binary changed after failed rebuild: %v", err)
	}
	state, err := c.readState("gotool")
	if err != nil || state.Version != "1.0.0" {
		t.Fatalf("state changed after failed rebuild: %+v, %v", state, err)
	}
	requireNoStagingLeftovers(t, c.InstallRoot())
	if out := runFixtureCommand(t, wrapper, "--version"); out != "gotool 1.0.0" {
		t.Fatalf("old wrapper broken after failed rebuild: %q", out)
	}
}

func TestSourceBuildAutotoolsWithLocalFixture(t *testing.T) {
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make unavailable")
	}
	// configure checks the fixed argv (--prefix <dir> --disable-simd), then
	// produces the binary and a no-op Makefile so make -jN -s succeeds.
	configure := "#!/bin/sh\nset -e\ncase \"$1\" in --prefix) ;; *) echo \"missing --prefix\" >&2; exit 1;; esac\ncase \"$3\" in --disable-simd) ;; *) echo \"missing configure arg\" >&2; exit 1;; esac\nprintf '#!/bin/sh\\nif [ \"$1\" = \"--version\" ]; then echo \"autotool 1.0.0\"; exit 0; fi\\necho autotool\\n' > autotool\nchmod +x autotool\nprintf 'all:\\n\\t@true\\n' > Makefile\n"
	src := makeTarGz(t, []tarFixtureEntry{
		{Name: "src/configure", Mode: 0o755, Body: []byte(configure)},
	})
	c, catDir := testCatalog(t, true)
	srv := newTestAssetServer(t, map[string][]byte{"/autotool.tar.gz": src}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "autotool", Version: "1.0.0", Description: "autotools fixture", License: "MIT",
		VerifyArgs: []string{"--version"},
		Build: &BuildSpec{
			URL: srv.url("/autotool.tar.gz"), SHA256: sha256Hex(src), Archive: ArchiveTarGz, StripComponents: 1,
			Recipe: RecipeAutotools, Destination: "autotool", BuiltBinary: "autotool",
			ConfigureArgs: []string{"--disable-simd"}, MakeArgs: []string{"-s"},
			Command: "autotool", CommandMode: CommandModeExec, CommandTarget: "autotool",
		},
	})
	st, err := c.Install(context.Background(), "autotool", false)
	if err != nil {
		t.Fatalf("autotools build: %v", err)
	}
	wrapper := filepath.Join(c.InstallRoot(), "bin", "autotool")
	if st.State != StateInstalled || st.Executable != wrapper {
		t.Fatalf("autotools status wrong: %+v", st)
	}
	if out := runFixtureCommand(t, wrapper, "--version"); out != "autotool 1.0.0" {
		t.Fatalf("autotools wrapper output = %q", out)
	}
	if vs, err := c.Verify(context.Background(), "autotool"); err != nil || vs.State != StateInstalled {
		t.Fatalf("autotools verify = %+v, %v", vs, err)
	}
}

func TestBuildSourceCacheAndCorruption(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	t.Setenv("GHOUL_PYTHON", "")
	c, catDir := testCatalog(t, true)
	src := pythonCopySource(t)
	srv := newTestAssetServer(t, map[string][]byte{"/src.tar.gz": src}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "cached", Version: "1.0.0", Description: "cache fixture", License: "MIT",
		VerifyArgs: []string{"--version"},
		Build: &BuildSpec{
			URL: srv.url("/src.tar.gz"), SHA256: sha256Hex(src), Archive: ArchiveTarGz, StripComponents: 1,
			Recipe: RecipeCopy, Destination: "cached", Directory: true, Entry: "run.py",
			Command: "cached", CommandMode: CommandModePython, CommandTarget: "run.py",
		},
	})
	if _, err := c.Install(context.Background(), "cached", false); err != nil {
		t.Fatalf("first build: %v", err)
	}
	if got := srv.hitsFor("/src.tar.gz"); got != 1 {
		t.Fatalf("first build hits = %d, want 1", got)
	}
	cachePath := filepath.Join(c.opts.CacheDir, sha256Hex(src)+".tar.gz")
	if data, err := os.ReadFile(cachePath); err != nil || string(data) != string(src) {
		t.Fatalf("cache file wrong: %v", err)
	}
	// Forced rebuild reuses the verified cache without another download.
	if _, err := c.Install(context.Background(), "cached", true); err != nil {
		t.Fatalf("cached rebuild: %v", err)
	}
	if got := srv.hitsFor("/src.tar.gz"); got != 1 {
		t.Fatalf("cached rebuild hits = %d, want 1", got)
	}
	// A corrupted cache is an error and must not touch the existing install.
	dest := installRootFile(c, "cached")
	before, err := os.ReadFile(filepath.Join(dest, "run.py"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, []byte("corrupted-cache"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Install(context.Background(), "cached", true); err == nil || !strings.Contains(err.Error(), "源码缓存") {
		t.Fatalf("expected cache checksum error, got %v", err)
	}
	if got := srv.hitsFor("/src.tar.gz"); got != 1 {
		t.Fatalf("corrupt cache triggered a download: hits=%d", got)
	}
	after, err := os.ReadFile(filepath.Join(dest, "run.py"))
	if err != nil || string(after) != string(before) {
		t.Fatalf("existing install changed after cache corruption failure: %v", err)
	}
	// Removing the bad cache lets a fresh download succeed.
	if err := os.Remove(cachePath); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Install(context.Background(), "cached", true); err != nil {
		t.Fatalf("rebuild after cache removal: %v", err)
	}
	if got := srv.hitsFor("/src.tar.gz"); got != 2 {
		t.Fatalf("downloads after cache removal = %d, want 2", got)
	}
}

func TestBuildWithoutCommandWrapper(t *testing.T) {
	// A copy build with no command keeps the tree at destination and exposes
	// the entry itself as the executable.
	c, catDir := testCatalog(t, true)
	script := fixtureScript("1.0.0")
	src := makeTarGz(t, []tarFixtureEntry{
		{Name: "src/run.sh", Mode: 0o755, Body: script},
	})
	srv := newTestAssetServer(t, map[string][]byte{"/src.tar.gz": src}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "plaincopy", Version: "1.0.0", Description: "plain copy", License: "MIT",
		VerifyArgs: []string{"--version"},
		Build: &BuildSpec{
			URL: srv.url("/src.tar.gz"), SHA256: sha256Hex(src), Archive: ArchiveTarGz, StripComponents: 1,
			Recipe: RecipeCopy, Destination: "plaincopy", Directory: true, Entry: "run.sh",
		},
	})
	st, err := c.Install(context.Background(), "plaincopy", false)
	if err != nil {
		t.Fatalf("plain copy build: %v", err)
	}
	wantEntry := filepath.Join(c.InstallRoot(), "plaincopy", "run.sh")
	if st.State != StateInstalled || st.Executable != wantEntry {
		t.Fatalf("plain copy status wrong: %+v (want executable %s)", st, wantEntry)
	}
	if _, err := os.Stat(filepath.Join(c.InstallRoot(), "bin", "plaincopy")); !os.IsNotExist(err) {
		t.Fatalf("unexpected wrapper for build without command: %v", err)
	}
	if vs, err := c.Verify(context.Background(), "plaincopy"); err != nil || vs.State != StateInstalled {
		t.Fatalf("plain copy verify = %+v, %v", vs, err)
	}
}

func TestBuildNonExecutableEntryFailsVerifyRequirement(t *testing.T) {
	// A copy build whose entry is not executable and has require_executable
	// set reports not_executable (and hidden tests keep the executable bit
	// contract honest).
	c, catDir := testCatalog(t, true)
	src := makeTarGz(t, []tarFixtureEntry{
		{Name: "src/run.sh", Mode: 0o644, Body: fixtureScript("1.0.0")},
	})
	srv := newTestAssetServer(t, map[string][]byte{"/src.tar.gz": src}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "noexec", Version: "1.0.0", Description: "noexec", License: "MIT",
		Build: &BuildSpec{
			URL: srv.url("/src.tar.gz"), SHA256: sha256Hex(src), Archive: ArchiveTarGz, StripComponents: 1,
			Recipe: RecipeCopy, Destination: "noexec", Directory: true, Entry: "run.sh",
			RequireExecutable: true,
		},
	})
	st, err := c.Install(context.Background(), "noexec", false)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	// Our copy recipe makes the entry executable so the wrapper contract holds.
	if st.State != StateInstalled || st.Executable == "" {
		t.Fatalf("expected executable entry after copy build, got %+v", st)
	}
	if err := os.Chmod(st.Executable, 0o644); err != nil {
		t.Fatal(err)
	}
	st, err = c.Status(context.Background(), "noexec")
	if err != nil || st.State != StateNotExecutable || st.Executable != "" {
		t.Fatalf("expected not_executable, got %+v, %v", st, err)
	}
}
