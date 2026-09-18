package sensor

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// s048 is the older generation's duplicate LOW-entropy brand list. Full
// versions are in s065 in both the cleared Windows capture and vendor fixture.
func TestSecChUaFullVersionsMatchClearedCaptures(t *testing.T) {
	const windowsSeed = 5577796
	wire, _ := loadFieldSetCapture(t, "../captures/win_cleared/win_cleared_p1.txt", windowsSeed)
	fx := loadFixtureForTest(t)
	vendorSD, err := fx.ScriptData()
	if err != nil {
		t.Fatal(err)
	}
	for _, capture := range []struct {
		name string
		wire string
		seed int
	}{
		{"Windows153", wire, windowsSeed},
		{"olderVendor", fx.FullPosts()[0].SensorData, vendorSD.Key},
	} {
		t.Run(capture.name, func(t *testing.T) {
			fields := fieldSetFromWire(t, capture.wire, capture.seed)
			var sww map[string]json.RawMessage
			if err := json.Unmarshal([]byte(fields["sww"]), &sww); err != nil {
				t.Fatal(err)
			}
			expected := func(key string) string {
				t.Helper()
				var brands []brandEntry
				if err := json.Unmarshal(sww[key], &brands); err != nil || len(brands) == 0 {
					t.Fatalf("capture has no brand list at %s", key)
				}
				parts := make([]string, len(brands))
				for i, b := range brands {
					parts[i] = fmt.Sprintf("%q;v=%q", b.Brand, b.Version)
				}
				return strings.Join(parts, ", ")
			}
			wantLow, wantFull := expected("s047"), expected("s065")
			if wantLow == wantFull {
				t.Fatal("capture must distinguish major versions from full versions")
			}
			gotLow, gotFull := SecChUaHeaders(capture.wire, encodeContext(Context{TSeed: capture.seed}))
			if gotLow != wantLow || gotFull != wantFull {
				t.Errorf("client hints differ from captured brand lists:\n low:  got %s\n       want %s\n full: got %s\n       want %s", gotLow, wantLow, gotFull, wantFull)
			}
		})
	}
}

// TestSecChUaHeaders drives the full serve path (GenerateSession) with a Chrome-146 target UA and checks the
// returned Sec-CH-UA headers match the sensor: normalized to 146, with the capture's real grease brand preserved.
func TestSecChUaHeaders(t *testing.T) {
	if PoolSize() == 0 {
		t.Skip("empty pool")
	}
	ua146 := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36"
	in := SensorInput{
		PageUrl:       "https://accounts.zalando.com/authenticate",
		ScriptUrl:     "https://accounts.zalando.com/AA/uLiiSb9SuNrOfX3u/BB",
		UserAgent:     ua146,
		Bmsz:          "298355DAB8D15D034D8073D5CE452E7E~YAAQNWReaLzjt~4337972~3618374",
		Section0:      "9BM3o1p2oDSAUcXf0y0ehu311xPLJpUBSw5vEE4oXO0=",
		AnchorMs:      1783400000000,
		TransposeSeed: 520228,
	}
	sd, ctx, err := GenerateSession(in, "")
	if err != nil {
		t.Fatal(err)
	}
	secChUa, fvl := SecChUaHeaders(sd, ctx)
	t.Logf("Sec-CH-UA: %s", secChUa)
	t.Logf("Sec-CH-UA-Full-Version-List: %s", fvl)
	if secChUa == "" {
		t.Fatal("empty Sec-CH-UA")
	}
	// must reference Chromium/Chrome at 146, and NOT 150
	if !strings.Contains(secChUa, `"Chromium";v="146"`) || !strings.Contains(secChUa, `"Google Chrome";v="146"`) {
		t.Errorf("Sec-CH-UA missing 146 Chromium/Chrome: %s", secChUa)
	}
	if strings.Contains(secChUa, `v="150"`) || strings.Contains(secChUa, `v="150.`) ||
		strings.Contains(fvl, `v="150"`) || strings.Contains(fvl, `v="150.`) {
		t.Errorf("residual 150 in headers: %s | %s", secChUa, fvl)
	}
}
