package sensor

import (
	"strings"
	"testing"
)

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
