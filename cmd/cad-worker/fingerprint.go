package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/tileforge/octoconv-worker-cad/internal/convert"
)

const (
	fingerprintOperation  = "fingerprint"
	fingerprintCapability = "octoconv.fingerprint.cad"
)

func (c *protocolClient) fingerprint(ctx context.Context, src []byte, limit int64) ([][]byte, error) {
	if c.diff == nil {
		return nil, errors.New("CAD model stack required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(src) > convert.CADMaxSTEPBytes {
		return nil, convert.ErrCADInputTooLarge
	}
	dir, err := os.MkdirTemp("", "octoconv-fingerprint-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "source.step"), src, 0o600); err != nil {
		return nil, err
	}
	if err := c.diff.FingerprintSTEP(ctx, dir); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = maxFingerprintOutput
	}
	raw, err := readLimitedJobFile(filepath.Join(dir, "fingerprint.json"), min(maxFingerprintOutput, limit))
	if err != nil {
		return nil, err
	}
	if _, err := parseFingerprint(raw); err != nil {
		return nil, err
	}
	return [][]byte{raw}, ctx.Err()
}
