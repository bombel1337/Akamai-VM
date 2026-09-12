package sensor

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

// TestIsAjrDigestChecked settles whether the `ajr` digest is verified by the edge.
//
// We emit a random sha256 there because its preimage is unknown, and it has been assumed to be a defect.
// That assumption has never been tested. It is cheap to test: take payloads that DO clear, replace ONLY
// the digest with a different well-formed one, and post from the same plain client.
//
//	clears -> the digest is opaque to the edge; our random one is fine and ajr leaves the worklist
//	fails  -> it is verified, and finding the preimage is required
//
// Everything else in the payload is untouched — same prefix, f3, meta, cipher seed, transpose, and the
// rest of the grid — so the arm isolates the digest alone.
//
//	WREDPAGE=<login url> go test ./sensor -run TestIsAjrDigestChecked -v -count=1 -timeout 30m
func TestIsAjrDigestChecked(t *testing.T) {
	page := os.Getenv("WREDPAGE")
	if page == "" {
		t.Skip("set WREDPAGE to the login url")
	}
	w, err := OpenWred()
	if err != nil {
		t.Skipf("no wred: %v", err)
	}
	defer w.Close()

	const macUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/151.0.0.0 Safari/537.36"

	// control: genuine payloads, untouched
	ctl := openABSession(t, w, page, "")
	ctlStatus := ctl.post(t, "genuine", page, macUA, ctl.payloads[:3])
	ctl.close()
	if ctlStatus != "0" {
		t.Fatalf("control did not clear (~%s~) — void run, retry", ctlStatus)
	}

	// ROUND-TRIP CONTROL: decode and re-encode with NOTHING changed. The digest arm re-encodes too, so
	// without this a failure there could be the round trip rather than the digest — the same
	// uncontrolled-arm mistake that made every bisect verdict today worthless.
	rt := openABSession(t, w, page, "")
	var same []string
	identical := 0
	for _, p := range rt.payloads[:3] {
		d := DecodeV3(p)
		if !d.OK {
			t.Fatalf("payload does not decode")
		}
		canon := InvTransposeGrid(d.Plain, rt.sd.Key)
		head := strings.SplitN(p, ";", 6)
		body := encodeV3(d.Section0, d.Meta, d.Seed, transpose(canon, ":", rt.sd.Key))
		out := strings.Join(head[:5], ";") + ";" + body
		if out == p {
			identical++
		}
		same = append(same, out)
	}
	t.Logf("round-trip reproduced %d/3 payloads byte-for-byte", identical)
	rtStatus := rt.post(t, "reencode", page, macUA, same)
	rt.close()
	if rtStatus != "0" {
		t.Fatalf("the ROUND TRIP alone broke the clear (~%s~) — the digest arm would prove nothing", rtStatus)
	}

	// arm: the same kind of session, with ONLY the ajr digest replaced
	s := openABSession(t, w, page, "")
	defer s.close()
	var mutated []string
	changed := 0
	for _, p := range s.payloads[:3] {
		d := DecodeV3(p)
		if !d.OK {
			t.Fatalf("payload does not decode")
		}
		canon := InvTransposeGrid(d.Plain, s.sd.Key)
		ajr, ok := GetGridField(canon, "ajr")
		if !ok {
			mutated = append(mutated, p)
			continue
		}
		val := strings.Trim(ajr, `"`)
		parts := strings.SplitN(val, "|", 2)
		// a different, equally well-formed digest: base64 of a 64-char hex sha256
		var b [32]byte
		_, _ = rand.Read(b[:])
		sum := sha256.Sum256(b[:])
		fresh := base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(sum[:])))
		if len(parts) == 2 {
			val = fresh + "|" + parts[1]
		} else {
			val = fresh
		}
		out := SetGridField(canon, "ajr", `"`+val+`"`)
		head := strings.SplitN(p, ";", 6)
		body := encodeV3(d.Section0, d.Meta, d.Seed, transpose(out, ":", s.sd.Key))
		mutated = append(mutated, strings.Join(head[:5], ";")+";"+body)
		changed++
	}
	t.Logf("replaced the ajr digest on %d payloads (everything else byte-identical)", changed)
	armStatus := s.post(t, "ajr-swap", page, macUA, mutated)

	switch armStatus {
	case "0":
		t.Logf("RESULT: CLEARED with a foreign ajr digest — the digest is NOT verified by the edge, so " +
			"our random one is fine and ajr is not the blocker")
	default:
		t.Logf("RESULT: ~%s~ — replacing only the ajr digest broke a payload that otherwise clears, so "+
			"the digest IS verified and its preimage is required", armStatus)
	}
}
