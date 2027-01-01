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

// Accept the exact previous v3 contract during a rolling upgrade. Only the
// bundled digest advertises progressive previews.
func SupportedModelRenderDigest(digest string) bool {
	const previous = "3125c41983fa05b9c5e8bd7f17ea4c63768e925b0aa5b055d34a70941cbb32bf"
	return digest == ModelRenderDigest() || digest == previous
}

//go:embed manifest-cad-fingerprint.json
var fingerprint []byte

// FingerprintDigest pins the single allowed STEP-to-JSON profile to this build.
func FingerprintDigest() string {
	sum := sha256.Sum256(fingerprint)
	return hex.EncodeToString(sum[:])
}
