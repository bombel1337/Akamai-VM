package sensor

// ContextInfo is the part of a session context the serve log reports per post: which post this was,
// which delivery it was built for, and when the session started.
type ContextInfo struct {
	Seq      int
	AnchorMs int64
	Section0 string
	TSeed    int
	Exp      string // the session's experiment arm (experiment.go)
	Key      int    // the delivery's transpose key the posts were built with (0 if unknown)
	Clone    int    // 1 + the grid_pool index grid_clone replays (0 = none)
	Fallback int    // posts that asked for grid_clone but came from the generator
}

// DescribeContext reads a context string returned by GenerateSession. ok is false for an empty or
// malformed context.
func DescribeContext(ctx string) (ContextInfo, bool) {
	if ctx == "" {
		return ContextInfo{}, false
	}
	c, err := decodeContext(ctx)
	if err != nil {
		return ContextInfo{}, false
	}
	sec0 := c.Section0
	if sec0 == "" && c.SD != nil {
		sec0 = c.SD.Ver
	}
	exp, clone, fb := "", 0, 0
	if c.Activity != nil {
		exp, clone, fb = c.Activity.Exp, c.Activity.Clone, c.Activity.Fallback
	}
	key := c.TSeed
	if key == 0 && c.SD != nil {
		key = c.SD.Key
	}
	return ContextInfo{Seq: c.Seq, AnchorMs: c.AnchorMs, Section0: sec0, TSeed: c.TSeed, Exp: exp, Key: key,
		Clone: clone, Fallback: fb}, true
}
