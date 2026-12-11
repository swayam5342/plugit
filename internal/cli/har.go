package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/model"
	"github.com/swayam5342/plugit/internal/config"
)

// formatHAR is the source.format of a HAR capture (SPEC P9).
const formatHAR = "har"

// harCapMessage is the error for a HAR source over the input cap (N1).
const harCapMessage = `the capture is over 256 MB; export it again without response content (most browsers offer "export HAR without content" or a sanitized export)`

// fetchSource reads a spec or capture with its SPEC P4 cap: 256 MB for a
// HAR source (format har, or a path ending .har), else 20 MiB. A HAR over
// its cap gets advice on exporting a smaller one.
func fetchSource(ctx context.Context, src, format string, allowPrivate bool) ([]byte, string, error) {
	limit := core.MaxSpecBytes(src, format)
	data, sum, err := core.FetchSpec(ctx, src, core.NetworkOptions{AllowPrivate: allowPrivate, MaxSpecBytes: limit})
	if errors.Is(err, core.ErrSpecTooLarge) && limit > core.MaxSpecBytes("", "") {
		return nil, "", errors.New(harCapMessage)
	}
	return data, sum, err
}

// chooseFunc picks the endpoint to scrub a HAR capture for from its survey:
// the origins (with request counts) it can pin, and the list as shown.
type chooseFunc func(origins []core.HAROrigin, list string) (string, error)

// parseSource parses data with req. A HAR capture parsed with no endpoint
// is a survey, never saved: choose picks the endpoint from its origins, and
// the capture is parsed again, scrubbed for that endpoint. A HAR result with
// no tools is an error (no request matched the endpoint). It returns the
// result and the request that made it.
func parseSource(ctx context.Context, parse parseFunc, data []byte, req core.LoadOptions, choose chooseFunc) (core.LoadResult, core.LoadOptions, error) {
	res, err := parse(ctx, data, req)
	if err != nil {
		return res, req, harLoadError(err)
	}
	if res.Manifest.Format != formatHAR {
		return res, req, nil
	}
	if req.Endpoint == "" {
		sh, err := core.ReadHARShapes(res.Snapshot)
		if err != nil {
			return res, req, fmt.Errorf("reading the capture's survey: %w", err)
		}
		var origins []core.HAROrigin
		other := 0
		for _, o := range sh.Survey {
			if o.Origin == "" {
				other += o.Requests
			} else {
				origins = append(origins, o)
			}
		}
		if len(origins) == 0 {
			return res, req, errors.New("the capture has no API requests to make tools from (only static files, pages or skipped requests)")
		}
		if req.Endpoint, err = choose(origins, surveyList(origins, other)); err != nil {
			return res, req, err
		}
		if res, err = parse(ctx, data, req); err != nil {
			return res, req, harLoadError(err)
		}
	}
	if len(res.Manifest.Tools) == 0 {
		return res, req, fmt.Errorf("no requests in the capture matched the endpoint %s: try one of the surveyed origins (leave out --endpoint to list them)",
			core.CleanText(safeLocation(req.Endpoint), 120))
	}
	return res, req, nil
}

// harLoadError explains a bad endpoint for a capture; other errors pass.
func harLoadError(err error) error {
	if errors.Is(err, core.ErrHAREndpoint) {
		return fmt.Errorf("the endpoint must be http(s)://host[:port][/base/path] with no query, fragment or userinfo: %w", err)
	}
	return err
}

// surveyList shows a survey's origins, one per line with its request count,
// and the requests to other origins (not selectable).
func surveyList(origins []core.HAROrigin, other int) string {
	var b strings.Builder
	for _, o := range origins {
		fmt.Fprintf(&b, "  %s  (%s)\n", core.CleanText(o.Origin, 120), plural(o.Requests, "request"))
	}
	if other > 0 {
		fmt.Fprintf(&b, "  (%s to other origins)\n", plural(other, "request"))
	}
	return b.String()
}

// errChooseEndpoint asks for --endpoint, listing the survey.
func errChooseEndpoint(list string) error {
	return fmt.Errorf("the capture has requests to these origins; pass --endpoint with the API's origin and base path:\n%s", strings.TrimSuffix(list, "\n"))
}

// checkSnapshot refuses to save a HAR snapshot that isn't a shapes document
// scrubbed for one endpoint: a survey, or (if the scrubbed snapshot were ever
// lost, so SnapshotFor fell back to the input) the raw capture with every
// token and cookie in it (T20). Other formats pass.
func checkSnapshot(cfg *config.API, m *model.Manifest, snapshot []byte) error {
	if cfg.Source.Format != formatHAR && m.Format != formatHAR {
		return nil
	}
	if sh, err := core.ReadHARShapes(snapshot); err != nil || sh.Endpoint == "" || len(sh.Survey) > 0 {
		return errors.New("refusing to save a HAR snapshot that isn't a value-free shapes document for one endpoint; nothing saved")
	}
	return nil
}

// harStaleError is a HAR snapshot that no longer matches plugit.yaml.
type harStaleError struct {
	name string
	err  error
}

func (e harStaleError) Error() string {
	return fmt.Sprintf("%s: the saved capture doesn't match plugit.yaml (endpoint or templating changed); re-run plugit sync %s", e.name, e.name)
}

func (e harStaleError) Unwrap() error { return e.err }

// harStale reports whether err says a HAR snapshot needs the capture
// re-read (plugit sync).
func harStale(err error) bool {
	return errors.Is(err, core.ErrHAREndpointMismatch) || errors.Is(err, core.ErrHARRetemplateNeedsCapture)
}

// askHAREndpoint is add's choice from a survey: the endpoint typed at the
// prompt (an origin, plus the API's base path), or with --yes the only
// origin. Without a terminal it asks for --endpoint.
func askHAREndpoint(yes bool, ask func(string) (string, error), stderr io.Writer, origins []core.HAROrigin, list string) (string, error) {
	if ask == nil {
		if yes && len(origins) == 1 {
			return origins[0].Origin, nil
		}
		return "", errChooseEndpoint(list)
	}
	if _, err := fmt.Fprintf(stderr, "The capture has requests to:\n%s", list); err != nil {
		return "", err
	}
	answer, err := ask("API endpoint to pin (an origin above, plus the API's base path if it has one, e.g. https://api.example.test/v1): ")
	if err != nil {
		return "", err
	}
	u, err := validateBaseURL(strings.TrimSpace(answer), "endpoint")
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// chooseRunEndpoint is run's choice from a survey: the only origin, or
// --endpoint.
func chooseRunEndpoint(origins []core.HAROrigin, list string) (string, error) {
	if len(origins) != 1 {
		return "", errChooseEndpoint(list)
	}
	return origins[0].Origin, nil
}
