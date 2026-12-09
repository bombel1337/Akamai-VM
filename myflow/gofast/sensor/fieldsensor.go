package sensor

import "fmt"

// fieldsensor.go builds the KEYBOARD FIELD-SENSOR that a real registration posts before each protected
// POST. Measured from a successful registration (regacutal.har, POST /api/sso/registrations -> 204): each
// form field the visitor fills is followed by its own sensor whose body is keyboard-shaped — a populated
// `kev`, an empty `mev`, and the `if` input-field summary — flagged f3=32768 for the email/username field
// and f3=16384 for the rest (serve.go sensorTriggerFlags).
//
// Our mouse-based sensors carry an EMPTY `if` and a populated `mev` — the opposite shape — which is the
// structural reason gofast cannot stand in for these posts.
//
// THE `if` FORMAT, read off the four decoded field-sensors in that registration:
//
//	field       f3      if
//	email       32768   864,username,24,2,21,1,5153,1
//	password    16384   646,register-password,0,0,0,0,21723,2
//	first_name  16384   1064,first_name,4,0,4,0,22613,4
//	last_name   16384   948,last_name,5,0,5,0,23252,5
//
// so `if` = "<width>,<name>,<a>,<b>,<c>,<d>,<time>,<index>;" where
//
//	width   the field element's layout width (per-field: 864 / 646 / 1064 / 948)
//	name    the field's DOM name/id (username, register-password, first_name, last_name)
//	a,b     keydowns and correction keys while typing (b = backspaces/deletes; 0 if typed clean)
//	c,d     resulting field length and its own correction count (email 21 chars after 2/1 corrections)
//	time    ms (session-relative) of the last key event in the field
//	index   the field's DOM form index — NOT a counter: email 1, password 2, first_name 4, last_name 5
//	        (index 3 is skipped, so the app must supply the real index per field)
//
// NOTE vs typeCounters (the login path's `if`): that builder emits the 2026-11-05 login-script shape
// "<K>,0,<K-1>,0,<lastKeyMs>,20" — position 5 is K-1 and position 8 is a constant 20. The registration
// script's shape is position 5 = c (the field length) and position 8 = the field index. They are different
// scripts; this builder is for the registration field-sensor mode and does not touch the login path.

// FieldKind is how a form field was filled, which fixes the a,b,c,d counts of its `if`.
type FieldKind int

const (
	// FieldClean is a visible field typed straight through with no corrections (a,b,c,d = len,0,len,0).
	FieldClean FieldKind = iota
	// FieldMasked is a password/secret field, whose characters the script does not count (a,b,c,d = 0,0,0,0).
	FieldMasked
	// FieldCorrected is a field typed with backspaces/deletes; the caller supplies the exact a,b,c,d.
	FieldCorrected
)

// FieldDescriptor is one filled form field, as the app knows it at submit time.
type FieldDescriptor struct {
	Name   string    // DOM name/id, e.g. "username", "register-password", "first_name"
	Width  int       // the field element's layout width (the `if` first column)
	Index  int       // the field's DOM form index (email 1, password 2, first_name 4, last_name 5)
	Len    int       // characters now in the field
	Kind   FieldKind // how it was filled
	TimeMs int       // session-relative ms of the last key event in the field

	// A,B,C,D override the computed counts; used only when Kind == FieldCorrected (e.g. the email
	// 24,2,21,1 — 24 keydowns, 2 corrections, 21 chars, 1). Ignored otherwise.
	A, B, C, D int
}

// FieldIf renders one field's `if` summary, e.g. "1064,first_name,4,0,4,0,22613,4;".
func FieldIf(f FieldDescriptor) string {
	a, b, c, d := f.A, f.B, f.C, f.D
	switch f.Kind {
	case FieldClean:
		a, b, c, d = f.Len, 0, f.Len, 0
	case FieldMasked:
		a, b, c, d = 0, 0, 0, 0
	case FieldCorrected:
		// caller-supplied a,b,c,d
	}
	return fmt.Sprintf("%d,%s,%d,%d,%d,%d,%d,%d;", f.Width, f.Name, a, b, c, d, f.TimeMs, f.Index)
}
