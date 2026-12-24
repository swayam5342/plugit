package config

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
)

// MaxManifestBytes caps manifest.json (the same cap as the parse child's
// output).
const MaxManifestBytes = 256 << 20

// MaxSnapshotBytes caps source.snapshot: the spec fetch limit, or the
// largest HAR shapes document, whichever is larger, so every snapshot add or
// sync writes reads back. It is re-parsed in the isolate child.
const MaxSnapshotBytes = max(20<<20, core.MaxHARShapesBytes)

const manifestFormat = 1

// ErrCacheMiss means manifest.json is missing, unreadable or out of date.
var ErrCacheMiss = errors.New("manifest cache miss")

// CacheKey is everything a parsed manifest depends on: the spec, the plugit
// build that parsed it, and the parse request. A cache whose key differs in
// any field is stale.
type CacheKey struct {
	SpecSHA256    string `json:"spec_sha256"`
	Parser        string `json:"parser"`
	RequestSHA256 string `json:"request_sha256"`
}

// CacheKey is the manifest cache key for c's spec (sha256 specSHA256)
// parsed by plugit build parser with c.ParseRequest().
func (c *API) CacheKey(specSHA256, parser string) (CacheKey, error) {
	req, err := c.ParseRequest().CacheKey()
	if err != nil {
		return CacheKey{}, fmt.Errorf("hashing the parse request: %w", err)
	}
	return CacheKey{SpecSHA256: specSHA256, Parser: parser, RequestSHA256: req}, nil
}

// ParseRequest is the parse request c implies, the one place a config
// becomes parse input: the forced source.format, the prefix, the unsafe-path
// switch and the endpoint, and for GraphQL the effective selection settings
// (so an absent graphql: section and the explicit defaults match) and every
// toolset's response_fields, which the child compiles into override
// documents.
func (c *API) ParseRequest() core.LoadOptions {
	r := core.LoadOptions{Format: c.Source.Format, Prefix: c.Prefix, AllowUnsafePaths: c.Network.AllowInsecure, Endpoint: c.Endpoint}
	if model.Protocol(c.Protocol) == model.GraphQL {
		g := c.GraphQLSettings()
		r.SelectionDepth, r.MaxFields = g.SelectionDepth, g.MaxFields
		r.ResponseFields = c.GraphQLResponseFields()
	}
	if c.HAR != nil {
		r.HARTemplating, r.HARParams = c.HAR.Templating, c.HAR.Params
	}
	return r
}

// GraphQLResponseFields is what the parse child compiles into a GraphQL
// manifest's override documents: toolset -> tool key -> response_fields,
// for every toolset entry that lists any. REST's [*] list markers are
// stripped (a GraphQL selection follows lists by itself, so items[*].id is
// items.id). It is nil for a non-GraphQL config or when no entry lists any.
func (c *API) GraphQLResponseFields() map[string]map[string][]string {
	if model.Protocol(c.Protocol) != model.GraphQL {
		return nil
	}
	var out map[string]map[string][]string
	for ts, set := range c.Toolsets {
		for key, o := range set.Tools {
			if len(o.ResponseFields) == 0 {
				continue
			}
			paths := make([]string, 0, len(o.ResponseFields))
			for _, p := range o.ResponseFields {
				paths = append(paths, stripListMarkers(p))
			}
			if out == nil {
				out = map[string]map[string][]string{}
			}
			if out[ts] == nil {
				out[ts] = map[string][]string{}
			}
			out[ts][key] = paths
		}
	}
	return out
}

// stripListMarkers drops jsonpick's [*] segment suffixes and the empty
// segments they leave ("[*].id" -> "id", "items[*].id" -> "items.id").
func stripListMarkers(path string) string {
	segs := strings.Split(path, ".")
	out := segs[:0]
	for _, seg := range segs {
		if seg = strings.TrimSuffix(seg, "[*]"); seg != "" {
			out = append(out, seg)
		}
	}
	return strings.Join(out, ".")
}

type manifestFile struct {
	Format   int             `json:"format"`
	Key      CacheKey        `json:"key"`
	Manifest *model.Manifest `json:"manifest"`
}

// Manifest is the path of an API's parsed-manifest cache.
func (p Paths) Manifest(name string) (string, error) {
	return p.apiFile(name, "manifest.json")
}

// WriteManifest writes the manifest cache atomically and owner-only.
func WriteManifest(path string, key CacheKey, m *model.Manifest) error {
	data, err := json.Marshal(manifestFile{Format: manifestFormat, Key: key, Manifest: m})
	if err != nil {
		return fmt.Errorf("encoding manifest cache: %w", err)
	}
	return WriteFileAtomic(path, data)
}

// ReadManifest returns the cached manifest if it was built for key. Every
// failure, including a missing file, wraps ErrCacheMiss.
func ReadManifest(path string, key CacheKey) (*model.Manifest, error) {
	data, err := readCapped(path, MaxManifestBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCacheMiss, err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	var f manifestFile
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrCacheMiss, path, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s: trailing data", ErrCacheMiss, path)
	}
	switch {
	case f.Format != manifestFormat:
		return nil, fmt.Errorf("%w: %s: format %d", ErrCacheMiss, path, f.Format)
	case f.Key != key:
		return nil, fmt.Errorf("%w: %s is out of date", ErrCacheMiss, path)
	case f.Manifest == nil:
		return nil, fmt.Errorf("%w: %s has no manifest", ErrCacheMiss, path)
	}
	return f.Manifest, nil
}

// ReadManifestAuth returns the spec's auth suggestions from an API's
// manifest cache, whatever build or snapshot it was made for, or nil when it
// can't be read or has none (a cache from before plugit-core v0.2.0). They
// only suggest how a credential is sent, and each needs the user's yes.
func ReadManifestAuth(path string) []model.AuthScheme {
	data, err := readCapped(path, MaxManifestBytes)
	if err != nil {
		return nil
	}
	var f struct {
		Manifest struct {
			Auth []model.AuthScheme `json:"auth"`
		} `json:"manifest"`
	}
	if json.Unmarshal(data, &f) != nil {
		return nil
	}
	return f.Manifest.Auth
}

// ReadSnapshot reads spec.snapshot.json and returns it with its sha256.
func ReadSnapshot(path string) (data []byte, sha256Hex string, err error) {
	data, err = readCapped(path, MaxSnapshotBytes)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:]), nil
}
