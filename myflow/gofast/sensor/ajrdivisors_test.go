package sensor

import (
	"encoding/json"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
)

// The expected values below were produced by a REAL Chrome 154 browser, not by this code: captures/
// delivery_browser154_divisors.json is its login session (five sensor posts, decoded with the script's own
// transpose key). The ajr head there is divisors(max(row)) capped at 6 entries.

type browserDelivery struct {
	Section0      string   `json:"section0"`
	TransposeSeed int      `json:"transposeSeed"`
	Din           []int    `json:"din"`
	Dvc           string   `json:"dvc"`
	AjrSamples    []string `json:"ajrSamples"`
	Script        string   `json:"script"`
}

func loadBrowserDelivery(t *testing.T) browserDelivery {
	t.Helper()
	b, err := os.ReadFile("../captures/delivery_browser154_divisors.json")
	if err != nil {
		t.Skip(err)
	}
	var d browserDelivery
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// TestDivisorsHeadMatchesTheBrowser: five (row -> head) pairs from the browser. They pin the three things
// that are easy to get subtly wrong: it is the MAXIMUM column (not a fixed one), a prime lists only 1 and
// itself, and the list stops at six entries (513 never reaches 19*27).
func TestDivisorsHeadMatchesTheBrowser(t *testing.T) {
	enc := AjrEncoding{Kind: "divisors", Reduce: "max", Limit: 6}
	for _, c := range []struct {
		row  []int
		want string
	}{
		{[]int{3, 1, 27, 291, 158}, "1,291,3,97"},
		{[]int{4, 1, 361, 513, 254}, "1,513,3,171,9,57"}, // 19*27 is cut off by the limit
		{[]int{13, 1, 490, 523, 253}, "1,523"},           // 523 is prime
		{[]int{10, 1, 400, 519, 256}, "1,519,3,173"},
		{[]int{20, 1, 527, 526, 242}, "1,527,17,31"}, // max is a DIFFERENT column here than in the rows above
	} {
		if got := enc.head(c.row); got != c.want {
			t.Errorf("head(%v) = %q, want %q", c.row, got, c.want)
		}
	}
	// min must NOT explain the same rows: that is what lets the payloads decide between the two.
	if (AjrEncoding{Kind: "divisors", Reduce: "min", Limit: 6}).head([]int{3, 1, 27, 291, 158}) == "1,291,3,97" {
		t.Error("min and max give the same head, so the samples could not tell them apart")
	}
	// No positive maximum: the script leaves the head at 0.
	if got := enc.head([]int{0, 0, 0}); got != "0" {
		t.Errorf("head of an all-zero row = %q, want 0", got)
	}
	// A perfect square lists its root once.
	if got := enc.head([]int{36}); got != "1,36,2,18,3,12" {
		t.Errorf("head(36) = %q, want the limit to stop it at 1,36,2,18,3,12", got)
	}
	if got := (AjrEncoding{Kind: "divisors", Reduce: "max", Limit: 6}).head([]int{16}); got != "1,16,2,8,4" {
		t.Errorf("head(16) = %q, want 1,16,2,8,4 (4*4 pushes 4 once)", got)
	}
}

// TestDivisorsInferenceFromTheBrowsersOwnSamples: the payload route settles max-versus-min, which the
// source cannot (both are decoder-hidden names) — and refuses when the static hint disagrees.
func TestDivisorsInferenceFromTheBrowsersOwnSamples(t *testing.T) {
	d := loadBrowserDelivery(t)
	want := AjrEncoding{Kind: "divisors", Reduce: "max", Limit: 6}

	got, err := InferAjrEncoding(d.AjrSamples)
	if err != nil || *got != want {
		t.Errorf("without a hint: %+v, %v; want %+v", got, err, want)
	}
	got, err = InferAjrEncoding(d.AjrSamples, &AjrEncoding{Kind: "divisors", Limit: 6})
	if err != nil || *got != want {
		t.Errorf("with the static limit hint: %+v, %v; want %+v", got, err, want)
	}
	// A hint that contradicts the samples must yield nothing rather than a rule that fits by luck.
	if got, err := InferAjrEncoding(d.AjrSamples, &AjrEncoding{Kind: "divisors", Limit: 8}); err == nil {
		t.Errorf("a limit-8 hint was accepted for samples that stop at 6: %+v", got)
	}
}

// TestGeneratedDivisorsSessionCommitsToItsRow: whatever rows the generator draws, the head it emits must
// be the divisors of THAT row's maximum — the same commitment the edge recomputes from parts 2 and 3.
func TestGeneratedDivisorsSessionCommitsToItsRow(t *testing.T) {
	d := loadBrowserDelivery(t)
	enc := &AjrEncoding{Kind: "divisors", Reduce: "max", Limit: 6}
	sd := ScriptData{Din: d.Din, Dvc: d.Dvc, Key: d.TransposeSeed, Ver: d.Section0, Ajr: enc}
	const anchor = int64(1787150869513)
	activity := &LoginActivity{}
	checked := 0
	for post := 0; post < 3; post++ {
		rng := rand.New(rand.NewSource(int64(post) + 5))
		wire := GenerateLoginSensor(4342068, d.TransposeSeed, sd, d.Section0,
			"https://accounts.zalando.com/authenticate", "https://accounts.zalando.com/x/y",
			"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/154.0.0.0 Safari/537.36",
			"pl-PL,pl;q=0.9", anchor+int64(post)*9000, anchor, post, rng, activity)
		r := DecodeV3(wire)
		if !r.OK {
			t.Fatalf("post %d: %s", post, r.Reason)
		}
		flat, err := FlattenGrid(InvTransposeGrid(r.Plain, d.TransposeSeed))
		if err != nil {
			t.Fatalf("post %d: %v", post, err)
		}
		var ajr string
		json.Unmarshal([]byte(flat["ajr"]), &ajr)
		parts := strings.Split(ajr, "|")
		if len(parts) != 3 {
			t.Fatalf("post %d: ajr %q is not head|idx|row", post, ajr)
		}
		var row []int
		for _, c := range strings.Split(parts[2], ",") {
			n, err := strconv.Atoi(c)
			if err != nil {
				t.Fatalf("post %d: row %q: %v", post, parts[2], err)
			}
			row = append(row, n)
		}
		if want := enc.head(row); parts[0] != want {
			t.Errorf("post %d: head %q does not commit to its own row %v (want %q)", post, parts[0], row, want)
		}
		checked++
	}
	if checked != 3 {
		t.Fatalf("checked %d posts", checked)
	}
}

// TestBrowserDeliveryConstants pins the constants of the browser's script: din and dvc are the browser's
// own (decoded from its sensors), so static extraction is being held to ground truth, not to itself.
func TestBrowserDeliveryConstants(t *testing.T) {
	t.Setenv("GOFAST_AKRUN", "0") // static only: section0 is what node supplies for this script
	d := loadBrowserDelivery(t)
	st := ExtractStatic(d.Script)
	if !st.Confidence.Din || !st.Confidence.Dvc {
		t.Fatalf("din/dvc not resolved: %v", st.Notes)
	}
	if strings.Join(strings.Fields(strings.Trim(strings.Replace(strings.Trim(jsonInts(st.Data.Din), "[]"), ",", " ", -1), " ")), " ") !=
		strings.Join(strings.Fields(strings.Trim(strings.Replace(strings.Trim(jsonInts(d.Din), "[]"), ",", " ", -1), " ")), " ") {
		t.Errorf("din = %v, the browser's is %v", st.Data.Din, d.Din)
	}
	if st.Data.Dvc != d.Dvc {
		t.Errorf("dvc = %q, the browser's is %q", st.Data.Dvc, d.Dvc)
	}
	if st.AjrPartial == nil || st.AjrPartial.Kind != "divisors" || st.AjrPartial.Limit != 6 {
		t.Errorf("static ajr reading = %+v, want a divisors head with limit 6", st.AjrPartial)
	}
	if st.Data.Ajr != nil {
		t.Errorf("static claimed a complete ajr %+v; the reducer is not readable, so it must stay partial", st.Data.Ajr)
	}
}

func jsonInts(v []int) string { b, _ := json.Marshal(v); return string(b) }
