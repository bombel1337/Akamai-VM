package sensor

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
)

// regfield.go serves the REGISTRATION keyboard field-sensor by replaying a real decoded donor into the live
// session — the same donor-replay strategy grid_clone uses for the login flow, and for the same reason:
// the registration flow is a DIFFERENT akamai script generation (its meta ends in ",116", where the product
// template ends in ",70" and loginMeta emits "0,B,0,0,1,E"), so gofast has no canonical to SYNTHESIZE one
// from. Its integrity accumulators (meta, kevl, tovl, kc, tcd, te) are load-bearing and would be wrong if
// built from another gen's grid. A real decoded field-sensor carries them correct by construction.
//
// GROUND TRUTH: regfield_donors.json holds the four field-sensors decoded from a SUCCESSFUL registration
// (regacutal.har, POST /api/sso/registrations -> 204, 2026-12-03): the sensor posted after the email field
// (f3=32768) and after password/first_name/last_name (f3=16384). Each is keyboard-shaped — populated kev,
// EMPTY mev, the `if` input-field summary — which our mouse sensors (populated mev, empty if) are the
// opposite of; that shape mismatch is the structural reason gofast could not stand in for these posts.
//
// WHAT REPLAY SWAPS. A donor is tied to ITS delivery (section0, cipher seed, transpose seed) and session
// anchor. To use it in the live session we keep the keyboard body and the gen's meta, and swap in the live
// delivery's section0 (both the wire segment and the grid's `ver`), cipher seed and transpose seed, plus the
// live session anchor epoch. The donor's DEVICE block rides along as-is (as grid_clone's donors do) — so the
// WHOLE registration flow must share one identity for akamai's cross-sensor checks to agree; that is the
// caller's responsibility, exactly as for the login flow.
//
// NOT verified here: whether these PASS live. That needs the app to post them in sequence in a non-wave
// window — see the registration-field-sensor memory and HALT_INVESTIGATION.md. This file only guarantees the
// bytes are the correct SHAPE for the live delivery; the offline test pins that.

//go:embed regfield_donors.json
var regFieldDonorsJSON []byte

// RegFieldDonor is one real registration field-sensor.
type RegFieldDonor struct {
	Field      string `json:"field"`      // DOM name/id (username, register-password, first_name, last_name)
	DomIndex   int    `json:"domIndex"`   // DOM form index (email 1, password 2, first_name 4, last_name 5)
	Trigger    string `json:"trigger"`    // "field-open" (email) or "submit" (the rest)
	F3         int    `json:"f3"`         // prefix flag: 32768 field-open, 16384 submit
	If         string `json:"if"`         // the decoded `if` summary (reference/verification)
	Width      int    `json:"width"`      // the field element layout width
	CipherSeed int    `json:"cipherSeed"` // the donor delivery's cipher seed
	Section0   string `json:"section0"`   // the donor delivery's section0
	SensorData string `json:"sensorData"` // the real wire body
}

type regFieldPool struct {
	Note          string          `json:"note"`
	Section0      string          `json:"section0"`
	TransposeSeed int             `json:"transposeSeed"`
	Donors        []RegFieldDonor `json:"donors"`
}

var regFieldDonors = func() regFieldPool {
	var p regFieldPool
	if err := json.Unmarshal(regFieldDonorsJSON, &p); err != nil {
		panic("sensor: bad regfield_donors.json: " + err.Error())
	}
	if p.TransposeSeed == 0 || len(p.Donors) == 0 {
		panic("sensor: regfield_donors.json missing transposeSeed or donors")
	}
	return p
}()

// RegFieldDonors returns every donor (ordered email, password, first_name, last_name).
func RegFieldDonors() []RegFieldDonor { return regFieldDonors.Donors }

// RegFieldDonorFor picks the donor for a trigger + optional field name. For "field-open" the single email
// donor is returned. For "submit", name selects among register-password/first_name/last_name; an empty or
// unknown name falls back to the first submit donor (shape is what matters — the `if` can be overridden).
func RegFieldDonorFor(trigger, name string) (RegFieldDonor, bool) {
	var firstSubmit *RegFieldDonor
	for i := range regFieldDonors.Donors {
		d := &regFieldDonors.Donors[i]
		if d.Trigger != trigger {
			continue
		}
		if trigger == "field-open" {
			return *d, true
		}
		if name != "" && d.Field == name {
			return *d, true
		}
		if firstSubmit == nil {
			firstSubmit = d
		}
	}
	if firstSubmit != nil {
		return *firstSubmit, true
	}
	return RegFieldDonor{}, false
}

// RegFieldDonorByName picks the donor for a field's DOM name (username, register-password, first_name,
// last_name). This is the selector the API uses: the name alone fixes the trigger and f3 (username is the
// field-open/32768 one, the rest are submit/16384).
func RegFieldDonorByName(name string) (RegFieldDonor, bool) {
	for i := range regFieldDonors.Donors {
		if regFieldDonors.Donors[i].Field == name {
			return regFieldDonors.Donors[i], true
		}
	}
	return RegFieldDonor{}, false
}

// RegFieldNames lists the field names the pool can serve, for error messages.
func RegFieldNames() []string {
	out := make([]string, len(regFieldDonors.Donors))
	for i, d := range regFieldDonors.Donors {
		out[i] = d.Field
	}
	return out
}

// GenerateRegFieldSensor replays a donor into the live session. liveSection0/liveCipherSeed/liveTSeed are the
// LIVE registration delivery's constants (resolved exactly as the login flow resolves them); anchorMs is the
// session's stable start epoch. An empty liveSection0 keeps the donor's (only valid against the donor's own
// delivery — for tests/same-delivery replay). overrideIf, if non-empty, replaces the donor's `if` line so a
// caller can report its real typed field (name/length/index/time) while keeping the donor's proven body.
func GenerateRegFieldSensor(d RegFieldDonor, liveSection0 string, liveCipherSeed, liveTSeed int, anchorMs int64, overrideIf string) (string, error) {
	canon, ok := decodeWithSeed(d.SensorData, regFieldDonors.TransposeSeed)
	if !ok {
		return "", fmt.Errorf("regfield: donor %q did not decode with the stored transpose seed %d", d.Field, regFieldDonors.TransposeSeed)
	}
	r := DecodeV3(d.SensorData)
	if !r.OK {
		return "", fmt.Errorf("regfield: donor %q decode: %s", d.Field, r.Reason)
	}
	sec0 := liveSection0
	if sec0 == "" {
		sec0 = r.Section0
	}
	// Identity lives in two places akamai cross-checks: the grid's `ver` field and the wire section0 segment.
	canon = SetGridField(canon, "ver", strconv.Quote(sec0))
	if overrideIf != "" {
		canon = SetGridField(canon, "if", strconv.Quote(overrideIf))
	}
	// Re-anchor the single session-start epoch (the relative kev/doe times are not epochs and stay).
	if anchorMs > 0 {
		canon, _ = setAnchor(canon, anchorMs)
	}
	seed := liveCipherSeed
	if seed == 0 {
		seed = r.Seed
	}
	tseed := liveTSeed
	if tseed == 0 {
		tseed = regFieldDonors.TransposeSeed
	}
	transposed := transpose(canon, ":", tseed)
	body := encodeV3(sec0, r.Meta, seed, transposed)
	return "3;0;1;" + strconv.Itoa(d.F3) + ";" + strconv.Itoa(seed) + ";" + body, nil
}
