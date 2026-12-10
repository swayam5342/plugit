package ingest

// Options is the protocol-neutral parse configuration handed to a Format. Each
// Format reads the subset that applies to it and ignores the rest. Every
// field is part of the parse Request, so it reaches the isolate child and the
// manifest cache key (TestRequestEveryFieldChangesKey). Every field must
// treat empty the same as nil: Canonical() drops empties, so a field where
// empty != nil would get a colliding cache key.
type Options struct {
	// REST subset.
	Prefix           string `json:"prefix,omitempty"`
	MaxDescription   int    `json:"max_description,omitempty"`
	AllowUnsafePaths bool   `json:"allow_unsafe_paths,omitempty"`

	// GraphQL subset (zero for REST).
	SelectionDepth int `json:"selection_depth,omitempty"`
	MaxFields      int `json:"max_fields,omitempty"`
	// ResponseFields is toolset -> tool key -> selected response fields.
	ResponseFields map[string]map[string][]string `json:"response_fields,omitempty"`

	// HAR subset: the templating version (0 = latest) and the user's
	// "turn this literal into a param" patterns.
	HARTemplating int      `json:"har_templating,omitempty"`
	HARParams     []string `json:"har_params,omitempty"`

	// Endpoint is the API's pinned endpoint (every protocol).
	Endpoint string `json:"endpoint,omitempty"`
}
