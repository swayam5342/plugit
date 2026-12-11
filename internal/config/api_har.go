package config

import core "github.com/swayam5342/plugit-core"

// harFormat is the source.format of a HAR capture.
const harFormat = "har"

// validateHAR checks the har: section (SPEC P1). A HAR source must record
// its templating version, so a newer plugit never re-templates it silently;
// params are checked by the scrub's own rule, before any parse.
func (c *API) validateHAR(bad func(string, string, ...any)) {
	if c.Source.Format != harFormat {
		if c.HAR != nil {
			bad("har", "only allowed with source.format: har")
		}
		return
	}
	h := c.HAR
	if h == nil {
		h = &HARConfig{}
	}
	switch t := h.Templating; {
	case t == 0:
		bad("har.templating", "missing (plugit add writes it; this plugit's version is %d)", core.LatestHARTemplating)
	case t < 0:
		bad("har.templating", "must be between 1 and %d", core.LatestHARTemplating)
	case t > core.LatestHARTemplating:
		bad("har.templating", "%d: needs a newer plugit (this one knows templating 1 to %d)", t, core.LatestHARTemplating)
	}
	if len(h.Params) > MaxHARParams {
		bad("har.params", "at most %d patterns", MaxHARParams)
	} else if err := core.CheckHARParams(h.Params); err != nil {
		bad("har.params", "%v", err)
	}
}
