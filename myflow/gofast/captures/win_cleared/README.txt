Real Windows Chrome 153 session that CLEARED (_abck ~0~), captured via ghostwire debug pipe (navigator.webdriver=false).
page: https://www.zalando.pl/myaccount/ -> accounts.zalando.com/authenticate
transposeSeed: 5577796  (same for all four payloads)
Field sets (strict JSON decode, corrected 2026-09-14): p0 = 39 fields;
p1/p2/p3 = 64 fields. p3 is a full grid, not a five-field idle grid.
The previous 5/17 counts were diagnostic corruption: strings.Trim(..., `"`)
removed a genuine trailing ciphertext quote before inverse transposition.
Read these raw sensor strings intact (spaces can be ciphertext too), then require
valid JSON after decryption and inverse transposition before counting fields.
All 13 formerly claimed extras occur in p1/p2/p3:
dsi ffl hls if o9 oev pde per pus sde sww tev wsl
The reduced p0 omits dsi/hls/wsl but includes the other ten.
pur preserves a decoded redirect_uri in p0 and percent-encoded query values in
p1/p2/p3. This capture does not support an always-encode URL rule.
script.js SHA256: 5bc3c0a7595dadcecfbeecd67709c0b22b2001ab2dcc24bb9ee2f9fb8b7cc9fc
Use as the ground-truth field set a real browser emits for this site/flow.
