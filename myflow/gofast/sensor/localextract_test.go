package sensor

import (
	"strings"
	"testing"
)

// TestNormalizeDvcPerm pins the fix that took local extraction from 2/4 to 3/4 fields.
//
// akrun's Node run emits the dvc token with the right letters but a stray delimiter — observed
// `d+j+g+i^b+k+e+l+f+h+c+a+` where the delivery's real token (RooLink /parse, and the sensor that
// cleared) is `d+j+g+i+b+k+e+l+f+h+c+a+`. Same 12 letters, same order; only the separator differs.
// Re-emitting from the letter sequence recovers the real token exactly.
func TestNormalizeDvcPerm(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{
			name: "stray caret delimiter from the Node mock",
			in:   "d+j+g+i^b+k+e+l+f+h+c+a+",
			want: "d+j+g+i+b+k+e+l+f+h+c+a+",
		},
		{"already canonical", "d+j+g+i+b+k+e+l+f+h+c+a+", "d+j+g+i+b+k+e+l+f+h+c+a+"},
		{"11-token delivery", "k+j+i+f+h+a+g+e+b+c+d+", "k+j+i+f+h+a+g+e+b+c+d+"},
		{"10-token delivery", "b+k+j+f+g+h+a+c+l+e+", "b+k+j+f+g+h+a+c+l+e+"},
		{"no trailing separator", "d+j+g", "d+j+g+"},
		{"no letters", "1234", ""},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeDvcPerm(tc.in); got != tc.want {
				t.Errorf("normalizeDvcPerm(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestNormalizeDvcPermPreservesOrder: normalisation must never reorder or drop letters — it only
// rewrites delimiters. A reordering bug here would silently ship the wrong permutation.
func TestNormalizeDvcPermPreservesOrder(t *testing.T) {
	const in = "d+j+g+i^b+k+e+l+f+h+c+a+"
	letters := func(s string) string {
		var b strings.Builder
		for i := 0; i < len(s); i++ {
			if c := s[i]; c >= 'a' && c <= 'z' {
				b.WriteByte(c)
			}
		}
		return b.String()
	}
	if got, want := letters(normalizeDvcPerm(in)), letters(in); got != want {
		t.Errorf("letter sequence changed: %q -> %q", want, got)
	}
}

// TestDinPermFromCanonical round-trips the din reader against the base order: applying a permutation
// and reading it back must return that same permutation.
func TestDinPermFromCanonical(t *testing.T) {
	want := []int{10, 14, 21, 5, 7, 11, 1, 17, 9, 3, 20, 13, 18, 12, 2, 22, 19, 6, 16, 4, 0, 15, 8}
	permuted, err := applyDin(strings.TrimSpace(loginCanonRaw), want)
	if err != nil {
		t.Fatalf("applyDin: %v", err)
	}
	got, ok := dinPermFromCanonical(permuted)
	if !ok {
		t.Fatal("dinPermFromCanonical could not read the din block back")
	}
	if len(got) != len(want) {
		t.Fatalf("perm length %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("perm[%d] = %d, want %d (full: %v)", i, got[i], want[i], got)
		}
	}
}

// TestIsIdentityPerm guards the check that stops the extractor shipping akrun's unpermuted din.
func TestIsIdentityPerm(t *testing.T) {
	ident := make([]int, dinFieldCount)
	for i := range ident {
		ident[i] = i
	}
	if !isIdentityPerm(ident) {
		t.Error("identity permutation not recognised")
	}
	notIdent := append([]int(nil), ident...)
	notIdent[0], notIdent[1] = notIdent[1], notIdent[0]
	if isIdentityPerm(notIdent) {
		t.Error("a swapped permutation was reported as identity")
	}
}
