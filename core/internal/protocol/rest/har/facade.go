package har

import "fmt"

// MaxShapesBytes is the largest shapes document a scrub writes or a decode
// reads.
const MaxShapesBytes = maxShapesBytes

// CheckParams checks P1 param patterns exactly as the scrub does, so an app
// can refuse a bad config before any parse. Errors wrap ErrParamPattern and
// name a pattern by position, never by value.
func CheckParams(params []string) error {
	_, err := parsePatterns(params)
	return err
}

// Inspect decodes a shapes document the way a re-scrub does: strictly, then
// sanitized. Anything else, a raw capture included, is an error wrapping
// ErrUnsupportedHAR.
func Inspect(data []byte) (Shapes, error) {
	if !IsShapes(data) {
		return Shapes{}, fmt.Errorf("not a HAR shapes document: %w", ErrUnsupportedHAR)
	}
	return decodeShapes(data)
}
