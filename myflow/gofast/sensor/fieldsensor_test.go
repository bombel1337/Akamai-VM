package sensor

import "testing"

// TestFieldIfMatchesRegistration pins FieldIf to the four field-sensors decoded from the successful
// registration (regacutal.har, POST /api/sso/registrations -> 204). These are the exact `if` strings the
// real browser posted; any drift in the format is a regression against ground truth.
func TestFieldIfMatchesRegistration(t *testing.T) {
	cases := []struct {
		name string
		f    FieldDescriptor
		want string
	}{
		{"email", FieldDescriptor{Name: "username", Width: 864, Index: 1, Kind: FieldCorrected,
			A: 24, B: 2, C: 21, D: 1, TimeMs: 5153}, "864,username,24,2,21,1,5153,1;"},
		{"password", FieldDescriptor{Name: "register-password", Width: 646, Index: 2, Kind: FieldMasked,
			TimeMs: 21723}, "646,register-password,0,0,0,0,21723,2;"},
		{"first_name", FieldDescriptor{Name: "first_name", Width: 1064, Index: 4, Kind: FieldClean,
			Len: 4, TimeMs: 22613}, "1064,first_name,4,0,4,0,22613,4;"},
		{"last_name", FieldDescriptor{Name: "last_name", Width: 948, Index: 5, Kind: FieldClean,
			Len: 5, TimeMs: 23252}, "948,last_name,5,0,5,0,23252,5;"},
	}
	for _, c := range cases {
		if got := FieldIf(c.f); got != c.want {
			t.Errorf("%s: FieldIf = %q, want %q", c.name, got, c.want)
		}
	}
}
