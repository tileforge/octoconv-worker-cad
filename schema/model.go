// Package schema binds the model render contract to the worker binary.
package schema

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
)

//go:embed manifest-cad-render.json
var modelRender []byte

// ModelRenderDigest is built from the shipped file, independent of the
// operator-supplied path. HELLO compares exact bytes, including whitespace.
func ModelRenderDigest() string {
	sum := sha256.Sum256(modelRender)
	return hex.EncodeToString(sum[:])
}
