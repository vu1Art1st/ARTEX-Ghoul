package toolcatalog

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func otherArchitecture() string {
	if CurrentArchitecture() == "linux-arm64" {
		return "linux-amd64"
	}
	return "linux-arm64"
}

func TestListStatusMissingAndUnknown(t *testing.T) {
	c, catDir := testCatalog(t, false)
	script := fixtureScript("1.2.3")
	srv := newTestAssetServer(t, map[string][]byte{"/fixture": script}, nil, nil)
	m := Manifest{
		Name: "fixture", Version: "1.2.3", Description: "fixture direct tool", License: "MIT",
		VerifyArgs: []string{"--version"},
		Artifacts: map[string]Artifact{
			CurrentArchitecture(): {URL: srv.url("/fixture"), SHA256: sha256Hex(script), Destination: "fixture", Mode: "0755"},
		},
	}
	writeManifest(t, catDir, m)

	list, err := c.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 || list[0].Name != "fixture" {
		t.Fatalf("unexpected list: %+v", list)
	}
	st := list[0]
	if st.State != StateMissing || st.Installed || !st.Installable || st.Executable != "" {
		t.Fatalf("missing status wrong: %+v", st)
	}
	if st.Architecture != CurrentArchitecture() || st.Source != SourceArtifact || st.SHA256 != sha256Hex(script) {
		t.Fatalf("status metadata wrong: %+v", st)
	}
	if st.License != "MIT" || st.Version != "1.2.3" || st.Description == "" {
		t.Fatalf("status fields wrong: %+v", st)
	}

	// Case-insensitive lookup works; unknown names wrap ErrNotFound.
	if _, err := c.Status(context.Background(), "FIXTURE"); err != nil {
		t.Fatalf("case-insensitive status: %v", err)
	}
	if _, err := c.Status(context.Background(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if _, err := c.Install(context.Background(), "nope", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound on install, got %v", err)
	}
	// Verify of an uninstalled tool is a read-only no-op returning missing.
	vs, err := c.Verify(context.Background(), "fixture")
	if err != nil || vs.State != StateMissing || vs.Installed {
		t.Fatalf("verify missing = %+v, %v", vs, err)
	}
}

func TestInstallVerifyTamperAndState(t *testing.T) {
	c, catDir := testCatalog(t, false)
	script := fixtureScript("1.2.3")
	srv := newTestAssetServer(t, map[string][]byte{"/fixture": script}, nil, nil)
	m := Manifest{
		Name: "fixture", Version: "1.2.3", Description: "fixture direct tool", License: "MIT",
		VerifyArgs: []string{"--version"},
		Artifacts: map[string]Artifact{
			CurrentArchitecture(): {URL: srv.url("/fixture"), SHA256: sha256Hex(script), Destination: "fixture", Mode: "0755"},
		},
	}
	writeManifest(t, catDir, m)

	st, err := c.Install(context.Background(), "fixture", false)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	dest := installRootFile(c, "fixture")
	if st.State != StateInstalled || !st.Installed || st.InstalledVersion != "1.2.3" {
		t.Fatalf("install status wrong: %+v", st)
	}
	if st.Executable != dest {
		t.Fatalf("executable = %q, want %q", st.Executable, dest)
	}
	info, err := os.Stat(dest)
	if err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("installed file missing or not executable: %v, %v", info, err)
	}
	stateFile := filepath.Join(c.opts.StateDir, "fixture.json")
	state, err := c.readState("fixture")
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if state.Name != "fixture" || state.Version != "1.2.3" || state.Source != SourceArtifact || state.SHA256 != sha256Hex(script) || state.InstalledSHA256 != sha256Hex(script) || state.InstalledAt == "" {
		t.Fatalf("state record wrong: %+v", state)
	}
	if raw, err := os.ReadFile(stateFile); err != nil || !strings.Contains(string(raw), "\"installedSHA256\"") {
		t.Fatalf("state file not written at %s: %v", stateFile, err)
	}
	if info, err := os.Stat(stateFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode = %v, %v; want 0600", info, err)
	}

	// Verify passes for an intact install.
	vs, err := c.Verify(context.Background(), "fixture")
	if err != nil || vs.State != StateInstalled || !vs.Installed {
		t.Fatalf("verify installed = %+v, %v", vs, err)
	}
	if !strings.Contains(vs.Detail, "SHA256") || !strings.Contains(vs.Detail, "健康检查") {
		t.Fatalf("verify detail = %q", vs.Detail)
	}

	// Tamper with the installed bytes: Verify must report checksum_mismatch.
	if err := os.WriteFile(dest, []byte("#!/bin/sh\necho tampered\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	vs, err = c.Verify(context.Background(), "fixture")
	if err != nil {
		t.Fatalf("verify tampered: %v", err)
	}
	if vs.State != StateChecksumMismatch {
		t.Fatalf("expected checksum_mismatch, got %+v", vs)
	}
	if !strings.Contains(vs.Detail, "篡改") && !strings.Contains(vs.Detail, "不一致") {
		t.Fatalf("tamper detail not readable: %q", vs.Detail)
	}

	// Forced reinstall repairs the tampered file; state is rewritten.
	st, err = c.Install(context.Background(), "fixture", true)
	if err != nil {
		t.Fatalf("force reinstall: %v", err)
	}
	if st.State != StateInstalled {
		t.Fatalf("force reinstall state = %+v", st)
	}
	vs, err = c.Verify(context.Background(), "fixture")
	if err != nil || vs.State != StateInstalled {
		t.Fatalf("verify after reinstall = %+v, %v", vs, err)
	}
}

func TestInstallNoAutoUpgradeUnlessForced(t *testing.T) {
	c, catDir := testCatalog(t, false)
	v1 := fixtureScript("1.2.3")
	v2 := fixtureScript("2.0.0")
	srv := newTestAssetServer(t, map[string][]byte{"/v1": v1, "/v2": v2}, nil, nil)
	build := func(version, path string, data []byte) Manifest {
		return Manifest{
			Name: "fixture", Version: version, Description: "fixture direct tool", License: "MIT",
			VerifyArgs: []string{"--version"},
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url(path), SHA256: sha256Hex(data), Destination: "fixture", Mode: "0755"},
			},
		}
	}
	writeManifest(t, catDir, build("1.2.3", "/v1", v1))
	if _, err := c.Install(context.Background(), "fixture", false); err != nil {
		t.Fatalf("install v1: %v", err)
	}
	// Publish v2 in the manifest: Status must flag update_required without
	// touching the installed file.
	writeManifest(t, catDir, build("2.0.0", "/v2", v2))
	st, err := c.Status(context.Background(), "fixture")
	if err != nil {
		t.Fatalf("status v2: %v", err)
	}
	if st.State != StateUpdateRequired || st.InstalledVersion != "1.2.3" || st.Version != "2.0.0" {
		t.Fatalf("expected update_required, got %+v", st)
	}
	// Verify keeps update_required and still runs the health check.
	vs, err := c.Verify(context.Background(), "fixture")
	if err != nil || vs.State != StateUpdateRequired {
		t.Fatalf("verify update_required = %+v, %v", vs, err)
	}
	if !strings.Contains(vs.Detail, "健康检查通过") {
		t.Fatalf("verify detail = %q", vs.Detail)
	}
	// Non-forced Install is a no-op: v2 is never downloaded.
	st, err = c.Install(context.Background(), "fixture", false)
	if err != nil {
		t.Fatalf("no-op install: %v", err)
	}
	if st.State != StateUpdateRequired {
		t.Fatalf("non-forced install should keep update_required, got %+v", st)
	}
	if got := srv.hitsFor("/v2"); got != 0 {
		t.Fatalf("non-forced install downloaded v2 %d times", got)
	}
	// Forced install upgrades to v2.
	st, err = c.Install(context.Background(), "fixture", true)
	if err != nil {
		t.Fatalf("forced upgrade: %v", err)
	}
	if st.State != StateInstalled || st.InstalledVersion != "2.0.0" || st.Version != "2.0.0" {
		t.Fatalf("forced upgrade status = %+v", st)
	}
	if got := srv.hitsFor("/v2"); got != 1 {
		t.Fatalf("forced install hits = %d, want 1", got)
	}
	if vs, err = c.Verify(context.Background(), "fixture"); err != nil || vs.State != StateInstalled {
		t.Fatalf("verify v2 = %+v, %v", vs, err)
	}
}

func TestChecksumMismatchLeavesNoFiles(t *testing.T) {
	c, catDir := testCatalog(t, false)
	good := fixtureScript("1.2.3")
	tampered := fixtureScript("9.9.9")
	srv := newTestAssetServer(t, map[string][]byte{"/fixture": tampered}, nil, nil)
	m := Manifest{
		Name: "fixture", Version: "1.2.3", Description: "fixture direct tool", License: "MIT",
		Artifacts: map[string]Artifact{
			CurrentArchitecture(): {URL: srv.url("/fixture"), SHA256: sha256Hex(good), Destination: "fixture", Mode: "0755"},
		},
	}
	writeManifest(t, catDir, m)

	st, err := c.Install(context.Background(), "fixture", false)
	if err == nil || !strings.Contains(err.Error(), "SHA256 mismatch") {
		t.Fatalf("expected checksum mismatch error, got st=%+v err=%v", st, err)
	}
	dest := installRootFile(c, "fixture")
	if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
		t.Fatalf("destination exists after checksum failure: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(c.opts.StateDir, "fixture.json")); !os.IsNotExist(statErr) {
		t.Fatalf("state file exists after checksum failure: %v", statErr)
	}
	requireNoStagingLeftovers(t, c.InstallRoot())
	requireNoStagingLeftovers(t, c.opts.StateDir)

	// Pre-existing install survives a failed forced update byte-for-byte.
	goodSrv := newTestAssetServer(t, map[string][]byte{"/good": good}, nil, nil)
	goodManifest := Manifest{
		Name: "keeper", Version: "1.0.0", Description: "keeper", License: "MIT",
		Artifacts: map[string]Artifact{
			CurrentArchitecture(): {URL: goodSrv.url("/good"), SHA256: sha256Hex(good), Destination: "keeper", Mode: "0755"},
		},
	}
	writeManifest(t, catDir, goodManifest)
	if _, err := c.Install(context.Background(), "keeper", false); err != nil {
		t.Fatalf("install keeper: %v", err)
	}
	keeperPath := installRootFile(c, "keeper")
	before, err := os.ReadFile(keeperPath)
	if err != nil {
		t.Fatal(err)
	}
	// Same manifest name, but the server now serves tampered bytes.
	badSrv := newTestAssetServer(t, map[string][]byte{"/bad": tampered}, nil, nil)
	updated := goodManifest
	updated.Version = "1.1.0"
	updated.Artifacts = map[string]Artifact{
		CurrentArchitecture(): {URL: badSrv.url("/bad"), SHA256: sha256Hex(good), Destination: "keeper", Mode: "0755"},
	}
	writeManifest(t, catDir, updated)
	if _, err := c.Install(context.Background(), "keeper", true); err == nil || !strings.Contains(err.Error(), "SHA256 mismatch") {
		t.Fatalf("expected forced-update mismatch, got %v", err)
	}
	after, err := os.ReadFile(keeperPath)
	if err != nil || string(after) != string(before) {
		t.Fatalf("existing install changed after failed forced update: %q vs %q (%v)", after, before, err)
	}
	requireNoStagingLeftovers(t, c.InstallRoot())
	requireNoStagingLeftovers(t, c.opts.StateDir)
}

func TestDownloadFailuresLeaveNoFiles(t *testing.T) {
	t.Run("http error", func(t *testing.T) {
		c, catDir := testCatalog(t, false)
		srv := newTestAssetServer(t, nil, nil, map[string]int{"/fixture": http.StatusInternalServerError})
		script := fixtureScript("1.0.0")
		writeManifest(t, catDir, Manifest{
			Name: "fixture", Version: "1.0.0", Description: "fixture", License: "MIT",
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url("/fixture"), SHA256: sha256Hex(script), Destination: "fixture", Mode: "0755"},
			},
		})
		if _, err := c.Install(context.Background(), "fixture", false); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
			t.Fatalf("expected HTTP 500 error, got %v", err)
		}
		if _, statErr := os.Stat(installRootFile(c, "fixture")); !os.IsNotExist(statErr) {
			t.Fatalf("destination exists after HTTP failure: %v", statErr)
		}
		requireNoStagingLeftovers(t, c.InstallRoot())
	})

	t.Run("oversized download", func(t *testing.T) {
		old := maxArtifactBytes
		maxArtifactBytes = 8
		t.Cleanup(func() { maxArtifactBytes = old })
		c, catDir := testCatalog(t, false)
		big := []byte("0123456789abcdef")
		srv := newTestAssetServer(t, map[string][]byte{"/fixture": big}, nil, nil)
		writeManifest(t, catDir, Manifest{
			Name: "fixture", Version: "1.0.0", Description: "fixture", License: "MIT",
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url("/fixture"), SHA256: sha256Hex(big), Destination: "fixture", Mode: "0755"},
			},
		})
		if _, err := c.Install(context.Background(), "fixture", false); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected size-limit error, got %v", err)
		}
		if _, statErr := os.Stat(installRootFile(c, "fixture")); !os.IsNotExist(statErr) {
			t.Fatalf("destination exists after oversized download: %v", statErr)
		}
	})

	t.Run("context canceled download", func(t *testing.T) {
		c, catDir := testCatalog(t, false)
		script := fixtureScript("1.0.0")
		srv := newTestAssetServer(t, map[string][]byte{"/fixture": script}, nil, nil)
		writeManifest(t, catDir, Manifest{
			Name: "fixture", Version: "1.0.0", Description: "fixture", License: "MIT",
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url("/fixture"), SHA256: sha256Hex(script), Destination: "fixture", Mode: "0755"},
			},
		})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := c.Install(ctx, "fixture", false); err == nil {
			t.Fatal("expected canceled install error")
		}
	})
}

func TestDownloadRedirectPolicy(t *testing.T) {
	t.Run("loopback redirect allowed", func(t *testing.T) {
		c, catDir := testCatalog(t, false)
		script := fixtureScript("3.0.0")
		srv := newTestAssetServer(t,
			map[string][]byte{"/real": script},
			map[string]string{"/start": "/real"},
			nil,
		)
		writeManifest(t, catDir, Manifest{
			Name: "fixture", Version: "3.0.0", Description: "fixture", License: "MIT",
			VerifyArgs: []string{"--version"},
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url("/start"), SHA256: sha256Hex(script), Destination: "fixture", Mode: "0755"},
			},
		})
		st, err := c.Install(context.Background(), "fixture", false)
		if err != nil || st.State != StateInstalled {
			t.Fatalf("loopback redirect install = %+v, %v", st, err)
		}
		if srv.hitsFor("/start") != 1 || srv.hitsFor("/real") != 1 {
			t.Fatalf("unexpected hits: start=%d real=%d", srv.hitsFor("/start"), srv.hitsFor("/real"))
		}
	})

	t.Run("redirect downgrade to plain http rejected", func(t *testing.T) {
		c, catDir := testCatalog(t, false)
		script := fixtureScript("1.0.0")
		// Redirect target is non-loopback http; CheckRedirect must reject it
		// before any dial/DNS attempt is made.
		srv := newTestAssetServer(t, nil, map[string]string{"/start": "http://example.invalid/evil"}, nil)
		writeManifest(t, catDir, Manifest{
			Name: "fixture", Version: "1.0.0", Description: "fixture", License: "MIT",
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url("/start"), SHA256: sha256Hex(script), Destination: "fixture", Mode: "0755"},
			},
		})
		_, err := c.Install(context.Background(), "fixture", false)
		if err == nil || !strings.Contains(err.Error(), "redirect") {
			t.Fatalf("expected redirect policy error, got %v", err)
		}
		if _, statErr := os.Stat(installRootFile(c, "fixture")); !os.IsNotExist(statErr) {
			t.Fatalf("destination exists after redirect rejection: %v", statErr)
		}
	})

	t.Run("custom client redirect policy is still wrapped", func(t *testing.T) {
		c, catDir := testCatalog(t, false)
		c.client = newDownloadClient(&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return nil }})
		script := fixtureScript("1.0.0")
		srv := newTestAssetServer(t, nil, map[string]string{"/start": "http://example.invalid/evil"}, nil)
		writeManifest(t, catDir, Manifest{
			Name: "fixture", Version: "1.0.0", Description: "fixture", License: "MIT",
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url("/start"), SHA256: sha256Hex(script), Destination: "fixture", Mode: "0755"},
			},
		})
		if _, err := c.Install(context.Background(), "fixture", false); err == nil || !strings.Contains(err.Error(), "redirect") {
			t.Fatalf("custom client bypassed redirect policy: %v", err)
		}
	})

	t.Run("default client timeout is five minutes", func(t *testing.T) {
		c := New(Options{})
		if c.client.Timeout != 5*time.Minute {
			t.Fatalf("default timeout = %v, want 5m", c.client.Timeout)
		}
	})
}

func TestVerifyDefaultHelpAndFailureStates(t *testing.T) {
	t.Run("default --help", func(t *testing.T) {
		c, catDir := testCatalog(t, false)
		helpOnly := []byte("#!/bin/sh\nif [ \"$1\" = \"--help\" ]; then echo usage; exit 0; fi\necho nope >&2; exit 2\n")
		srv := newTestAssetServer(t, map[string][]byte{"/tool": helpOnly}, nil, nil)
		writeManifest(t, catDir, Manifest{
			Name: "helptool", Version: "1.0.0", Description: "help only", License: "MIT",
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url("/tool"), SHA256: sha256Hex(helpOnly), Destination: "helptool", Mode: "0755"},
			},
		})
		if _, err := c.Install(context.Background(), "helptool", false); err != nil {
			t.Fatalf("install: %v", err)
		}
		vs, err := c.Verify(context.Background(), "helptool")
		if err != nil || vs.State != StateInstalled {
			t.Fatalf("default --help verify = %+v, %v", vs, err)
		}
	})

	t.Run("failing verify command", func(t *testing.T) {
		c, catDir := testCatalog(t, false)
		script := fixtureScript("1.0.0")
		srv := newTestAssetServer(t, map[string][]byte{"/tool": script}, nil, nil)
		writeManifest(t, catDir, Manifest{
			Name: "failing", Version: "1.0.0", Description: "failing verify", License: "MIT",
			VerifyArgs: []string{"--fail"},
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url("/tool"), SHA256: sha256Hex(script), Destination: "failing", Mode: "0755"},
			},
		})
		if _, err := c.Install(context.Background(), "failing", false); err != nil {
			t.Fatalf("install: %v", err)
		}
		vs, err := c.Verify(context.Background(), "failing")
		if err != nil {
			t.Fatalf("verify returned error: %v", err)
		}
		if vs.State != StateVerifyFailed {
			t.Fatalf("expected verify_failed, got %+v", vs)
		}
		if !strings.Contains(vs.Detail, "boom") || !strings.Contains(vs.Detail, "健康检查失败") {
			t.Fatalf("verify_failed detail not readable: %q", vs.Detail)
		}
		// Status only stats; it still reports installed until Verify runs.
		st, err := c.Status(context.Background(), "failing")
		if err != nil || st.State != StateInstalled {
			t.Fatalf("status after verify failure = %+v, %v", st, err)
		}
	})
}

func TestNotExecutableAndDataOnlyArtifacts(t *testing.T) {
	t.Run("executable artifact made non-executable", func(t *testing.T) {
		c, catDir := testCatalog(t, false)
		script := fixtureScript("1.0.0")
		srv := newTestAssetServer(t, map[string][]byte{"/tool": script}, nil, nil)
		writeManifest(t, catDir, Manifest{
			Name: "fixture", Version: "1.0.0", Description: "fixture", License: "MIT",
			VerifyArgs: []string{"--version"},
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url("/tool"), SHA256: sha256Hex(script), Destination: "fixture", Mode: "0755"},
			},
		})
		if _, err := c.Install(context.Background(), "fixture", false); err != nil {
			t.Fatalf("install: %v", err)
		}
		if err := os.Chmod(installRootFile(c, "fixture"), 0o644); err != nil {
			t.Fatal(err)
		}
		st, err := c.Status(context.Background(), "fixture")
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if st.State != StateNotExecutable || st.Executable != "" || !st.Installed {
			t.Fatalf("expected not_executable with empty executable path, got %+v", st)
		}
		vs, err := c.Verify(context.Background(), "fixture")
		if err != nil || vs.State != StateNotExecutable {
			t.Fatalf("verify not_executable = %+v, %v", vs, err)
		}
	})

	t.Run("data-only jar", func(t *testing.T) {
		c, catDir := testCatalog(t, false)
		jar := []byte("PK\x03\x04fixture-jar-bytes")
		srv := newTestAssetServer(t, map[string][]byte{"/gsl5.jar": jar}, nil, nil)
		writeManifest(t, catDir, Manifest{
			Name: "godzilla", Version: "3.1.9.2", Description: "jar fixture", License: "GSL5 (authorized use)",
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url("/gsl5.jar"), SHA256: sha256Hex(jar), Destination: "gsl5.jar", Mode: "0644"},
			},
		})
		st, err := c.Install(context.Background(), "godzilla", false)
		if err != nil {
			t.Fatalf("install jar: %v", err)
		}
		if st.State != StateInstalled || !st.Installed || st.Executable != "" || st.InstalledVersion != "3.1.9.2" {
			t.Fatalf("jar status wrong: %+v", st)
		}
		info, err := os.Stat(installRootFile(c, "gsl5.jar"))
		if err != nil || info.Mode().Perm() != 0o644 {
			t.Fatalf("jar mode = %v, %v; want 0644", info, err)
		}
		vs, err := c.Verify(context.Background(), "godzilla")
		if err != nil || vs.State != StateInstalled || !strings.Contains(vs.Detail, "SHA256") {
			t.Fatalf("jar verify = %+v, %v", vs, err)
		}
		// Tamper with the JAR: checksum_mismatch.
		if err := os.WriteFile(installRootFile(c, "gsl5.jar"), []byte("tampered"), 0o644); err != nil {
			t.Fatal(err)
		}
		vs, err = c.Verify(context.Background(), "godzilla")
		if err != nil || vs.State != StateChecksumMismatch {
			t.Fatalf("jar tamper verify = %+v, %v", vs, err)
		}
	})
}

func TestUnsupportedArchitecture(t *testing.T) {
	c, catDir := testCatalog(t, false)
	script := fixtureScript("1.0.0")
	srv := newTestAssetServer(t, map[string][]byte{"/tool": script}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "otherarch", Version: "1.0.0", Description: "only other arch", License: "MIT",
		Artifacts: map[string]Artifact{
			otherArchitecture(): {URL: srv.url("/tool"), SHA256: sha256Hex(script), Destination: "otherarch", Mode: "0755"},
		},
	})
	st, err := c.Status(context.Background(), "otherarch")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if st.State != StateUnsupported || st.Installable || st.Installed || st.Detail == "" {
		t.Fatalf("expected unsupported, got %+v", st)
	}
	if _, err := c.Install(context.Background(), "otherarch", false); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected ErrUnsupported, got %v", err)
	}
	vs, err := c.Verify(context.Background(), "otherarch")
	if err != nil || vs.State != StateUnsupported {
		t.Fatalf("verify unsupported = %+v, %v", vs, err)
	}
	list, err := c.List(context.Background())
	if err != nil || len(list) != 1 || list[0].State != StateUnsupported {
		t.Fatalf("list unsupported = %+v, %v", list, err)
	}
}

func TestDirectoryArtifactInstallAndTamper(t *testing.T) {
	c, catDir := testCatalog(t, false)
	script := fixtureScript("1.5.7")
	zipData := makeZip(t, []zipFixtureEntry{
		{Name: "pkg/", Mode: os.ModeDir | 0o755},
		{Name: "pkg/bin/jadx", Mode: 0o644, Body: script}, // deliberately not executable in the archive
		{Name: "pkg/lib/app.jar", Mode: 0o644, Body: []byte("jar-data")},
		{Name: "pkg/README.md", Mode: 0o644, Body: []byte("readme")},
	})
	srv := newTestAssetServer(t, map[string][]byte{"/jadx.zip": zipData}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "jadx", Version: "1.5.7", Description: "jar dir fixture", License: "Apache-2.0",
		VerifyArgs: []string{"--version"},
		Artifacts: map[string]Artifact{
			CurrentArchitecture(): {
				URL: srv.url("/jadx.zip"), SHA256: sha256Hex(zipData), Destination: "jadx",
				Archive: ArchiveZip, Directory: true, Entry: "bin/jadx", StripComponents: 1,
			},
		},
	})
	st, err := c.Install(context.Background(), "jadx", false)
	if err != nil {
		t.Fatalf("install dir: %v", err)
	}
	dest := installRootFile(c, "jadx")
	entry := filepath.Join(dest, "bin", "jadx")
	if st.State != StateInstalled || st.Executable != entry {
		t.Fatalf("dir status wrong: %+v (want entry %s)", st, entry)
	}
	if info, err := os.Stat(entry); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("entry not executable: %v, %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "lib", "app.jar")); err != nil {
		t.Fatalf("nested file missing: %v", err)
	}
	requireNoStagingLeftovers(t, c.InstallRoot())
	var state installState
	if state, err = c.readState("jadx"); err != nil || state.InstalledSHA256 == "" {
		t.Fatalf("dir state record missing hash: %+v, %v", state, err)
	}
	vs, err := c.Verify(context.Background(), "jadx")
	if err != nil || vs.State != StateInstalled {
		t.Fatalf("dir verify = %+v, %v", vs, err)
	}
	// Tamper an extra file inside the tree.
	if err := os.WriteFile(filepath.Join(dest, "lib", "evil.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	vs, err = c.Verify(context.Background(), "jadx")
	if err != nil || vs.State != StateChecksumMismatch {
		t.Fatalf("dir tamper verify = %+v, %v", vs, err)
	}
	// Forced reinstall restores the exact tree.
	if _, err := c.Install(context.Background(), "jadx", true); err != nil {
		t.Fatalf("force reinstall dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "lib", "evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("tampered file survived forced reinstall: %v", err)
	}
	if vs, err = c.Verify(context.Background(), "jadx"); err != nil || vs.State != StateInstalled {
		t.Fatalf("dir verify after reinstall = %+v, %v", vs, err)
	}
}

func TestDirectoryArtifactFailureCleanup(t *testing.T) {
	t.Run("traversal inside archive", func(t *testing.T) {
		c, catDir := testCatalog(t, false)
		zipData := makeZip(t, []zipFixtureEntry{
			{Name: "pkg/bin/tool", Mode: 0o755, Body: fixtureScript("1.0.0")},
			{Name: "pkg/../../escape.txt", Mode: 0o644, Body: []byte("escape")},
		})
		srv := newTestAssetServer(t, map[string][]byte{"/tool.zip": zipData}, nil, nil)
		writeManifest(t, catDir, Manifest{
			Name: "badtree", Version: "1.0.0", Description: "bad tree", License: "MIT",
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url("/tool.zip"), SHA256: sha256Hex(zipData), Destination: "badtree", Archive: ArchiveZip, Directory: true, Entry: "bin/tool", StripComponents: 1},
			},
		})
		if _, err := c.Install(context.Background(), "badtree", false); err == nil {
			t.Fatal("expected traversal archive error")
		}
		if _, err := os.Stat(installRootFile(c, "badtree")); !os.IsNotExist(err) {
			t.Fatalf("destination exists after failed directory extraction: %v", err)
		}
		if _, err := os.Stat(filepath.Join(c.InstallRoot(), "..", "escape.txt")); !os.IsNotExist(err) {
			t.Fatalf("escape file written outside root: %v", err)
		}
		requireNoStagingLeftovers(t, c.InstallRoot())
	})

	t.Run("missing entry", func(t *testing.T) {
		c, catDir := testCatalog(t, false)
		zipData := makeZip(t, []zipFixtureEntry{
			{Name: "pkg/README.md", Mode: 0o644, Body: []byte("readme")},
		})
		srv := newTestAssetServer(t, map[string][]byte{"/tool.zip": zipData}, nil, nil)
		writeManifest(t, catDir, Manifest{
			Name: "noentry", Version: "1.0.0", Description: "no entry", License: "MIT",
			Artifacts: map[string]Artifact{
				CurrentArchitecture(): {URL: srv.url("/tool.zip"), SHA256: sha256Hex(zipData), Destination: "noentry", Archive: ArchiveZip, Directory: true, Entry: "bin/tool", StripComponents: 1},
			},
		})
		if _, err := c.Install(context.Background(), "noentry", false); err == nil || !strings.Contains(err.Error(), "入口文件") {
			t.Fatalf("expected missing-entry error, got %v", err)
		}
		if _, err := os.Stat(installRootFile(c, "noentry")); !os.IsNotExist(err) {
			t.Fatalf("destination exists after missing entry: %v", err)
		}
		requireNoStagingLeftovers(t, c.InstallRoot())
	})
}

func TestGzipArchiveInstall(t *testing.T) {
	c, catDir := testCatalog(t, false)
	script := fixtureScript("1.13.1")
	gzData := makeGz(t, script)
	srv := newTestAssetServer(t, map[string][]byte{"/chisel.gz": gzData}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "chisel", Version: "1.13.1", Description: "gz fixture", License: "MIT",
		VerifyArgs: []string{"--version"},
		Artifacts: map[string]Artifact{
			CurrentArchitecture(): {URL: srv.url("/chisel.gz"), SHA256: sha256Hex(gzData), Destination: "chisel", Mode: "0755", Archive: ArchiveGz},
		},
	})
	st, err := c.Install(context.Background(), "chisel", false)
	if err != nil {
		t.Fatalf("install gz: %v", err)
	}
	if st.State != StateInstalled || st.Executable != installRootFile(c, "chisel") {
		t.Fatalf("gz status wrong: %+v", st)
	}
	info, err := os.Stat(installRootFile(c, "chisel"))
	if err != nil || info.Size() != int64(len(script)) || info.Mode().Perm() != 0o755 {
		t.Fatalf("gz output wrong: %v, %v", info, err)
	}
	if vs, err := c.Verify(context.Background(), "chisel"); err != nil || vs.State != StateInstalled {
		t.Fatalf("gz verify = %+v, %v", vs, err)
	}
}

func TestInstallRootSymlinkEscapeRejected(t *testing.T) {
	c, catDir := testCatalog(t, false)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(c.InstallRoot(), "link")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	script := fixtureScript("1.0.0")
	srv := newTestAssetServer(t, map[string][]byte{"/tool": script}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "escape", Version: "1.0.0", Description: "escape fixture", License: "MIT",
		Artifacts: map[string]Artifact{
			CurrentArchitecture(): {URL: srv.url("/tool"), SHA256: sha256Hex(script), Destination: "link/escape", Mode: "0755"},
		},
	})
	if _, err := c.Install(context.Background(), "escape", false); err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("expected symlink-escape rejection, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "escape")); !os.IsNotExist(err) {
		t.Fatalf("file written outside install root via symlink: %v", err)
	}
}

func TestForceReplaceTypeMismatch(t *testing.T) {
	c, catDir := testCatalog(t, false)
	// Pre-create a file where a directory artifact will be installed.
	root := c.InstallRoot()
	if err := os.WriteFile(filepath.Join(root, "tool"), []byte("old-file"), 0o644); err != nil {
		t.Fatal(err)
	}
	zipData := makeZip(t, []zipFixtureEntry{
		{Name: "bin/tool", Mode: 0o755, Body: fixtureScript("1.0.0")},
	})
	srv1 := newTestAssetServer(t, map[string][]byte{"/tool.zip": zipData}, nil, nil)
	manifest := Manifest{
		Name: "tool", Version: "1.0.0", Description: "dir tool", License: "MIT",
		Artifacts: map[string]Artifact{
			CurrentArchitecture(): {URL: srv1.url("/tool.zip"), SHA256: sha256Hex(zipData), Destination: "tool", Archive: ArchiveZip, Directory: true, Entry: "bin/tool"},
		},
	}
	writeManifest(t, catDir, manifest)
	// Without force, a type mismatch is an error, not a silent overwrite.
	if _, err := c.Install(context.Background(), "tool", false); err == nil || !strings.Contains(err.Error(), "类型与清单不一致") {
		t.Fatalf("expected type-mismatch error, got %v", err)
	}
	// With force, the directory replaces the file.
	st, err := c.Install(context.Background(), "tool", true)
	if err != nil {
		t.Fatalf("force dir over file: %v", err)
	}
	if st.State != StateInstalled || st.Executable != filepath.Join(root, "tool", "bin", "tool") {
		t.Fatalf("force dir status = %+v", st)
	}
	requireNoStagingLeftovers(t, root)
}

func TestCorruptStateSurfacesError(t *testing.T) {
	c, catDir := testCatalog(t, false)
	script := fixtureScript("1.0.0")
	srv := newTestAssetServer(t, map[string][]byte{"/tool": script}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "fixture", Version: "1.0.0", Description: "fixture", License: "MIT",
		Artifacts: map[string]Artifact{
			CurrentArchitecture(): {URL: srv.url("/tool"), SHA256: sha256Hex(script), Destination: "fixture", Mode: "0755"},
		},
	})
	if _, err := c.Install(context.Background(), "fixture", false); err != nil {
		t.Fatalf("install: %v", err)
	}
	if err := os.WriteFile(filepath.Join(c.opts.StateDir, "fixture.json"), []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Status(context.Background(), "fixture"); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("expected corrupt-state error from Status, got %v", err)
	}
	if _, err := c.Verify(context.Background(), "fixture"); err == nil {
		t.Fatal("expected corrupt-state error from Verify")
	}
	// List reports the per-tool failure as state "error" instead of failing.
	list, err := c.List(context.Background())
	if err != nil {
		t.Fatalf("list should not fail on per-tool state error: %v", err)
	}
	if len(list) != 1 || list[0].State != StateError || list[0].Detail == "" {
		t.Fatalf("expected state error in list, got %+v", list)
	}
	// A state file belonging to another tool is rejected as well.
	if err := os.WriteFile(filepath.Join(c.opts.StateDir, "fixture.json"), []byte("{\"name\":\"other\",\"version\":\"1.0.0\"}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Status(context.Background(), "fixture"); err == nil || !strings.Contains(err.Error(), "another tool") {
		t.Fatalf("expected ownership error, got %v", err)
	}
}

func TestCapabilitiesSkippedWhenUnprivileged(t *testing.T) {
	if processCanSetCapabilities() {
		t.Skip("running as root: capability application is exercised instead of the skip path")
	}
	c, catDir := testCatalog(t, false)
	script := fixtureScript("1.0.0")
	srv := newTestAssetServer(t, map[string][]byte{"/tool": script}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "captool", Version: "1.0.0", Description: "cap fixture", License: "MIT",
		VerifyArgs: []string{"--version"},
		Artifacts: map[string]Artifact{
			CurrentArchitecture(): {URL: srv.url("/tool"), SHA256: sha256Hex(script), Destination: "captool", Mode: "0755", Capabilities: []string{"cap_net_raw"}},
		},
	})
	st, err := c.Install(context.Background(), "captool", false)
	if err != nil {
		t.Fatalf("install with capabilities: %v", err)
	}
	if st.State != StateInstalled {
		t.Fatalf("expected installed, got %+v", st)
	}
	if !strings.Contains(st.Detail, "setcap skipped") {
		t.Fatalf("expected setcap skip warning in detail, got %q", st.Detail)
	}
	if vs, err := c.Verify(context.Background(), "captool"); err != nil || vs.State != StateInstalled {
		t.Fatalf("verify = %+v, %v", vs, err)
	}
}

func TestVerifyTimeoutProducesVerifyFailed(t *testing.T) {
	old := verifyTimeout
	verifyTimeout = 200 * time.Millisecond
	t.Cleanup(func() { verifyTimeout = old })

	c, catDir := testCatalog(t, false)
	// The tool sleeps far longer than the shortened verify budget.
	slow := []byte("#!/bin/sh\nsleep 5\necho done\n")
	srv := newTestAssetServer(t, map[string][]byte{"/slow": slow}, nil, nil)
	writeManifest(t, catDir, Manifest{
		Name: "slowtool", Version: "1.0.0", Description: "slow verify", License: "MIT",
		VerifyArgs: []string{"--version"},
		Artifacts: map[string]Artifact{
			CurrentArchitecture(): {URL: srv.url("/slow"), SHA256: sha256Hex(slow), Destination: "slowtool", Mode: "0755"},
		},
	})
	if _, err := c.Install(context.Background(), "slowtool", false); err != nil {
		t.Fatalf("install: %v", err)
	}
	start := time.Now()
	vs, err := c.Verify(context.Background(), "slowtool")
	if err != nil {
		t.Fatalf("verify returned error: %v", err)
	}
	if vs.State != StateVerifyFailed {
		t.Fatalf("expected verify_failed on timeout, got %+v", vs)
	}
	if !strings.Contains(vs.Detail, "timed out") {
		t.Fatalf("timeout detail = %q", vs.Detail)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("verify timeout was not enforced promptly: %v", elapsed)
	}
}
