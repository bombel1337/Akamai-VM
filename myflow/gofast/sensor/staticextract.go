package sensor

import (
	"fmt"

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
// its integrity checks. Measured cold-start on five deliveries — sensor/debug.json, three sandbox dumps
// and cap2 — at 7-18s each (TestExtractStaticOracle / …ColdStartFixtures):
//
//	ver — YES. section0 is an obfuscated string constant, recovered by cracking the string tables
//	      (~2.5s). This overturns Sessions 3-4's conclusion that section0 was a hash of the device
//	      fingerprint that could only be captured, never computed.
//	key — YES. The numeric constants are a digit-substitution cipher whose alphabet is pinned by the fixed
//	      transpose LCG constants; the seed is then the sole irregular value in the seed band
//	      (pipeline.SelectTransposeSeed), searched across ALL of the delivery's numeric tables. Verified on
//	      two independent deliveries; the selector refuses rather than guessing when more than one value
//	      survives the filter, because a wrong seed makes the grid unparseable.
//	din — YES, 5/5 deliveries. It is not a literal anywhere in the script: the base table is emitted
//	      unpermuted and the ordering is applied at runtime (RE_STATE cont.66). It is recovered instead by
//	      replaying the checks — their arithmetic trace Z6d selects one of five baked candidate tables
//	      (pipeline.PredictDin, cont.122-125).
//	dvc — YES on 4/5, from the SAME check run: dvc is those checks' LETTER trace where Z6d is their
//	      arithmetic trace (pipeline.PredictDvc, cont.128-133). cap2 does not fit the measured execution
//	      order and its two candidate tokens differ by a pair of exactly-commuting multiplications, so no
//	      arithmetic can separate them — it comes back AMBIGUOUS rather than guessed, and the caller
//	      supplies dvc from a reference sensor or the cache.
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

	if ver, ok := pipeline.ExtractSection0Static(script); ok {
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
	if vals, ok := pipeline.AllNumberConstants(script); !ok {
		res.Notes = append(res.Notes, "static: numeric constant tables not decoded, so no transpose seed")
	} else if seed, cands, ok := pipeline.SelectTransposeSeed(vals); ok {
		res.Data.Key = seed
		res.Confidence.Key = true
	} else {
		// Ambiguity here is not something to guess through: the wrong seed makes the grid unparseable.
		res.Notes = append(res.Notes,
			fmt.Sprintf("static: transpose seed ambiguous, %d candidates in the seed band: %v", len(cands), cands))
	}

	// din and dvc are two traces of ONE run of the delivery's integrity checks (cont.128), so the checks
	// are solved ONCE and both constants are read off the result. Solving deobfuscates a ~550 KB script,
	// so this is the expensive half of the extraction — callers cache it per delivery (ImportScriptData).
	solve, err := pipeline.SolveChecks(script)
	if err != nil {
		res.Notes = append(res.Notes, "static: integrity checks not solvable, so no din/dvc: "+err.Error())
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
		// The measured nested execution order does not fit this delivery (cont.132 saw one such in four).
		// Several tokens satisfy the arithmetic and only one is right, so REFUSE — the caller supplies dvc
		// from a reference sensor or the cache instead.
		res.Notes = append(res.Notes, fmt.Sprintf(
			"static: dvc ambiguous — the measured nested order does not fit this delivery; %d candidate tokens",
			len(cands)))
	default:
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
	if !e.Confidence.Dvc && other.Dvc != "" {
		e.Data.Dvc, e.Confidence.Dvc = other.Dvc, true
	}
	return e
}
