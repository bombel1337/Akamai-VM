package sensor

import (
	"fmt"

	"gofast/pipeline"
)

// staticextract.go recovers a delivery's constants from the script BYTES ALONE — no Node, no JS engine,
// nothing executed.
//
// This replaces localextract.go's akrun path for the two fields it can establish. Running akamai's own
// script under a Node mock is both slow (a spawn plus a 550 KB parse, seconds) and WRONG in a way that
// matters: akrun reads Node's real navigator and the din-permuting step never executes there, so it
// returns an identity din and a dvc that differs by a character (see localextract.go's STATUS block).
// Reading the constants out of the source has neither problem, and it cannot be detected by the script
// because the script never runs.
//
// What this establishes, measured against the oracle delivery in sensor/debug.json:
//
//	ver — YES. section0 is an obfuscated string constant, recovered by cracking the string tables
//	      (~2.5s). This overturns Sessions 3-4's conclusion that section0 was a hash of the device
//	      fingerprint that could only be captured, never computed.
//	key — YES. The numeric constants are a digit-substitution cipher whose alphabet is pinned by the fixed
//	      transpose LCG constants; the seed is then the sole irregular value in the seed band
//	      (pipeline.SelectTransposeSeed), searched across ALL of the delivery's numeric tables. Verified on
//	      two independent deliveries; the selector refuses rather than guessing when more than one value
//	      survives the filter, because a wrong seed makes the grid unparseable.
//	din — NO. The 23-element field order is NOT a literal anywhere in the script. The block's base table
//	      is emitted unpermuted and the permutation is applied by a function defined in VM bytecode
//	      (RE_STATE cont.66). See DinBaseOrderIsIdentity below.
//	dvc — NO. The letter permutation is likewise not a static literal.
//
// So this extractor is authoritative for ver+key and silent about din+dvc. It reports per-field
// confidence rather than returning plausible-looking values, because a wrong din or dvc is structurally
// wrong however good the field VALUES are: akamai cannot inverse-transpose the grid, and the session,
// proxy and account are burned for nothing.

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

	res.Notes = append(res.Notes,
		"static: din not recoverable from source — the field order is applied by VM bytecode, not stored as a literal",
		"static: dvc letter permutation not recoverable from source")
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
