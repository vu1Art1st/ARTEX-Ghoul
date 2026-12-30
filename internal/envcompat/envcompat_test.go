package envcompat

import "testing"

func TestGetPrefersPrimary(t *testing.T) {
	t.Setenv("GHOUL_TEST_VALUE", "new")
	t.Setenv("ARTEX_TEST_VALUE", "old")
	if got := Get("GHOUL_TEST_VALUE", "ARTEX_TEST_VALUE"); got != "new" {
		t.Fatalf("Get() = %q, want new", got)
	}
}

func TestGetFallsBackToLegacy(t *testing.T) {
	t.Setenv("GHOUL_TEST_VALUE", "")
	t.Setenv("ARTEX_TEST_VALUE", "old")
	if got := Get("GHOUL_TEST_VALUE", "ARTEX_TEST_VALUE"); got != "old" {
		t.Fatalf("Get() = %q, want old", got)
	}
}

func TestLookupReportsEffectiveSource(t *testing.T) {
	t.Setenv("GHOUL_TEST_VALUE", "new")
	t.Setenv("ARTEX_TEST_VALUE", "old")
	if v, src := Lookup("GHOUL_TEST_VALUE", "ARTEX_TEST_VALUE"); v != "new" || src != "GHOUL_TEST_VALUE" {
		t.Fatalf("Lookup() = (%q, %q), want new from GHOUL_TEST_VALUE", v, src)
	}
	t.Setenv("GHOUL_TEST_VALUE", "  ")
	if v, src := Lookup("GHOUL_TEST_VALUE", "ARTEX_TEST_VALUE"); v != "old" || src != "ARTEX_TEST_VALUE" {
		t.Fatalf("Lookup() = (%q, %q), want old from ARTEX_TEST_VALUE", v, src)
	}
	t.Setenv("ARTEX_TEST_VALUE", "")
	if v, src := Lookup("GHOUL_TEST_VALUE", "ARTEX_TEST_VALUE"); v != "" || src != "" {
		t.Fatalf("Lookup() = (%q, %q), want unset", v, src)
	}
}
