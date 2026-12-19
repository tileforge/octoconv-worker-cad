package convert

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strings"
)

type stepKey struct {
	scope        string
	digest       [sha256.Size]byte
	quality      string
	sourceColors bool
	fallback     bool
	bodies       string
}

// Published entries are immutable. A hit copies into a fresh job buffer.
// The renderer never receives a handle to the cache itself.
type stepGeometry struct {
	key            stepKey
	triangles      int
	mesh, metadata []byte
	retry          bool
}

// A fallback hit must repeat the per-body verification against the OCCT
// reference before writing its draft. Keep both sets of measurements.
type cachedStepRetry struct {
	Reference *cadStepReference
	Bodies    []cadStepBody
}

type stepReuse struct {
	cache *STEPPreviewCache
	key   stepKey
	hit   *stepGeometry
}

// WithSTEPPreviewCache takes a scope from the authenticated assignment,
// never from the public render options. Unknown scopes disable reuse.
func (c CADRenderConverter) WithSTEPPreviewCache(cache *STEPPreviewCache, scope string) CADRenderConverter {
	c.reuse = nil
	if cache == nil || len(scope) != 2*sha256.Size || strings.ToLower(scope) != scope {
		return c
	}
	if _, err := hex.DecodeString(scope); err == nil {
		c.reuse = &stepReuse{cache: cache, key: stepKey{scope: scope}}
	}
	return c
}

func (r *stepReuse) lookup(format, input string, opts CADOpts, fallback bool) *stepReuse {
	if r == nil || format != "step" {
		return nil
	}
	f, info, err := OpenJobFile(input)
	if err != nil {
		return nil
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, CADMaxSTEPBytes+1))
	if err != nil || n != info.Size() || n <= 0 || n > CADMaxSTEPBytes {
		return nil
	}
	// The style plane encodes the position in the ordered override list.
	// Actual materials and colors are applied later in the renderer.
	bodies := make([]int, len(opts.BodySurfaces))
	for i, s := range opts.BodySurfaces {
		bodies[i] = s.Body
	}
	raw, err := json.Marshal(bodies)
	if err != nil {
		return nil
	}
	key := stepKey{scope: r.key.scope, quality: opts.Quality, sourceColors: opts.usesSourceColors(), fallback: fallback, bodies: string(raw)}
	copy(key.digest[:], h.Sum(nil))
	return &stepReuse{cache: r.cache, key: key, hit: r.cache.get(key)}
}

func (g *stepGeometry) restore(ctx context.Context, mesh *os.File, path string) (cadVerdict, error) {
	if err := ctx.Err(); err != nil {
		return cadVerdict{}, err
	}
	if _, err := mesh.WriteAt(g.mesh, 0); err != nil {
		return cadVerdict{}, err
	}
	v := cadVerdict{Stage: cadStageMesh, Verdict: "ok", Triangles: g.triangles}
	if g.retry {
		var retry cachedStepRetry
		if err := json.Unmarshal(g.metadata, &retry); err != nil || !retry.Reference.complete() {
			return cadVerdict{}, ErrCADUnreadable
		}
		v.retryReference, v.StepBodies = retry.Reference, retry.Bodies
	} else if err := writeNewFile(path, g.metadata, 0600); err != nil {
		return cadVerdict{}, err
	}
	return v, nil
}

func (r *stepReuse) save(ctx context.Context, mesh *os.File, draft cadMeasureDraft, verdict cadVerdict) {
	if r == nil || r.hit != nil || ctx.Err() != nil || draft.Format != "step" || draft.Triangles < 1 {
		return
	}
	maxBytes := r.cache.limits().bytes
	info, err := mesh.Stat()
	if err != nil || info.Size() <= 0 || info.Size() > maxBytes {
		return
	}
	// Re-encode the validated draft instead of reopening a sandbox file.
	var metadata any = draft
	if verdict.retryReference != nil {
		metadata = cachedStepRetry{Reference: verdict.retryReference, Bodies: verdict.StepBodies}
	}
	body, err := json.Marshal(metadata)
	if err != nil || len(body) > cadMeasureDraftMaxBytes || info.Size() > maxBytes-int64(len(body)) {
		return
	}
	data := make([]byte, info.Size())
	if _, err = mesh.ReadAt(data, 0); err != nil || ctx.Err() != nil {
		return
	}
	entry := &stepGeometry{key: r.key, mesh: data, metadata: body, triangles: draft.Triangles, retry: verdict.retryReference != nil}
	r.cache.store(entry)
}
