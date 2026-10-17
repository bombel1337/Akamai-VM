package sensor

import (
	"fmt"
	"sync"

	"gofast/pipeline"
)

// staticextract.go recovers a delivery's constants from the script BYTES ALONE — no Node, no JS engine,
// nothing executed.
//
// This replaces localextract.go's akrun path. Running akamai's own script under a Node mock is both slow
// (a spawn plus a 550 KB parse, minutes) and WRONG in a way that matters: akrun reads Node's real
// navigator and the din-permuting step never executes there, so it returns an identity din and a dvc that
// differs by a character (see localextract.go's STATUS block). Working from the source has neither
// problem, and it cannot be detected by the script because the script never runs.
//
// What this establishes. ver/key are READ out of the delivery's tables; din/dvc are COMPUTED by replaying
// its integrity checks. All four resolve on every capture carrying a recorded truth — 9 of 9, zero wrong
// (sensor.TestCorpusNeverWrong) — in 2-7s per delivery cold (TestExtractStaticStageTiming):
//
//	ver — YES. section0 is an obfuscated string constant, recovered by cracking the string tables. This
//	      overturns Sessions 3-4's conclusion that section0 was a hash of the device fingerprint that
//	      could only be captured, never computed.
//	key — YES. The numeric constants are a digit-substitution cipher whose alphabet is pinned by the fixed
//	      transpose LCG constants; the seed is then the sole irregular value in the seed band
//	      (pipeline.SelectTransposeSeed), searched across ALL of the delivery's numeric tables. The selector
//	      refuses when more than one value survives the filter — but a LONE survivor is only the seed if the
//	      tables decoded completely, and it cannot tell that case from "one survivor because the real seed
//	      was never extracted". A live delivery returned 7265373 with full confidence against a true seed of
//	      4288427. So key is additionally gated on ver: both come from the same table crack, and a missing
//	      section0 means that crack was partial.
//	din — YES. It is not a literal anywhere in the script: the base table is emitted unpermuted and the
//	      ordering is applied at runtime (RE_STATE cont.66). It is recovered instead by replaying the
//	      checks — their arithmetic trace Z6d selects one of five baked candidate tables
//	      (pipeline.PredictDin, cont.122-125).
//	dvc — YES, from the SAME check run: dvc is those checks' LETTER trace where Z6d is their arithmetic
//	      trace (pipeline.PredictDvc, cont.128-133). Its letter ORDER is the checks' execution order, which
//	      is read from the owners' call sites (pipeline/dvcorder.go, cont.136) — not from their source
//	      order, which is randomised per delivery, and not from their COUNT, which was a coincidence that
//	      held on three deliveries and failed on two.
//
// It reports per-field confidence rather than returning plausible-looking values, because a wrong din or
// dvc is structurally wrong however good the field VALUES are: akamai cannot inverse-transpose the grid,
// and the session, proxy and account are burned for nothing.

// ExtractStatic recovers what can be established from the script source alone.
//
// Fields it cannot establish are left zero with Confidence false and a note saying why. Callers must
// check Confidence — never Data alone.
func ExtractStatic(script string) ExtractedScriptData {
	var res ExtractedScriptData
	if script == "" {
		res.Notes = append(res.Notes, "static: empty script")
		return res
	}

	// The four stages below are independent pure functions of the same script — the section0 table crack,
	// the numeric-table decode, the check solve and the ajr format read share no state and none reads the
	// others' output — so
	// they RUN CONCURRENTLY and the cold-start cost becomes the slowest of them rather than their sum.
	//
	// Worth doing because this is a request path with a ~2s budget, and the stages are individually
	// expensive: measured per delivery at 0.3-2.1s for section0 and 1-3s for the solve
	// (TestExtractStaticStageTiming). Their RESULTS are still combined below in the original order, so the
	// notes, the precedence and the ver-gate on key are exactly as they were; only the waiting overlaps.
	var (
		wg      sync.WaitGroup
		ver     string
		verOK   bool
		vals    []int
		valsOK  bool
		solve   *pipeline.CheckSolve
		solveEr error
		ajr     pipeline.AjrFormat
		ajrEr   error
	)
	wg.Add(4)
	go func() { defer wg.Done(); ver, verOK = pipeline.ExtractSection0Static(script) }()
	go func() { defer wg.Done(); vals, valsOK = pipeline.AllNumberConstants(script) }()
	go func() { defer wg.Done(); solve, solveEr = pipeline.SolveChecks(script) }()
	go func() { defer wg.Done(); ajr, ajrEr = pipeline.PredictAjrFormat(script) }()
	wg.Wait()

	if verOK {
		res.Data.Ver = ver
		res.Confidence.Ver = true
	} else {
		res.Notes = append(res.Notes, "static: section0 (ver) not recovered from the string tables")
	}

	// AllNumberConstants, not ExtractNumberTable: a delivery keeps its constants across SEVERAL tables that
	// share one alphabet, and the seed is not always in the biggest. Delivery 2's sits in a 27-entry table
	// that cannot be solved alone — too few LCG cribs to pin an alphabet — but decodes fully under the
	// alphabet recovered from its neighbour. Reading only the primary table is what made static `key`
	// recovery look oracle-specific (RE_STATE cont.89/92).
	if !valsOK {
		res.Notes = append(res.Notes, "static: numeric constant tables not decoded, so no transpose seed")
	} else if seed, cands, ok := pipeline.SelectTransposeSeed(vals); ok && res.Confidence.Ver {
		res.Data.Key = seed
		res.Confidence.Key = true
	} else if ok {
		// SelectTransposeSeed found exactly one candidate, but a lone candidate only means the seed when
		// the tables decoded COMPLETELY. It cannot tell "one survivor" from "one survivor because the real
		// seed was never extracted" — and that second case is not hypothetical: a live delivery returned
		// 7265373 with full confidence against a true seed of 4288427, having decoded neither.
		//
		// section0 and the seed come from the SAME table crack, so a missing section0 is evidence that the
		// crack was partial and the seed is not trustworthy either. Refusing here costs a 422 on a
		// delivery that would otherwise have been served a WRONG seed — an unparseable grid, and a session,
		// proxy and account burned with no error anywhere.
		res.SeedCandidate = seed
		res.Notes = append(res.Notes, fmt.Sprintf(
			"static: transpose seed %d found but section0 was not, so the table crack was partial and the "+
				"seed is not trustworthy; refusing rather than risking an unparseable grid", seed))
	} else {
		// Ambiguity here is not something to guess through: the wrong seed makes the grid unparseable.
		res.Notes = append(res.Notes,
			fmt.Sprintf("static: transpose seed ambiguous, %d candidates in the seed band: %v", len(cands), cands))
	}

	// The ajr head format is read off the head builder (pipeline/ajrformat.go). It is not one of the four
	// constants MissingConstants reports: only the login flow needs it, and serve checks it there.
	if ajrEr != nil {
		res.Notes = append(res.Notes, "static: ajr format not recovered: "+ajrEr.Error())
	} else if ajr.ReducerUnknown {
		// divisors: the shape and the list limit are read, but max-versus-min is a decoder-hidden name. Keep
		// what was read as a HINT, leave Ajr unset, and let the script's own payloads settle the rest — this
		// must not return early: din and dvc are still to be read below.
		res.AjrPartial = &AjrEncoding{Kind: ajr.Kind, Limit: ajr.Limit}
		res.Notes = append(res.Notes, fmt.Sprintf(
			"static: ajr is a %s head (limit %d); its max/min reducer is read from the script's own payloads", ajr.Kind, ajr.Limit))
	} else {
		enc := AjrEncoding{Kind: ajr.Kind}
		var encErr error
		if ajr.Kind == "rotate-tail" {
			// Canonical form: a splice that amounts to a rotation is stored as one, so it compares equal to
			// the same head read by any other route (a cache entry, the payloads).
			enc, encErr = NewAjrMove(ajr.Start, ajr.Rotate, ajr.Prepend)
		}
		if encErr == nil {
			encErr = enc.Valid()
		}
		if encErr != nil {
			res.Notes = append(res.Notes, "static: ajr format rejected: "+encErr.Error())
		} else {
			res.Data.Ajr = &enc
			res.AjrInferred = ajr.MethodInferred
			if ajr.StartAssumedZero {
				res.Notes = append(res.Notes, "static: ajr rotation start did not resolve, read as 0")
			}
		}
	}

	// din and dvc are two traces of ONE run of the delivery's integrity checks (cont.128), so the checks
	// are solved ONCE (above, concurrently with the other two stages) and both constants are read off the
	// result. Solving deobfuscates a ~550 KB script, so this is the expensive half of the extraction —
	// callers cache it per delivery (ImportScriptData).
	if solveEr != nil {
		res.Notes = append(res.Notes, "static: integrity checks not solvable, so no din/dvc: "+solveEr.Error())
		return res
	}
	if din, idx, _, err := solve.Din(); err != nil {
		res.Notes = append(res.Notes, "static: din not resolved: "+err.Error())
	} else if len(din) != dinFieldCount {
		// Defensive: a candidate table of the wrong width is not this delivery's din.
		res.Notes = append(res.Notes,
			fmt.Sprintf("static: din candidate has %d entries, want %d", len(din), dinFieldCount))
	} else {
		res.Data.Din, res.Confidence.Din = din, true
		res.Notes = append(res.Notes, fmt.Sprintf("static: din from Ht candidate %d", idx))
	}
	switch dvc, cands, err := solve.Dvc(); {
	case err != nil:
		res.Notes = append(res.Notes, "static: dvc not resolved: "+err.Error())
	case dvc == "":
		// The nested checks' execution order was not recovered from their owners' call sites, so several
		// tokens satisfy the arithmetic equally and only one is right. REFUSE — the caller supplies dvc from
		// a reference sensor or the cache instead.
		//
		// The diagnostic is the whole value of this branch. This is the stage most exposed to akamai
		// re-shaping the delivery, and it names the check, its owner function and the call-site shapes that
		// were found, so the fix is to add a checkRole for the new shape rather than to re-derive how dvc
		// works from scratch (RE_STATE cont.136).
		note := fmt.Sprintf("static: dvc not recovered; %d candidate tokens satisfy the arithmetic", len(cands))
		if why := solve.NestedOrderDiagnostic(); why != "" {
			note += " — " + why
		}
		res.Notes = append(res.Notes, note)
	default:
		// Well-formedness only — a repeat or a letter outside the vocabulary means the token was misread.
		// The LENGTH is not checked: a delivery uses the subset of checks it contains, and the cleared
		// vendor fixture emits only ten letters. A short token that is genuinely a missed check cannot be
		// told apart from a legitimately short one without the script or a reference sensor.
		if err := validDvcPerm(dvc); err != nil {
			res.Notes = append(res.Notes, "static: dvc rejected: "+err.Error())
			break
		}
		res.Data.Dvc, res.Confidence.Dvc = dvc, true
	}
	return res
}

// MissingConstants names the fields a caller still has to source elsewhere. Empty means the extraction is
// complete enough to build a sensor from.
func (e ExtractedScriptData) MissingConstants() []string {
	var missing []string
	if !e.Confidence.Ver {
		missing = append(missing, "ver")
	}
	if !e.Confidence.Key {
		missing = append(missing, "key")
	}
	if !e.Confidence.Din {
		missing = append(missing, "din")
	}
	if !e.Confidence.Dvc {
		missing = append(missing, "dvc")
	}
	return missing
}

// Merge fills this extraction's unconfident fields from another source (a cache hit, a reference sensor),
// and returns the result. Confident fields are never overwritten — a value read out of the script itself
// is better evidence than one inferred from a payload.
func (e ExtractedScriptData) Merge(other ScriptData) ExtractedScriptData {
	if !e.Confidence.Ver && other.Ver != "" {
		e.Data.Ver, e.Confidence.Ver = other.Ver, true
	}
	if !e.Confidence.Key && other.Key > 0 {
		e.Data.Key, e.Confidence.Key = other.Key, true
	}
	if !e.Confidence.Din && len(other.Din) == dinFieldCount {
		e.Data.Din, e.Confidence.Din = other.Din, true
	}
	if !e.Confidence.Dvc && other.Dvc != "" && validDvcPerm(other.Dvc) == nil {
		e.Data.Dvc, e.Confidence.Dvc = other.Dvc, true
	}
	if e.Data.Ajr == nil && other.Ajr != nil && other.Ajr.Valid() == nil {
		a := *other.Ajr
		e.Data.Ajr = &a
	}
	return e
}
