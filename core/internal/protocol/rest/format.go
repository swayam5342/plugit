package rest

import (
	"log/slog"

	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/har"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/openapi"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/postman"
	"github.com/swayam5342/plugit/core/model"
)

// restOptions maps the protocol-neutral ingest options onto the options the
// REST parsers share (openapi.Options is postman.Options). libopenapi's
// diagnostics are discarded: the parse runs in the isolate child, whose
// stdout carries only the response.
func restOptions(o ingest.Options) openapi.Options {
	return openapi.Options{
		Prefix:           o.Prefix,
		MaxDescription:   o.MaxDescription,
		AllowUnsafePaths: o.AllowUnsafePaths,
		Logger:           slog.New(slog.DiscardHandler),
	}
}

// OpenapiFormat is the openapi ingest.Format: an OpenAPI 3.x or Swagger 2.0
// document.
type OpenapiFormat struct{}

// Name returns "openapi".
func (OpenapiFormat) Name() string { return "openapi" }

// Protocol returns model.REST.
func (OpenapiFormat) Protocol() model.Protocol { return model.REST }

// Detect reports whether data is an OpenAPI or Swagger document that is not
// a Postman collection.
func (OpenapiFormat) Detect(data []byte) bool {
	return openapi.IsOpenAPI(data) && !postman.Detect(data)
}

// Parse loads data as OpenAPI and builds its manifest.
func (OpenapiFormat) Parse(data []byte, opts ingest.Options) (*model.Manifest, error) {
	return openapi.Parse(data, restOptions(opts))
}

// PostmanFormat is the postman ingest.Format: a Postman collection.
type PostmanFormat struct{}

// Name returns "postman".
func (PostmanFormat) Name() string { return "postman" }

// Protocol returns model.REST.
func (PostmanFormat) Protocol() model.Protocol { return model.REST }

// Detect reports whether data is a Postman collection.
func (PostmanFormat) Detect(data []byte) bool { return postman.Detect(data) }

// Parse loads data as a Postman collection and builds its manifest.
func (PostmanFormat) Parse(data []byte, opts ingest.Options) (*model.Manifest, error) {
	return postman.Parse(data, restOptions(opts))
}

// HarFormat is the har ingest.Format: a browser or proxy capture, or the
// shapes document it is scrubbed into (SPEC §3.5 P9).
type HarFormat struct{}

// Name returns "har".
func (HarFormat) Name() string { return "har" }

// Protocol returns model.REST.
func (HarFormat) Protocol() model.Protocol { return model.REST }

// Detect reports whether data is a raw HAR capture or a shapes document.
func (HarFormat) Detect(data []byte) bool { return har.Detect(data) || har.IsShapes(data) }

// Scrub turns a capture into its value-free shapes document, the snapshot
// (ingest.Scrubber).
func (HarFormat) Scrub(data []byte, opts ingest.Options) ([]byte, []string, error) {
	return har.Scrub(data, opts)
}

// Parse builds the manifest from a shapes document: ingest calls it only on
// Scrub's output.
func (HarFormat) Parse(data []byte, opts ingest.Options) (*model.Manifest, error) {
	return har.Build(data, restOptions(opts))
}
