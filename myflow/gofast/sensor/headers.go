package sensor

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// headers.go derives the client-hint HTTP headers that MUST accompany a generated login sensor. akamai cross-checks
// the request's Sec-CH-UA / Sec-CH-UA-Full-Version-List against the sensor grid's userAgentData brands (sww.s047 /
// s065). Because we normalize the replayed capture to one Chrome build, the caller can't hardcode these — they must
// match the sensor byte-for-byte (grease brand + version included). So the API returns them from the sensor it built.

var brandArrRe = func(field string) *regexp.Regexp {
	return regexp.MustCompile(`"` + field + `":(\[[^\]]*\])`)
}

type brandEntry struct {
	Brand   string `json:"brand"`
	Version string `json:"version"`
}

// brandsHeader extracts the userAgentData brand array `field` (s047 low-entropy or s065 full-version) from a decoded
// canonical grid and formats it as an HTTP Sec-CH-UA(-Full-Version-List) header value:
//
//	`"Not;A=Brand";v="8", "Chromium";v="146", "Google Chrome";v="146"`
func brandsHeader(canon, field string) string {
	m := brandArrRe(field).FindStringSubmatch(canon)
	if m == nil {
		return ""
	}
	var brands []brandEntry
	if json.Unmarshal([]byte(m[1]), &brands) != nil {
		return ""
	}
	parts := make([]string, 0, len(brands))
	for _, b := range brands {
		parts = append(parts, fmt.Sprintf("%q;v=%q", b.Brand, b.Version))
	}
	return strings.Join(parts, ", ")
}

// SecChUaHeaders returns the Sec-CH-UA and Sec-CH-UA-Full-Version-List header values that match the given generated
// login sensor, decoding it with the session's transpose seed (carried in ctx). Returns empty strings if the sensor
// isn't a decodable login grid (e.g. the product-page path). The caller sends these on the sensor POST so the
// request's client hints agree with the sensor's userAgentData.
func SecChUaHeaders(sensorData, ctx string) (secChUa, fullVersionList string) {
	c, err := decodeContext(ctx)
	if err != nil {
		return "", ""
	}
	tseed := c.TSeed
	if tseed == 0 {
		tseed = c.Seed
	}
	canon, ok := decodeWithSeed(sensorData, tseed)
	if !ok {
		return c.Brands, c.BrandsFull
	}
	// The opening sensor's sww is reduced to `{"s024":-1}` like the vendor's, so it has no brands to read.
	// GenerateSession resolved them once and parked them in the context precisely for this call.
	if s047 := brandsHeader(canon, "s047"); s047 == "" {
		return c.Brands, c.BrandsFull
	}
	// Both the cleared Windows capture and the older vendor fixture put full
	// versions in s065. The older s048 is a duplicate of the low-entropy s047;
	// the current generation omits s048 entirely.
	return brandsHeader(canon, "s047"), brandsHeader(canon, "s065")
}
