package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gofast/sbsd"
)

// Plan v6 N1: a statically learned SBSD build checks itself before customers depend on it. On 10-26/27 four new
// build formats broke learning, and each was first seen as a customer's 422 or a refused challenge. The checks run
// in the background right after a build is stored, their verdict is kept with the build (sbsd.Build.Check) and shown
// on the dashboard's Builds tab; a failed one also logs one "FAILED" line. A build that does not learn at all is
// recorded too (sbsdstatic/failed.json), so the Builds tab lists it with its reason.

// staticHealth is what a static read (static.json) says about itself.
type staticHealth struct {
	Prefix   string   `json:"prefix"`
	Names    []string `json:"names"`
	Decoded  int      `json:"decodedSites"`
	Failed   int      `json:"failedSites"`
	Traps    int      `json:"nTrap"`
	Opaque   int      `json:"nOpaque"`
	ArrDebug []string `json:"arrDebug"`
	Programs []any    `json:"programs"`
	Error    string   `json:"error"`
	Encoders struct {
		Page   *struct{ Shift *int } `json:"page"`
		Worker *struct{ Shift *int } `json:"worker"`
		Roots  map[string][]string   `json:"roots"`
		// Separators maps a plain build's list separator ("," ";" "|") onto this build's ("^" "$" "!" in 38e7)
		Separators map[string]string `json:"separators"`
	} `json:"encoders"`

	Dropped []string `json:"-"` // name arrays the reader had to drop (a name in them did not decode)
	Encodes bool     `json:"-"` // the build encodes its device values
}

func (h staticHealth) shift(e *struct{ Shift *int }) string {
	if e == nil || e.Shift == nil {
		return "?"
	}
	return fmt.Sprintf("%+d", *e.Shift)
}

func readStaticHealth(path string) (staticHealth, error) {
	var h staticHealth
	raw, err := os.ReadFile(path)
	if err != nil {
		return h, err
	}
	if err := json.Unmarshal(raw, &h); err != nil {
		return h, err
	}
	if h.Error != "" {
		return h, fmt.Errorf("%.300s", h.Error)
	}
	nameRe := regexp.MustCompile(`"` + regexp.QuoteMeta(h.Prefix) + `\d{3}"`)
	for _, a := range h.ArrDebug {
		if len(nameRe.FindAllString(a, -1)) >= 2 {
			h.Dropped = append(h.Dropped, a)
		}
	}
	h.Encodes = h.Encoders.Page != nil || h.Encoders.Worker != nil || len(h.Encoders.Roots) > 0
	return h, nil
}

// sbsdCode is a build's answer code (1V, 8k, q4; 2UIU in d0e6): two to four letters and digits, a letter among them.
var sbsdCode = regexp.MustCompile(`^(?:[0-9]*[A-Za-z][0-9A-Za-z]*)$`)

// sbsdFormatProblems checks a learned build's templates against its own static read and node's run of its script
// (readDir: the folder sbsdLearnStaticIn wrote): the read is whole, and an encoding build gets encoded values.
func sbsdFormatProblems(readDir string, b sbsd.Build) []string {
	var out []string
	h, err := readStaticHealth(filepath.Join(readDir, "static.json"))
	if err != nil {
		return []string{"static read: " + err.Error()}
	}
	if h.Failed > 0 {
		out = append(out, fmt.Sprintf("%d strings did not decode", h.Failed))
	}
	if len(h.Dropped) > 0 {
		out = append(out, fmt.Sprintf("%d name arrays dropped (a decoder trap ran?)", len(h.Dropped)))
	}
	if !h.Encodes {
		return out
	}
	if h.Encoders.Page == nil || h.Encoders.Worker == nil || len(h.Encoders.Roots) == 0 {
		out = append(out, "the build encodes its values, but an encoder or its signals were not found")
	}
	var node map[string]json.RawMessage
	if raw, err := os.ReadFile(filepath.Join(readDir, sbsdNodeSignals)); err == nil {
		json.Unmarshal(raw, &node)
	}
	for host, base := range b.Bases {
		var t struct {
			Signals map[string]json.RawMessage `json:"signals"`
		}
		if json.Unmarshal([]byte(base), &t) != nil {
			out = append(out, host+": template does not parse")
			continue
		}
		var plain, words, seps []string
		for k, raw := range t.Signals {
			var s string
			if json.Unmarshal(raw, &s) != nil {
				continue
			}
			// a list joined the plain way where node's own answer joins it the build's way
			var n0 string
			if json.Unmarshal(node[k], &n0) == nil {
				for old, nw := range h.Encoders.Separators {
					if nw != old && strings.Contains(n0, nw) && strings.Contains(s, old) && !strings.Contains(s, nw) {
						seps = append(seps, k)
						break
					}
				}
			}
			if strings.HasPrefix(s, "Mozilla/5.0") || s == "Win32" {
				plain = append(plain, k) // a device value the build would have encoded
			}
			var n string
			if (s == "true" || s == "false") && json.Unmarshal(node[k], &n) == nil && len(n) >= 2 && len(n) <= 4 && sbsdCode.MatchString(n) &&
				n != "true" && n != "null" && n != "NaN" { // node's own word is no code
				words = append(words, k) // the build answers this test in a code
			}
		}
		sort.Strings(plain)
		sort.Strings(words)
		if len(plain) > 0 {
			out = append(out, fmt.Sprintf("%s: device values sent plain, the build encodes them: %s", host, strings.Join(plain, ",")))
		}
		if len(words) > 0 {
			out = append(out, fmt.Sprintf("%s: test answers in words where the build answers in codes: %s", host, strings.Join(words, ",")))
		}
		sort.Strings(seps)
		if len(seps) > 0 {
			out = append(out, fmt.Sprintf("%s: lists joined with the plain separators where the build uses its own: %s", host, strings.Join(seps, ",")))
		}
	}
	return out
}

// sbsdCheckBuild runs every check on a freshly learned build: format, then the checksum oracle on a body made from
// the template of the page it was learned on.
func sbsdCheckBuild(b sbsd.Build, script []byte, scriptURL, readDir string) sbsd.Check {
	problems := sbsdFormatProblems(readDir, b)
	page := "https://" + sbsd.HostOf(scriptURL) + "/"
	body, err := sbsdMakeBody(nil, b, scriptURL, page, flowUA, sbsd.LevelFresh, time.Now())
	if err == nil {
		_, _, err = sbsdFixChecksums(script, scriptURL, page, "", sbsdSampleBmSo, body, b.Constants.TransposeSeed)
	}
	if err != nil {
		problems = append(problems, "checksums: "+err.Error())
	}
	return sbsd.Check{OK: len(problems) == 0, Problems: problems, At: time.Now().UTC().Format(time.RFC3339)}
}

// sbsdCheckInBackground checks a build the server has just learned and stores the verdict with it.
func sbsdCheckInBackground(st *sbsd.Store, b sbsd.Build, script []byte, scriptURL string) {
	go func() {
		c := sbsdCheckBuild(b, script, scriptURL, sbsdLearnedDir(b.ID))
		if c.OK {
			fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s check ok\n", b.ID)
		} else {
			fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s check FAILED: %s\n", b.ID, strings.Join(c.Problems, "; "))
		}
		// the stored build may have gained a page since: put the verdict on the latest copy
		cur, ok := st.Get(b.ID)
		if !ok {
			return
		}
		cur.Check = &c
		if err := st.Put(cur); err != nil {
			fmt.Fprintf(os.Stderr, "gofast serve: sbsd build %s: storing its check: %v\n", b.ID, err)
		}
	}()
}

// ---- builds that do not learn -------------------------------------------------------------------------------

// sbsdFailure is a build static learning refused: the dashboard lists it until the build learns.
type sbsdFailure struct {
	Reason    string `json:"reason"`
	FirstSeen string `json:"firstSeen"`
	LastSeen  string `json:"lastSeen"`
	Count     int    `json:"count"`
}

var sbsdFailuresMu sync.Mutex

func sbsdFailuresPath() string { return filepath.Join(sbsdStaticDir(), "failed.json") }

func sbsdReadFailures() map[string]sbsdFailure {
	m := map[string]sbsdFailure{}
	if raw, err := os.ReadFile(sbsdFailuresPath()); err == nil {
		json.Unmarshal(raw, &m)
	}
	return m
}

// sbsdRecordFailure notes that build id did not learn, and why (err nil: it learned, so it is taken off the list).
func sbsdRecordFailure(id string, err error) {
	sbsdFailuresMu.Lock()
	defer sbsdFailuresMu.Unlock()
	m := sbsdReadFailures()
	if err == nil {
		if _, ok := m[id]; !ok {
			return
		}
		delete(m, id)
	} else {
		now := time.Now().UTC().Format(time.RFC3339)
		f := m[id]
		if f.FirstSeen == "" {
			f.FirstSeen = now
		}
		f.LastSeen, f.Reason = now, err.Error()
		f.Count++
		m[id] = f
	}
	raw, _ := json.MarshalIndent(m, "", " ")
	_ = os.MkdirAll(sbsdStaticDir(), 0o755)
	_ = os.WriteFile(sbsdFailuresPath(), raw, 0o644)
}
