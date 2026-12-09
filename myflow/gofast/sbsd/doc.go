package sbsd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// doc.go reads and writes SBSD messages WITHOUT reordering their keys. Go maps do not keep order, and the order
// is part of what the script emits (and of the comma-piece layout the transpose shuffles), so a mutation that
// re-serialised through a map would no longer be a faithful copy of the message it started from.

// KV is one member of a JSON object, in source order. Raw is the value exactly as written.
type KV struct {
	Key string
	Raw json.RawMessage
}

// ParseOrdered splits a JSON object into its members in source order.
func ParseOrdered(objText string) ([]KV, error) {
	dec := json.NewDecoder(strings.NewReader(objText))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("sbsd: not a JSON object")
	}
	var out []KV
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := kt.(string)
		if !ok {
			return nil, errors.New("sbsd: object key is not a string")
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		out = append(out, KV{key, raw})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	return out, nil
}

// MarshalOrdered writes members back as a compact JSON object in the given order.
func MarshalOrdered(kvs []KV) string {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, kv := range kvs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(jsString(kv.Key))
		b.WriteByte(':')
		b.Write(kv.Raw)
	}
	b.WriteByte('}')
	return b.String()
}

// jsString is JSON.stringify for a string: like encoding/json but WITHOUT its HTML escaping (<, >, & stay
// literal, as they do in the browser), which would otherwise change the message's length and comma layout.
func jsString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimRight(b.String(), "\n")
}

// JSString exposes jsString for building values in a mutation.
func JSString(s string) json.RawMessage { return json.RawMessage(jsString(s)) }

var (
	firstKeys = []string{"ver", "signals", "perf", "s", "tid"}
	laterKeys = []string{"ver", "ke", "me", "te", "se", "tve", "ts", "ind", "ref", "f", "s", "tid"}
	signalKey = regexp.MustCompile(`^[A-Za-z]{2}[0-9]{3}$`)
)

// Shape describes what a message turned out to be.
type Shape struct {
	First   bool // s == "f": the first post (signals); otherwise "t"
	Signals int  // number of signals (first post)
}

// CheckShape verifies a decoded message has the schema both real scripts emit, in the order they emit it.
//
// It exists because "decodes to valid JSON" is NOT enough to identify the transpose seed: swapping two
// comma-pieces inside one of the long `me`/`ke` strings leaves valid JSON, so several wrong seeds pass that
// test (measured: 3 seeds for one real post, 2 for another). A wrong permutation cannot keep the top-level keys
// in place, so this is what separates the real seed from the lookalikes.
func CheckShape(plain string) (Shape, error) {
	kvs, err := ParseOrdered(plain)
	if err != nil {
		return Shape{}, err
	}
	keys := make([]string, len(kvs))
	for i, kv := range kvs {
		keys[i] = kv.Key
	}
	get := func(k string) json.RawMessage {
		for _, kv := range kvs {
			if kv.Key == k {
				return kv.Raw
			}
		}
		return nil
	}
	var kind string
	if err := json.Unmarshal(get("s"), &kind); err != nil {
		return Shape{}, errors.New("sbsd: no s field")
	}
	var ver string
	if json.Unmarshal(get("ver"), &ver) != nil || len(ver) != 24 || !strings.HasSuffix(ver, "==") {
		return Shape{}, fmt.Errorf("sbsd: ver %q is not a 16-byte base64 token", ver)
	}
	var tid string
	if json.Unmarshal(get("tid"), &tid) != nil || len(tid) < 12 {
		return Shape{}, errors.New("sbsd: tid missing or too short")
	}
	switch kind {
	case "f":
		// firstKeys must come first, in order. Some builds then append late-resolving signals at the TOP
		// level after tid — the 2026-12-08 build 3942775fafe0's embedded f (inside later posts) carries
		// mH328 and mH469 there, duplicating two of its own signals. Tolerate extra trailing keys as long
		// as each matches the strict signal-name pattern (<2 letters><3 digits>); a scrambled lookalike
		// seed yields non-signal garbage there, so it is still rejected and seed disambiguation holds.
		if !hasPrefixKeys(keys, firstKeys) {
			return Shape{}, fmt.Errorf("sbsd: first-post keys are %v, want %v as a prefix", keys, firstKeys)
		}
		for _, k := range keys[len(firstKeys):] {
			if !signalKey.MatchString(k) {
				return Shape{}, fmt.Errorf("sbsd: unexpected first-post key %q after %v", k, firstKeys)
			}
		}
		sig, err := ParseOrdered(string(get("signals")))
		if err != nil {
			return Shape{}, fmt.Errorf("sbsd: signals: %w", err)
		}
		if len(sig) < 60 || len(sig) > 200 {
			return Shape{}, fmt.Errorf("sbsd: %d signals is not a plausible count", len(sig))
		}
		for _, kv := range sig {
			if !signalKey.MatchString(kv.Key) {
				return Shape{}, fmt.Errorf("sbsd: signal key %q is not <2 letters><3 digits>", kv.Key)
			}
		}
		if _, err := strconv.Atoi(strings.TrimSpace(string(get("perf")))); err != nil {
			return Shape{}, errors.New("sbsd: perf is not an integer")
		}
		return Shape{First: true, Signals: len(sig)}, nil
	case "t":
		if !equalStrings(keys, laterKeys) {
			return Shape{}, fmt.Errorf("sbsd: later-post keys are %v, want %v", keys, laterKeys)
		}
		var ts string
		if json.Unmarshal(get("ts"), &ts) != nil || len(ts) != 13 {
			return Shape{}, errors.New("sbsd: ts is not a 13-digit epoch")
		}
		// f is the first post again, embedded as an OBJECT (not a string): it must itself be a well-formed first post
		// with the SAME ver. This is what rules out the lookalike seeds — they scramble pieces inside f while leaving
		// the top level intact.
		inner := string(get("f"))
		if sh, err := CheckShape(inner); err != nil || !sh.First {
			return Shape{}, fmt.Errorf("sbsd: f is not a well-formed first post: %v", err)
		}
		var innerVer string
		if kv, _ := ParseOrdered(inner); len(kv) > 0 {
			json.Unmarshal(kv[0].Raw, &innerVer)
		}
		if innerVer != ver {
			return Shape{}, errors.New("sbsd: f carries a different ver than the message")
		}
		// me / ke are event rows `idx,type,t,x,y;` numbered from 0 in order.
		for _, k := range []string{"me", "ke"} {
			var rows string
			if json.Unmarshal(get(k), &rows) != nil {
				return Shape{}, fmt.Errorf("sbsd: %s is not a string", k)
			}
			if err := checkRows(rows); err != nil {
				return Shape{}, fmt.Errorf("sbsd: %s: %w", k, err)
			}
		}
		return Shape{}, nil
	}
	return Shape{}, fmt.Errorf("sbsd: s = %q", kind)
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// hasPrefixKeys reports whether want is a prefix of got, in order.
func hasPrefixKeys(got, want []string) bool {
	if len(got) < len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// checkRows verifies an event-row string: "" or ";"-terminated rows of >=5 comma-separated integers whose first
// column counts 0, 1, 2, ... — the global event counter.
func checkRows(rows string) error {
	if rows == "" {
		return nil
	}
	for i, row := range strings.Split(strings.TrimSuffix(rows, ";"), ";") {
		cols := strings.Split(row, ",")
		if len(cols) < 5 {
			return fmt.Errorf("row %d has %d columns", i, len(cols))
		}
		for _, c := range cols {
			if _, err := strconv.Atoi(c); err != nil {
				return fmt.Errorf("row %d has a non-integer column %q", i, c)
			}
		}
		if n, _ := strconv.Atoi(cols[0]); n != i {
			return fmt.Errorf("row %d is numbered %d", i, n)
		}
	}
	return nil
}
