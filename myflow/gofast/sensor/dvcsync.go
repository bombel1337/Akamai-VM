package sensor

import (
	"strconv"
	"strings"
)

// dvcsync.go makes the bisect harness dvc-aware.
//
// `dvc` is an INTEGRITY HASH over other grid fields (tovl, delt, ajr, ajt[1], sts, ua — see
// synthDvcPrefix / RE_STATE cont.22). That breaks the bisect's core assumption that a field can be
// transplanted in isolation: swapping ONE of dvc's inputs into the vendor's carrier grid leaves the
// vendor's dvc hashing values that are no longer there, so the arm fails for a reason the harness
// created rather than because our value is wrong.
//
// The live bisect showed exactly that signature — every group containing a dvc input broke
// (counters: tovl+delt, ajr: ajr+ajt, identity: sts+dvc) and every group containing none cleared, an
// 8/8 partition. RecomputeDvc closes the loop: after substitution, re-derive the dvc prefix from the
// PATCHED grid's own inputs so each arm is internally consistent again and tests its values on merit.
//
// The `n` and permutation tokens are preserved: n is caller-internal per-post state the server cannot
// recompute, and the permutation is per-delivery. Only the prefix — the part that is a pure function of
// posted fields — is rewritten, so a failure after this isolates the prefix.

// RecomputeDvc rewrites a canonical grid's dvc PREFIX from that grid's OWN dvc inputs, keeping the
// grid's existing `n` and permutation tokens. It reports whether the rewrite happened; a grid missing
// any input (e.g. the reduced first post) is returned untouched.
func RecomputeDvc(canon string) (string, bool) {
	dvcRaw, ok := GetGridField(canon, "dvc")
	if !ok {
		return canon, false
	}
	parts := strings.SplitN(strings.Trim(dvcRaw, `"`), ",", 3)
	if len(parts) != 3 {
		return canon, false
	}
	in, ok := dvcInputsOf(canon)
	if !ok {
		return canon, false
	}
	prefix, _ := synthDvcPrefix(in.tovl, in.l6, in.delt, in.ajr, in.sts, in.ua)
	return SetGridField(canon, "dvc", `"`+prefix+","+parts[1]+","+parts[2]+`"`), true
}

type dvcInputs struct {
	tovl, delt, l6 int
	sts            int64
	ajr, ua        string
}

// dvcInputsOf reads the six values the dvc prefix hashes out of a canonical grid. L6 is ajt's SECOND
// field (the post index), not the whole ajt string.
func dvcInputsOf(canon string) (dvcInputs, bool) {
	var in dvcInputs
	num := func(name string) (int, bool) {
		v, ok := GetGridField(canon, name)
		if !ok {
			return 0, false
		}
		n, err := strconv.Atoi(strings.TrimSpace(v))
		return n, err == nil
	}
	str := func(name string) (string, bool) {
		v, ok := GetGridField(canon, name)
		if !ok {
			return "", false
		}
		return strings.Trim(v, `"`), true
	}
	var ok bool
	if in.tovl, ok = num("tovl"); !ok {
		return in, false
	}
	if in.delt, ok = num("delt"); !ok {
		return in, false
	}
	stsRaw, ok := GetGridField(canon, "sts")
	if !ok {
		return in, false
	}
	sts, err := strconv.ParseInt(strings.TrimSpace(stsRaw), 10, 64)
	if err != nil {
		return in, false
	}
	in.sts = sts
	if in.ajr, ok = str("ajr"); !ok {
		return in, false
	}
	if in.ua, ok = str("ua"); !ok {
		return in, false
	}
	ajt, ok := str("ajt")
	if !ok {
		return in, false
	}
	f := strings.Split(ajt, ",")
	if len(f) < 2 {
		return in, false
	}
	if in.l6, err = strconv.Atoi(strings.TrimSpace(f[1])); err != nil {
		return in, false
	}
	return in, true
}
