package main

import (
	jsonv2 "encoding/json/v2"
	"errors"
)

const maxFingerprintOutput = 64 << 10

// Fingerprint contains only schema v1 physical measurements from closed STEP solids.
type Fingerprint struct {
	SchemaVersion int               `json:"schema_version"`
	VolumeMM3     float64           `json:"volume_mm3"`
	AreaMM2       float64           `json:"area_mm2"`
	Solids        int               `json:"solids"`
	MomentsMM2    [3]float64        `json:"moments_mm2"`
	Holes         []fingerprintHole `json:"holes"`
}

type fingerprintHole struct {
	DiameterMM float64  `json:"diameter_mm"`
	DepthMM    float64  `json:"depth_mm"`
	OffsetMM   *float64 `json:"offset_mm"` // Zero is valid, missing and null are not.
}

// parseFingerprint checks exact field names, numbers and array lengths before publication.
func parseFingerprint(raw []byte) (*Fingerprint, error) {
	var f Fingerprint
	invalid := errors.New("invalid CAD fingerprint")
	if len(raw) > maxFingerprintOutput || jsonv2.Unmarshal(raw, &f, jsonv2.RejectUnknownMembers(true)) != nil ||
		f.SchemaVersion != 1 || f.Solids < 1 || f.Solids > 10000 || f.VolumeMM3 <= 0 || f.VolumeMM3 > 1e30 ||
		f.AreaMM2 <= 0 || f.AreaMM2 > 1e20 || f.Holes == nil || len(f.Holes) > 256 {
		return nil, invalid
	}
	previous := 0.0
	for _, moment := range f.MomentsMM2 {
		if moment <= 0 || moment < previous || moment > 1e20 {
			return nil, invalid
		}
		previous = moment
	}
	for _, hole := range f.Holes {
		if hole.DiameterMM <= 0 || hole.DiameterMM > 1e10 || hole.DepthMM <= 0 || hole.DepthMM > 1e10 ||
			hole.OffsetMM == nil || *hole.OffsetMM < 0 || *hole.OffsetMM > 1e10 {
			return nil, invalid
		}
	}
	return &f, nil
}
