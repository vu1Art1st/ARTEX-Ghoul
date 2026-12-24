package toolcatalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validArtifactFixture() Manifest {
	return Manifest{
		Name:        "fixture",
		Version:     "1.2.3",
		Description: "fixture tool",
		License:     "MIT",
		VerifyArgs:  []string{"--version"},
		Artifacts: map[string]Artifact{
			"linux-amd64": {
				URL:         "https://example.com/fixture.tar.gz",
				SHA256:      strings.Repeat("a", 64),
				Destination: "fixture",
				Mode:        "0755",
				Archive:     "tar.gz",
				Member:      "fixture",
			},
			"linux-arm64": {
				URL:         "https://example.com/fixture-arm64.tar.gz",
				SHA256:      strings.Repeat("b", 64),
				Destination: "fixture",
				Mode:        "0755",
				Archive:     "tar.gz",
				Member:      "fixture",
			},
		},
	}
}

func validBuildFixture() Manifest {
	return Manifest{
		Name:        "buildfixture",
		Version:     "1.0.0",
		Description: "fixture built from source",
		License:     "MIT",
		Build: &BuildSpec{
			URL:             "https://example.com/buildfixture.tar.gz",
			SHA256:          strings.Repeat("c", 64),
			Archive:         "tar.gz",
			StripComponents: 1,
			Recipe:          RecipeCopy,
			Destination:     "buildfixture",
			Directory:       true,
			Entry:           "run.sh",
		},
	}
}

func TestValidateManifestRejectsAndAccepts(t *testing.T) {
	good := []struct {
		name string
		mut  func(*Manifest)
	}{
		{"base artifact", func(*Manifest) {}},
		{"loopback http ipv4", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.URL = "http://127.0.0.1:8080/fixture.tar.gz"
			m.Artifacts["linux-amd64"] = a
		}},
		{"loopback localhost", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.URL = "http://localhost:9000/fixture.tar.gz"
			m.Artifacts["linux-amd64"] = a
		}},
		{"loopback ipv6", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.URL = "http://[::1]:9000/fixture.tar.gz"
			m.Artifacts["linux-amd64"] = a
		}},
		{"loopback 127.0.0.2", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.URL = "http://127.0.0.2:9000/fixture.tar.gz"
			m.Artifacts["linux-amd64"] = a
		}},
		{"mode 3 digits", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Mode = "755"
			m.Artifacts["linux-amd64"] = a
		}},
		{"data-only jar", func(m *Manifest) {
			m.Artifacts = map[string]Artifact{"linux-amd64": {
				URL: "https://example.com/lib.jar", SHA256: strings.Repeat("d", 64), Destination: "lib.jar", Mode: "0644",
			}}
		}},
		{"zip single member", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Archive = "zip"
			a.Member = "bin/tool"
			m.Artifacts["linux-amd64"] = a
		}},
		{"gz single file", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Archive = "gz"
			a.Member = ""
			m.Artifacts["linux-amd64"] = a
		}},
		{"direct file", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Archive = ""
			a.Member = ""
			m.Artifacts["linux-amd64"] = a
		}},
		{"zip directory with strip", func(m *Manifest) {
			m.Artifacts = map[string]Artifact{"linux-amd64": {
				URL: "https://example.com/dir.zip", SHA256: strings.Repeat("e", 64), Destination: "tool",
				Archive: "zip", Directory: true, Entry: "bin/tool", StripComponents: 2,
			}}
		}},
		{"cap_net_raw", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Capabilities = []string{"cap_net_raw"}
			m.Artifacts["linux-amd64"] = a
		}},
		{"no verify args", func(m *Manifest) { m.VerifyArgs = nil }},
		{"verify args with spaces and flags", func(m *Manifest) { m.VerifyArgs = []string{"--flag", "value with spaces", "-x=1"} }},
	}
	for _, tc := range good {
		t.Run("good/"+tc.name, func(t *testing.T) {
			m := validArtifactFixture()
			tc.mut(&m)
			if err := ValidateManifest(m); err != nil {
				t.Fatalf("expected valid manifest, got %v", err)
			}
		})
	}

	bad := []struct {
		name string
		mut  func(*Manifest)
	}{
		{"empty name", func(m *Manifest) { m.Name = "" }},
		{"uppercase name", func(m *Manifest) { m.Name = "Fixture" }},
		{"name with slash", func(m *Manifest) { m.Name = "a/b" }},
		{"name with traversal", func(m *Manifest) { m.Name = ".." }},
		{"name with space", func(m *Manifest) { m.Name = "a b" }},
		{"empty version", func(m *Manifest) { m.Version = "" }},
		{"version with slash", func(m *Manifest) { m.Version = "1/2" }},
		{"version with space", func(m *Manifest) { m.Version = "1 2" }},
		{"empty description", func(m *Manifest) { m.Description = "   " }},
		{"description control char", func(m *Manifest) { m.Description = "a\nb" }},
		{"empty license", func(m *Manifest) { m.License = "" }},
		{"verify arg empty", func(m *Manifest) { m.VerifyArgs = []string{""} }},
		{"verify arg newline", func(m *Manifest) { m.VerifyArgs = []string{"a\nb"} }},
		{"too many verify args", func(m *Manifest) {
			args := make([]string, 33)
			for i := range args {
				args[i] = "--x"
			}
			m.VerifyArgs = args
		}},
		{"no artifacts no build", func(m *Manifest) { m.Artifacts = nil }},
		{"bad arch key", func(m *Manifest) {
			m.Artifacts["amd64"] = m.Artifacts["linux-amd64"]
			delete(m.Artifacts, "linux-amd64")
		}},
		{"bad arch uppercase", func(m *Manifest) {
			m.Artifacts["Linux-amd64"] = m.Artifacts["linux-amd64"]
			delete(m.Artifacts, "linux-amd64")
		}},
		{"http non-loopback", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.URL = "http://example.com/fixture.tar.gz"
			m.Artifacts["linux-amd64"] = a
		}},
		{"http loopback lookalike host", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.URL = "http://127.0.0.1.evil.example/fixture.tar.gz"
			m.Artifacts["linux-amd64"] = a
		}},
		{"ftp url", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.URL = "ftp://example.com/fixture.tar.gz"
			m.Artifacts["linux-amd64"] = a
		}},
		{"file url", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.URL = "file:///etc/passwd"
			m.Artifacts["linux-amd64"] = a
		}},
		{"https without host", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.URL = "https:///fixture.tar.gz"
			m.Artifacts["linux-amd64"] = a
		}},
		{"url with credentials", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.URL = "https://user:pass@example.com/fixture.tar.gz"
			m.Artifacts["linux-amd64"] = a
		}},
		{"url with surrounding whitespace", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.URL = " https://example.com/fixture.tar.gz"
			m.Artifacts["linux-amd64"] = a
		}},
		{"url with internal space", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.URL = "https://example.com/fixture .tar.gz"
			m.Artifacts["linux-amd64"] = a
		}},
		{"missing sha256", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.SHA256 = ""
			m.Artifacts["linux-amd64"] = a
		}},
		{"short sha256", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.SHA256 = strings.Repeat("a", 63)
			m.Artifacts["linux-amd64"] = a
		}},
		{"non-hex sha256", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.SHA256 = strings.Repeat("g", 64)
			m.Artifacts["linux-amd64"] = a
		}},
		{"absolute destination", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Destination = "/tmp/fixture"
			m.Artifacts["linux-amd64"] = a
		}},
		{"traversal destination", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Destination = "../fixture"
			m.Artifacts["linux-amd64"] = a
		}},
		{"nested traversal destination", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Destination = "sub/../../fixture"
			m.Artifacts["linux-amd64"] = a
		}},
		{"non-clean destination", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Destination = "sub/../fixture"
			m.Artifacts["linux-amd64"] = a
		}},
		{"dot destination", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Destination = "."
			m.Artifacts["linux-amd64"] = a
		}},
		{"leading dot-slash destination", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Destination = "./fixture"
			m.Artifacts["linux-amd64"] = a
		}},
		{"backslash destination", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Destination = "a\\b"
			m.Artifacts["linux-amd64"] = a
		}},
		{"colon destination", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Destination = "c:fixture"
			m.Artifacts["linux-amd64"] = a
		}},
		{"invalid mode", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Mode = "0999"
			m.Artifacts["linux-amd64"] = a
		}},
		{"setuid mode", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Mode = "4755"
			m.Artifacts["linux-amd64"] = a
		}},
		{"unsupported archive", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Archive = "rar"
			m.Artifacts["linux-amd64"] = a
		}},
		{"uppercase archive", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Archive = "ZIP"
			a.Member = "fixture"
			m.Artifacts["linux-amd64"] = a
		}},
		{"directory without archive", func(m *Manifest) {
			m.Artifacts = map[string]Artifact{"linux-amd64": {
				URL: "https://example.com/x", SHA256: strings.Repeat("a", 64), Destination: "tool", Directory: true, Entry: "bin/tool",
			}}
		}},
		{"directory gz archive", func(m *Manifest) {
			m.Artifacts = map[string]Artifact{"linux-amd64": {
				URL: "https://example.com/x", SHA256: strings.Repeat("a", 64), Destination: "tool", Directory: true, Entry: "bin/tool", Archive: "gz",
			}}
		}},
		{"directory without entry", func(m *Manifest) {
			m.Artifacts = map[string]Artifact{"linux-amd64": {
				URL: "https://example.com/x.zip", SHA256: strings.Repeat("a", 64), Destination: "tool", Directory: true, Archive: "zip",
			}}
		}},
		{"directory traversal entry", func(m *Manifest) {
			m.Artifacts = map[string]Artifact{"linux-amd64": {
				URL: "https://example.com/x.zip", SHA256: strings.Repeat("a", 64), Destination: "tool", Directory: true, Entry: "../bin/tool", Archive: "zip",
			}}
		}},
		{"directory with member", func(m *Manifest) {
			m.Artifacts = map[string]Artifact{"linux-amd64": {
				URL: "https://example.com/x.zip", SHA256: strings.Repeat("a", 64), Destination: "tool", Directory: true, Entry: "bin/tool", Archive: "zip", Member: "x",
			}}
		}},
		{"directory negative strip", func(m *Manifest) {
			m.Artifacts = map[string]Artifact{"linux-amd64": {
				URL: "https://example.com/x.zip", SHA256: strings.Repeat("a", 64), Destination: "tool", Directory: true, Entry: "bin/tool", Archive: "zip", StripComponents: -1,
			}}
		}},
		{"file install with entry", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Entry = "bin/tool"
			m.Artifacts["linux-amd64"] = a
		}},
		{"zip file without member", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Archive = "zip"
			a.Member = ""
			m.Artifacts["linux-amd64"] = a
		}},
		{"tar.gz file without member", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Archive = "tar.gz"
			a.Member = ""
			m.Artifacts["linux-amd64"] = a
		}},
		{"tar.gz member traversal", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Member = "../fixture"
			m.Artifacts["linux-amd64"] = a
		}},
		{"direct file with member", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Archive = ""
			a.Member = "fixture"
			m.Artifacts["linux-amd64"] = a
		}},
		{"gz with member", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Archive = "gz"
			a.Member = "fixture"
			m.Artifacts["linux-amd64"] = a
		}},
		{"file with strip_components", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.StripComponents = 1
			m.Artifacts["linux-amd64"] = a
		}},
		{"disallowed capability", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Capabilities = []string{"cap_sys_admin"}
			m.Artifacts["linux-amd64"] = a
		}},
		{"duplicate capability", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Capabilities = []string{"cap_net_raw", "cap_net_raw"}
			m.Artifacts["linux-amd64"] = a
		}},
		{"uppercase capability", func(m *Manifest) {
			a := m.Artifacts["linux-amd64"]
			a.Capabilities = []string{"CAP_NET_RAW"}
			m.Artifacts["linux-amd64"] = a
		}},
	}
	for _, tc := range bad {
		t.Run("bad/"+tc.name, func(t *testing.T) {
			m := validArtifactFixture()
			tc.mut(&m)
			if err := ValidateManifest(m); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestValidateBuildSpec(t *testing.T) {
	good := []struct {
		name string
		mut  func(*Manifest)
	}{
		{"copy directory", func(*Manifest) {}},
		{"ruby copy with exec wrapper", func(m *Manifest) {
			m.Build.Recipe = RecipeRuby
			m.Build.Command = "bf"
			m.Build.CommandTarget = "run.sh"
		}},
		{"copy with python wrapper", func(m *Manifest) {
			m.Build.RequireExecutable = false
			m.Build.Command = "bf"
			m.Build.CommandMode = "python"
			m.Build.CommandTarget = "run.sh"
		}},
		{"go file", func(m *Manifest) {
			m.Build = &BuildSpec{
				URL: "https://example.com/src.tar.gz", SHA256: strings.Repeat("a", 64), Archive: "tar.gz",
				Recipe: RecipeGo, Destination: "gotool", Package: "./cmd/gotool",
				Command: "gotool", CommandTarget: "gotool",
			}
		}},
		{"go directory", func(m *Manifest) {
			m.Build = &BuildSpec{
				URL: "https://example.com/src.zip", SHA256: strings.Repeat("a", 64), Archive: "zip",
				Recipe: RecipeGo, Destination: "gotool", Directory: true, Entry: "gotool", Package: ".",
			}
		}},
		{"autotools file", func(m *Manifest) {
			m.Build = &BuildSpec{
				URL: "https://example.com/src.tar.gz", SHA256: strings.Repeat("a", 64), Archive: "tar.gz",
				Recipe: RecipeAutotools, Destination: "autotool", BuiltBinary: "src/autotool",
				ConfigureArgs: []string{"--disable-simd"}, MakeArgs: []string{"-s"},
				Command: "autotool", CommandTarget: "autotool",
			}
		}},
		{"autotools directory", func(m *Manifest) {
			m.Build = &BuildSpec{
				URL: "https://example.com/src.tar.gz", SHA256: strings.Repeat("a", 64), Archive: "tar.gz",
				Recipe: RecipeAutotools, Destination: "autotool", Directory: true, Entry: "bin/autotool", BuiltBinary: "autotool",
				RequireExecutable: true,
			}
		}},
		{"loopback build url", func(m *Manifest) {
			m.Build.URL = "http://127.0.0.1:9999/src.tar.gz"
		}},
	}
	for _, tc := range good {
		t.Run("good/"+tc.name, func(t *testing.T) {
			m := validBuildFixture()
			tc.mut(&m)
			if err := ValidateManifest(m); err != nil {
				t.Fatalf("expected valid build manifest, got %v", err)
			}
		})
	}

	bad := []struct {
		name string
		mut  func(*Manifest)
	}{
		{"missing url", func(m *Manifest) { m.Build.URL = "" }},
		{"missing sha", func(m *Manifest) { m.Build.SHA256 = "" }},
		{"missing destination", func(m *Manifest) { m.Build.Destination = "" }},
		{"missing recipe", func(m *Manifest) { m.Build.Recipe = "" }},
		{"http non-loopback", func(m *Manifest) { m.Build.URL = "http://example.com/src.tar.gz" }},
		{"bad sha", func(m *Manifest) { m.Build.SHA256 = "deadbeef" }},
		{"gz archive", func(m *Manifest) { m.Build.Archive = "gz" }},
		{"uppercase archive", func(m *Manifest) { m.Build.Archive = "TAR.GZ" }},
		{"unknown recipe", func(m *Manifest) { m.Build.Recipe = "make" }},
		{"uppercase recipe", func(m *Manifest) { m.Build.Recipe = "COPY" }},
		{"copy without directory", func(m *Manifest) {
			m.Build.Directory = false
			m.Build.Entry = ""
		}},
		{"copy with package", func(m *Manifest) { m.Build.Package = "./cmd" }},
		{"copy with built_binary", func(m *Manifest) { m.Build.BuiltBinary = "tool" }},
		{"copy with configure args", func(m *Manifest) { m.Build.ConfigureArgs = []string{"--x"} }},
		{"ruby without directory", func(m *Manifest) {
			m.Build.Recipe = RecipeRuby
			m.Build.Directory = false
			m.Build.Entry = ""
		}},
		{"go with built_binary", func(m *Manifest) {
			m.Build.Recipe = RecipeGo
			m.Build.BuiltBinary = "tool"
		}},
		{"go with configure args", func(m *Manifest) {
			m.Build.Recipe = RecipeGo
			m.Build.ConfigureArgs = []string{"--x"}
		}},
		{"go bad package flag", func(m *Manifest) {
			m.Build.Recipe = RecipeGo
			m.Build.Package = "-v"
		}},
		{"go traversal package", func(m *Manifest) {
			m.Build.Recipe = RecipeGo
			m.Build.Package = "./../escape"
		}},
		{"autotools missing built_binary", func(m *Manifest) {
			m.Build.Recipe = RecipeAutotools
			m.Build.Destination = "autotool"
			m.Build.Directory = false
			m.Build.Entry = ""
		}},
		{"autotools with package", func(m *Manifest) {
			m.Build.Recipe = RecipeAutotools
			m.Build.BuiltBinary = "tool"
			m.Build.Package = "."
		}},
		{"autotools traversal built_binary", func(m *Manifest) {
			m.Build.Recipe = RecipeAutotools
			m.Build.BuiltBinary = "../tool"
		}},
		{"destination traversal", func(m *Manifest) { m.Build.Destination = "../tool" }},
		{"directory without entry", func(m *Manifest) { m.Build.Entry = "" }},
		{"non-directory with entry", func(m *Manifest) {
			m.Build.Recipe = RecipeGo
			m.Build.Directory = false
			m.Build.Entry = "tool"
		}},
		{"negative strip", func(m *Manifest) { m.Build.StripComponents = -1 }},
		{"huge strip", func(m *Manifest) { m.Build.StripComponents = 33 }},
		{"bad capability", func(m *Manifest) { m.Build.Capabilities = []string{"cap_dac_override"} }},
		{"command with slash", func(m *Manifest) {
			m.Build.Command = "bin/tool"
			m.Build.CommandTarget = "tool"
		}},
		{"command with dotdot", func(m *Manifest) {
			m.Build.Command = ".."
			m.Build.CommandTarget = "tool"
		}},
		{"command without target", func(m *Manifest) {
			m.Build.Command = "bf"
		}},
		{"command traversal target", func(m *Manifest) {
			m.Build.Command = "bf"
			m.Build.CommandTarget = "../tool"
		}},
		{"command bad mode", func(m *Manifest) {
			m.Build.Command = "bf"
			m.Build.CommandTarget = "tool"
			m.Build.CommandMode = "shell"
		}},
		{"command uppercase mode", func(m *Manifest) {
			m.Build.Command = "bf"
			m.Build.CommandTarget = "tool"
			m.Build.CommandMode = "Python"
		}},
		{"command mode without command", func(m *Manifest) { m.Build.CommandMode = "python" }},
		{"command target without command", func(m *Manifest) { m.Build.CommandTarget = "tool" }},
		{"bad configure args", func(m *Manifest) {
			m.Build.Recipe = RecipeAutotools
			m.Build.BuiltBinary = "tool"
			m.Build.ConfigureArgs = []string{"--x\n--y"}
		}},
	}
	for _, tc := range bad {
		t.Run("bad/"+tc.name, func(t *testing.T) {
			m := validBuildFixture()
			tc.mut(&m)
			if err := ValidateManifest(m); err == nil {
				t.Fatalf("expected build validation error for %s", tc.name)
			}
		})
	}
}

func TestLoadManifests(t *testing.T) {
	dir := t.TempDir()

	// Empty directory (plus an ignored non-YAML file) loads cleanly.
	if err := os.WriteFile(filepath.Join(dir, "README.txt"), []byte("not a manifest"), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err := LoadManifests(dir)
	if err != nil || len(list) != 0 {
		t.Fatalf("empty dir: list=%v err=%v", list, err)
	}

	zeta := validArtifactFixture()
	zeta.Name = "zeta"
	writeManifest(t, dir, zeta)
	alpha := validBuildFixture()
	alpha.Name = "alpha"
	raw, err := yamlMarshal(alpha)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "alpha.yml"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	list, err = LoadManifests(dir)
	if err != nil {
		t.Fatalf("load manifests: %v", err)
	}
	if len(list) != 2 || list[0].Name != "alpha" || list[1].Name != "zeta" {
		t.Fatalf("expected sorted [alpha zeta], got %+v", list)
	}
	if list[1].Artifacts["linux-amd64"].Destination != "fixture" {
		t.Fatalf("roundtrip lost artifact fields: %+v", list[1].Artifacts)
	}
	if list[0].Build == nil || list[0].Build.Recipe != RecipeCopy || list[0].Build.Entry != "run.sh" {
		t.Fatalf("roundtrip lost build fields: %+v", list[0].Build)
	}

	t.Run("unknown field rejected", func(t *testing.T) {
		d := t.TempDir()
		writeRawManifest(t, d, "bad.yaml", "name: bad\nversion: 1.0.0\ndescription: x\nlicense: MIT\nsurprise: true\nartifacts:\n  linux-amd64:\n    url: https://example.com/x\n    sha256: "+strings.Repeat("a", 64)+"\n    destination: x\n")
		_, err := LoadManifests(d)
		if err == nil || !errors.Is(err, ErrInvalidManifest) {
			t.Fatalf("expected ErrInvalidManifest for unknown field, got %v", err)
		}
	})
	t.Run("invalid manifest rejected", func(t *testing.T) {
		d := t.TempDir()
		writeRawManifest(t, d, "bad.yaml", "name: bad\nversion: 1.0.0\ndescription: x\nlicense: MIT\nartifacts:\n  linux-amd64:\n    url: http://example.com/x\n    sha256: "+strings.Repeat("a", 64)+"\n    destination: x\n")
		_, err := LoadManifests(d)
		if err == nil || !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), "bad.yaml") {
			t.Fatalf("expected ErrInvalidManifest mentioning file, got %v", err)
		}
	})
	t.Run("duplicate names rejected", func(t *testing.T) {
		d := t.TempDir()
		a := validArtifactFixture()
		writeManifest(t, d, a)
		writeRawManifest(t, d, "copy.yaml", "name: fixture\nversion: 9.9.9\ndescription: dup\nlicense: MIT\nartifacts:\n  linux-amd64:\n    url: https://example.com/x\n    sha256: "+strings.Repeat("a", 64)+"\n    destination: y\n")
		_, err := LoadManifests(d)
		if err == nil || !errors.Is(err, ErrInvalidManifest) || !strings.Contains(err.Error(), "duplicate") && !strings.Contains(err.Error(), "also declared") {
			t.Fatalf("expected duplicate-name error, got %v", err)
		}
	})
	t.Run("missing dir", func(t *testing.T) {
		_, err := LoadManifests(filepath.Join(t.TempDir(), "absent"))
		if err == nil || !errors.Is(err, ErrInvalidManifest) {
			t.Fatalf("expected ErrInvalidManifest for missing dir, got %v", err)
		}
	})
	t.Run("empty dir config", func(t *testing.T) {
		if _, err := LoadManifests("  "); err == nil {
			t.Fatal("expected error for empty catalog dir")
		}
	})
}

func TestPackagingManifestsLoadAndValidate(t *testing.T) {
	dir := filepath.Join("..", "packaging", "tool-catalog")
	manifests, err := LoadManifests(dir)
	if err != nil {
		t.Fatalf("packaging/tool-catalog manifests invalid: %v", err)
	}
	want := []string{"chisel", "dirsearch", "ffuf", "godzilla", "httpx", "jadx", "katana", "naabu", "nuclei", "suo5"}
	if len(manifests) != len(want) {
		t.Fatalf("got %d manifests, want %d: %v", len(manifests), len(want), manifestNames(manifests))
	}
	for i, name := range want {
		m := manifests[i]
		if m.Name != name {
			t.Fatalf("manifest[%d] = %q, want %q", i, m.Name, name)
		}
		for _, arch := range []string{"linux-amd64", "linux-arm64"} {
			if _, ok := m.Artifacts[arch]; !ok {
				t.Fatalf("%s missing %s artifact", name, arch)
			}
		}
		if m.Description == "" || m.License == "" || m.Version == "" {
			t.Fatalf("%s missing metadata: %+v", name, m)
		}
	}
	byName := map[string]Manifest{}
	for _, m := range manifests {
		byName[m.Name] = m
	}
	if byName["suo5"].Artifacts["linux-amd64"].SHA256 != "629dc3e537d611e2da7e5e0274900213e817d4057b344e6cb82bd95dee937d3b" {
		t.Fatalf("suo5 amd64 digest does not match the pinned manifest digest")
	}
	if byName["suo5"].Artifacts["linux-arm64"].SHA256 != "06ce70daa0b33a2abfbac790a8923df732dcd2b524a107763b8ac77df4fc6842" {
		t.Fatalf("suo5 arm64 digest changed")
	}
	if byName["dirsearch"].License != "GPL-2.0" {
		t.Fatalf("dirsearch license = %q, want GPL-2.0", byName["dirsearch"].License)
	}
	if byName["jadx"].License != "Apache-2.0" {
		t.Fatalf("jadx license = %q, want Apache-2.0", byName["jadx"].License)
	}
	if byName["godzilla"].Artifacts["linux-amd64"].Destination != "gsl5.jar" || byName["godzilla"].Artifacts["linux-amd64"].Mode != "0644" {
		t.Fatalf("godzilla artifact wrong: %+v", byName["godzilla"].Artifacts["linux-amd64"])
	}
	if byName["godzilla"].Artifacts["linux-amd64"].SHA256 != "b071004c6f6df0f294bac799f95ed72e15cfe3ce72200c3dafde3827d952cf31" {
		t.Fatalf("godzilla digest changed")
	}
	// The real manifests must be installable in a scratch root: release
	// artifacts are preferred, so every entry reports missing/installable with
	// source builds disabled except godzilla (data-only, still missing).
	c := New(Options{CatalogDir: dir, InstallRoot: t.TempDir(), StateDir: t.TempDir(), CacheDir: t.TempDir()})
	list, listErr := c.List(context.Background())
	if listErr != nil {
		t.Fatalf("list packaging catalog: %v", listErr)
	}
	for _, st := range list {
		if st.State != StateMissing || !st.Installable || st.Installed || st.Source != SourceArtifact {
			t.Fatalf("packaging catalog entry %s unexpected initial status: %+v", st.Name, st)
		}
	}
}

func manifestNames(manifests []Manifest) []string {
	out := make([]string, 0, len(manifests))
	for _, m := range manifests {
		out = append(out, m.Name)
	}
	return out
}

func TestCurrentArchitecture(t *testing.T) {
	arch := CurrentArchitecture()
	if !strings.Contains(arch, "-") || !archKeyRE.MatchString(arch) {
		t.Fatalf("unexpected architecture key %q", arch)
	}
}
