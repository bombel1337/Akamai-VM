// Package sbsd builds and reads the bodies of akamai's SBSD layer: the second script on the page, whose
// {"body": "..."} POSTs update the bm_s cookie. A flow that skips it gets `403 edge_error: halt` on its first
// protected request even with a cleared _abck (measured 2026-09-29: check.har vs done.har/done2.har).
//
// WHAT IS KNOWN (recovered from a real Chrome 154 session and from bypass.fast's output, six real bodies in
// captures/sbsd/, every one round-tripping byte for byte — see cipher_test.go):
//
//	body = SubstitutionCipher( Transpose( JSON, "," , transposeSeed ), cipherSeed )
//
//	cipherSeed    = the sum of the character codes of the `v` query parameter of the SBSD script's own URL
//	                (.../LcOYwbuL/.../<id>?v=4fb2f296-1160-a860-72d2-27d35df90210 -> 2218). Different for
//	                every page load, and nothing else feeds it: cookie, UA and page URL were varied and it
//	                did not move.
//	transposeSeed = a constant of the SCRIPT (10332 for one delivery, 2826 for another). It is computed
//	                inside the script from a constants table, not stored as a literal.
//	cipher        = the sensor's v3 substitution cipher UNCHANGED (sensor.EncryptSub): 92-character alphabet,
//	                quotes and backslash pass through, LCG 65793 / 4282663 / 23-bit.
//	transpose     = the sensor's transpose UNCHANGED, splitting on "," (sensor.Transpose).
//	JSON          = {"ver", "signals", "perf", "s":"f", "tid"} for the first post, and
//	                {"ver","ke","me","te","se","tve","ts","ind","ref","f","s":"t","tid"} for later ones, where
//	                `f` is the first post's JSON as a string.
package sbsd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"gofast/sensor"
)

// CipherSeed derives the substitution seed from the SBSD script's own URL: the sum of the character codes
// of its `v` parameter.
func CipherSeed(scriptURL string) (int, error) {
	u, err := url.Parse(scriptURL)
	if err != nil {
		return 0, fmt.Errorf("sbsd: script url: %w", err)
	}
	v := u.Query().Get("v")
	if v == "" {
		return 0, errors.New("sbsd: the script url has no v= parameter, so the cipher seed cannot be derived")
	}
	return sumChars(v), nil
}

// SeedFromV is CipherSeed for a bare v value.
func SeedFromV(v string) int { return sumChars(v) }

func sumChars(s string) int {
	n := 0
	for _, r := range s {
		n += int(r)
	}
	return n
}

// Decode turns a posted body back into its JSON text. It returns an error when the result is not valid
// JSON, which is how a wrong seed shows up — a wrong cipher seed or transpose seed yields noise, never
// plausible text.
func Decode(body string, cipherSeed, transposeSeed int) (string, error) {
	plain := sensor.InvTranspose(sensor.DecryptSub(body, cipherSeed), ",", transposeSeed)
	if !json.Valid([]byte(plain)) {
		return plain, errors.New("sbsd: the decoded body is not valid JSON (wrong cipher seed or transpose seed)")
	}
	return plain, nil
}

// Encode builds the body for a JSON text. The exact inverse of Decode.
func Encode(jsonText string, cipherSeed, transposeSeed int) string {
	return sensor.EncryptSub(sensor.Transpose(jsonText, ",", transposeSeed), cipherSeed)
}

// PostURL is where the SBSD body is POSTed for a given script URL.
//
// It is the script's path, and — only when the script URL carried a `t=` — that same `t` as the query:
//
//	.../PkItH3sO?v=5611c925-…&t=190960107   ->   .../PkItH3sO?t=190960107
//	.../w9LTUIP?v=4fb2f296-…                ->   .../w9LTUIP              (no query at all)
//
// `t` is a CHALLENGE TOKEN the server issues, not something the script computes: on a page that embeds the
// interstitial (www.zalando.pl/nike/, /myaccount/) the HTML puts `&t=<n>` in the script tag and sets
// `bm_sc=1~1~<n>~…`; the POST to `?t=<n>` advances it to `2~1~<n>`, and the next page load to `4~1~<n>`. The
// login page on accounts.zalando.com has no `t`, and its POSTs carry no query. `t` does NOT enter the body:
// the cipher seed is the sum of `v` only (a seed that includes `t` does not decode — cipher_test.go), and the
// value is not in the decoded plaintext. Recovered from check.har and here.har (four real POST URLs).
func PostURL(scriptURL string) (string, error) {
	u, err := url.Parse(scriptURL)
	if err != nil {
		return "", fmt.Errorf("sbsd: script url: %w", err)
	}
	t := u.Query().Get("t")
	u.RawQuery, u.Fragment = "", ""
	if t != "" {
		u.RawQuery = url.Values{"t": {t}}.Encode()
	}
	return u.String(), nil
}
