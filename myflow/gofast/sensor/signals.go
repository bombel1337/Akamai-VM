package sensor

import (
	"regexp"
	"strconv"
	"strings"
)

// signals.go reproduces the per-POST `signals` field hash that rides in the sensor
// grid as "<hash>,<number>,<key>". The <hash> is produced by the akamai VM function
// decompiled as C4 (../../../out_progs/SIGNALS_HASH_C4.js) and validated byte-exact
// against live captures (ghostwire/akamai/validate_c4.py -> 3/3). It is a behavioral
// integrity value (its main input nKS is the movement summary) yet fully deterministic
// from client-side inputs — no server secret.
//
// Inputs (names per the live builder; rotate per delivery):
//   bnq   timing/counter number
//   nKS   movement-summary string ("dir,dist,...|total")
//   h46   event counter
//   do6   event counter (== nKS "|total" when there are events)
//   ua    navigator.userAgent
//   startTs  bmak.startTs (session anchor, ms epoch)

// signalsAlphabet is the 31-char char-select alphabet (dY) the hash draws from.
const signalsAlphabet = "a3cd9efghiYjklm7opqrs1uvwQxyBz2"

// toInt32 mirrors JS ToInt32 (used by &, |, ^, <<, >> on Numbers).
func toInt32(n int64) int64 {
	n &= 0xFFFFFFFF
	if n&0x80000000 != 0 {
		return n - 0x100000000
	}
	return n
}

// djb2Signals is the script's m6(): h=5381; h=(h*33)^c per char; return h>>>0.
func djb2Signals(s string) int64 {
	h := int64(5381)
	for _, ch := range s {
		h = toInt32(toInt32(h*33) ^ int64(ch))
	}
	return h & 0xFFFFFFFF
}

// cleanUA is DI(): userAgent with backslashes and double-quotes stripped.
func cleanUA(ua string) string {
	return strings.NewReplacer("\\", "", "\"", "").Replace(ua)
}

// SignalsHash returns the 20-ish char <hash> for the signals field.
func SignalsHash(bnq int64, nKS string, h46, do6 int64, ua string, startTs int64) string {
	sF := cleanUA(ua)
	uaTail := sF
	if len(sF) > 32 {
		uaTail = sF[len(sF)-32:]
	}
	dY := signalsAlphabet

	vi := strconv.FormatInt(do6, 10) + strconv.FormatInt(startTs, 10) + uaTail + strconv.FormatInt(h46, 10)
	f6 := djb2Signals(vi)
	pQ := strconv.FormatInt(f6, 2)

	// build the sub-alphabet rT
	rT := make([]byte, 0, len(dY))
	for yy := 0; yy < len(dY); yy++ {
		if pQ[yy%len(pQ)] == '1' || yy%3 == 0 {
			rT = append(rT, dY[yy])
		}
	}

	m5 := strconv.FormatInt(bnq, 10) + nKS + strconv.FormatInt(h46, 10)
	f6 += djb2Signals(m5)
	d0 := strconv.FormatInt(f6, 2)
	for len(d0) < 6 {
		d0 += "0"
	}

	// bd: 6 chars from a bit-mix loop (constants hV=5, Uz=1, tY-cz=2 resolved; the
	// Math.random term cancels, so this is deterministic).
	var bd strings.Builder
	for bf := 0; bf < 6; bf++ {
		vJ := int64(d0[bf] - '0')
		jz := int64(rT[bf%len(rT)])
		w9 := toInt32(toInt32(jz<<5) | toInt32(jz>>uint(vJ)))
		kq := toInt32(jz<<uint(3*vJ)) - jz
		g9 := toInt32(int64(7*vJ) ^ toInt32(jz+2))
		v := w9*kq - g9
		if v < 0 {
			v = -v
		}
		bd.WriteByte(rT[v%int64(len(rT))])
	}

	// tI: chars of rT indexed by each decimal digit of String(h46)+String(startTs+bnq)
	var tI strings.Builder
	v9 := strconv.FormatInt(h46, 10) + strconv.FormatInt(startTs+bnq, 10)
	for wl := 0; wl < len(v9); wl++ {
		w5 := int64(v9[wl]-'0') % int64(len(rT))
		tI.WriteByte(rT[w5])
	}

	return tI.String() + bd.String()
}

// SignalsField assembles the full sensor `signals` field value "<hash>,<number>,<key>".
//
//	number — a per-POST elapsed timer (lM5 = Date.now()-FR in the script; small, ms).
//	key    — the 12-letter transpose permutation spec (session-constant, e.g.
//	         "g+e+l+c+j+d+a+h+b+f+k+i+"); for generation it is our own transpose key.
//
// nKS (the movement-summary string that feeds the hash) is produced by the script's
// pmZ() encoder over a ~10-element array; reproducing it exactly is the remaining RE
// piece, so it is passed in here.
func SignalsField(bnq int64, nKS string, h46, do6, number int64, key, ua string, startTs int64) string {
	return SignalsHash(bnq, nKS, h46, do6, ua, startTs) +
		"," + strconv.FormatInt(number, 10) + "," + key
}

// signalsFieldRe matches the in-grid `signals` value "<hash>,<number>,<key>" (key = 10-14
// "<letter>+" tokens). kcRe matches the nKS timing fingerprint "n,m,n,m,...|total".
var (
	signalsFieldRe = regexp.MustCompile(`[A-Za-z0-9]{16,24},[0-9]{1,7},((?:[a-l]\+){10,14})`)
	kcRe           = regexp.MustCompile(`[0-9],[0-9]{2,9},[0-9],[0-9]{2,9}[0-9,]*\|([0-9]+)`)
)

// ApplySignals recomputes the `signals` field in a (transposed) sensor plaintext for the given
// per-POST session params, keeping the in-grid nKS (the kc field) and the transpose key, and
// preserving the field's <number>. Used to refresh a captured template's signals for a new
// session (new anchor/UA/post index). Returns the updated plaintext and whether it was applied.
//
//	bnq     = sendMs - anchorMs (session-elapsed at this POST)
//	h46     = POST sequence index (0,1,2,...)
//	ua/startTs = this session's userAgent / anchor epoch
func ApplySignals(plain string, bnq, h46 int64, ua string, startTs int64) (string, bool) {
	kc := kcRe.FindString(plain) // the nKS value (includes "|total")
	if kc == "" {
		return plain, false
	}
	do6 := int64(0)
	if i := strings.LastIndexByte(kc, '|'); i >= 0 {
		do6, _ = strconv.ParseInt(kc[i+1:], 10, 64)
	}
	loc := signalsFieldRe.FindStringSubmatchIndex(plain)
	if loc == nil {
		return plain, false
	}
	old := plain[loc[0]:loc[1]]
	number := "0"
	if parts := strings.Split(old, ","); len(parts) == 3 {
		number = parts[1]
	}
	key := plain[loc[2]:loc[3]]
	repl := SignalsHash(bnq, kc, h46, do6, ua, startTs) + "," + number + "," + key
	return plain[:loc[0]] + repl + plain[loc[1]:], true
}
