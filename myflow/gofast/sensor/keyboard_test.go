package sensor

import (
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// keyboardSession generates one three-post login session and returns each post's flattened grid.
func keyboardSession(t *testing.T, ages []int64) []map[string]string {
	t.Helper()
	const (
		cipherSeed = 4342068
		tseed      = 5198923
		section0   = "XCAMVgflkboitovOz+s1Szg8cle12DyP6C06jUXvLFE="
		pageURL    = "https://accounts.zalando.com/authenticate"
		scriptURL  = "https://accounts.zalando.com/x/y"
		ua         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
		anchor     = int64(1787150869513)
	)
	sd := ScriptData{
		Din: []int{9, 17, 5, 20, 3, 0, 2, 18, 21, 16, 11, 12, 8, 6, 22, 13, 14, 1, 15, 4, 19, 10, 7},
		Dvc: "e+f+b+a+j+d+h+k+c+l+i+g+", Key: tseed, Ver: section0,
		Ajr: &AjrEncoding{Kind: "sha256-sum"},
	}
	activity := &LoginActivity{}
	var out []map[string]string
	for post, age := range ages {
		rng := rand.New(rand.NewSource(int64(post) + 11))
		sensor := GenerateLoginSensor(cipherSeed, tseed, sd, section0, pageURL, scriptURL, ua,
			"pl-PL,pl;q=0.9", anchor+age, anchor, post, rng, activity)
		r := DecodeV3(sensor)
		if !r.OK {
			t.Fatalf("post %d: %s", post, r.Reason)
		}
		flat, err := FlattenGrid(InvTransposeGrid(r.Plain, tseed))
		if err != nil {
			t.Fatalf("post %d: %v", post, err)
		}
		out = append(out, flat)
	}
	return out
}

func kevRows(t *testing.T, flat map[string]string) [][]int {
	t.Helper()
	kev := strings.Trim(flat["kev"], `"`)
	if kev == "" {
		return nil
	}
	var rows [][]int
	for _, r := range strings.Split(strings.TrimSuffix(kev, ";"), ";") {
		var cols []int
		for _, c := range strings.Split(r, ",") {
			v, err := strconv.Atoi(c)
			if err != nil {
				t.Fatalf("kev column %q is not a number in row %q", c, r)
			}
			cols = append(cols, v)
		}
		if len(cols) != 7 {
			t.Fatalf("kev row %q has %d columns, want 7", r, len(cols))
		}
		rows = append(rows, cols)
	}
	return rows
}

func num(t *testing.T, flat map[string]string, key string) int {
	t.Helper()
	v, err := strconv.Atoi(strings.Trim(flat[key], `"`))
	if err != nil {
		t.Fatalf("%s = %q: %v", key, flat[key], err)
	}
	return v
}

// TestKeyboardCountersAreDerivedFromTheRows pins the relations read off hyper's cleared session and the
// real browser capture: kc counts the rows, kevl is 1 plus every column of them, and tovl is the sum of
// the component accumulators. A modelled counter that disagrees with the rows beside it is a
// contradiction inside one request — the class of defect this project trusts as evidence.
func TestKeyboardCountersAreDerivedFromTheRows(t *testing.T) {
	posts := keyboardSession(t, []int64{20, 4200, 9000})
	for i, flat := range posts {
		rows := kevRows(t, flat)
		if got := num(t, flat, "mst.kc"); got != len(rows) {
			t.Errorf("post %d: kc = %d, but kev carries %d rows", i, got, len(rows))
		}
		want := 1
		for _, r := range rows {
			for _, c := range r {
				want += c
			}
		}
		if got := num(t, flat, "mst.kevl"); got != want {
			t.Errorf("post %d: kevl = %d, want 1 + the sum of every kev column = %d", i, got, want)
		}
		tovl := (num(t, flat, "mst.mevl") - 32) + (num(t, flat, "mst.kevl") - 1) +
			num(t, flat, "mst.dmvl") + num(t, flat, "mst.devl")
		if got := num(t, flat, "mst.tovl"); got != tovl {
			t.Errorf("post %d: tovl = %d, want (mevl-32)+(kevl-1)+dmvl+devl = %d", i, got, tovl)
		}
	}
}

// TestKeyboardWindowsDoNotOverlap holds the property both references show: each post reports only the
// keystrokes since the previous one, renumbered from 0. Re-sending the history would double-count kevl
// and put tovl at odds with the sum the edge recomputes.
func TestKeyboardWindowsDoNotOverlap(t *testing.T) {
	posts := keyboardSession(t, []int64{20, 4200, 9000})
	if rows := kevRows(t, posts[0]); len(rows) != 0 {
		t.Errorf("post 0 carries %d keystrokes; the opening sensor fires before the visitor types", len(rows))
	}
	// A keydown and its keypress share one millisecond in both references (hyper: `0,1,630` and
	// `1,3,630`), so time is non-decreasing WITHIN a post and strictly later ACROSS posts.
	prevPostLastT := -1
	typed := 0
	for i, flat := range posts {
		rows := kevRows(t, flat)
		typed += len(rows)
		within := -1
		for j, r := range rows {
			if r[0] != j {
				t.Fatalf("post %d row %d: index column is %d, want rows renumbered from 0", i, j, r[0])
			}
			if r[2] < within {
				t.Errorf("post %d row %d: t=%d goes backwards within the post (previous %d)", i, j, r[2], within)
			}
			if r[2] <= prevPostLastT {
				t.Errorf("post %d row %d: t=%d was already reported by an earlier post (last %d)", i, j, r[2], prevPostLastT)
			}
			within = r[2]
		}
		if len(rows) > 0 {
			prevPostLastT = rows[len(rows)-1][2]
		}
	}
	if typed == 0 {
		t.Fatal("the session typed nothing at all")
	}
}

// TestKeyboardRowShape checks the columns against the references: three events per character in the
// order keydown, keypress, keyup; the character key masked as -2; the layout width constant per post.
func TestKeyboardRowShape(t *testing.T) {
	posts := keyboardSession(t, []int64{20, 4200, 9000})
	var kinds []int
	for i, flat := range posts {
		rows := kevRows(t, flat)
		width := 0
		for _, r := range rows {
			kinds = append(kinds, r[1])
			if r[3] != -2 {
				t.Errorf("post %d: key code %d, want the masked -2 both references use for characters", i, r[3])
			}
			if r[4] != 0 || r[5] != 0 {
				t.Errorf("post %d: columns 4,5 = %d,%d, want 0,0", i, r[4], r[5])
			}
			if width == 0 {
				width = r[6]
			} else if r[6] != width {
				t.Errorf("post %d: layout width %d differs from %d within one post", i, r[6], width)
			}
		}
	}
	for i := 0; i+2 < len(kinds); i += 3 {
		if kinds[i] != 1 || kinds[i+1] != 3 || kinds[i+2] != 2 {
			t.Fatalf("event %d..%d = %v, want the 1,3,2 keydown/keypress/keyup cycle", i, i+2, kinds[i:i+3])
		}
	}
}
