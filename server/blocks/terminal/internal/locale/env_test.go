//go:build (darwin || linux || freebsd) && cgo

package locale

import (
	"slices"
	"testing"
)

func TestEnvKeepsExplicitLanguageAndDropsInvalidCategories(t *testing.T) {
	given := []string{"PATH=/bin", "LC_TIME=rex_invalid_locale", "LC_COLLATE=C", "LANG=C", "LC_EXTRA=keep"}
	want := []string{"PATH=/bin", "LC_COLLATE=C", "LANG=C", "LC_EXTRA=keep"}
	if got := Env(given); !slices.Equal(got, want) {
		t.Fatalf("Env = %q, want %q", got, want)
	}
	if given[1] != "LC_TIME=rex_invalid_locale" || given[2] != "LC_COLLATE=C" {
		t.Fatalf("input was modified: %q", given)
	}
}
