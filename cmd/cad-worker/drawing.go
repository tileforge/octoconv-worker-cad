package main

import (
	jsonv2 "encoding/json/v2"
	"errors"
)

const (
	drawingOperation  = "drawing"
	drawingCapability = "octoconv.drawing.cad"
)

func (a assignmentJSON) drawingOutputs() ([]fileLinkJSON, bool) {
	if a.CapabilityID != drawingCapability || a.CapabilityVersion != 1 || !oneLink(a.Inputs, "source") || len(a.Outputs) != 2 {
		return nil, false
	}
	switch a.Inputs[0].Format {
	case "step", "iges", "stl":
	default:
		return nil, false
	}
	primary, report := a.Outputs[0], a.Outputs[1]
	if primary.Role != "primary" || primary.Ordinal != 0 || (primary.Format != "pdf" && primary.Format != "svg") || primary.Href == "" ||
		report.Role != "report" || report.Ordinal != 1 || report.Format != "json" || report.Href == "" {
		return nil, false
	}
	return a.Outputs, true
}

func drawingOptions(source string, raw []byte) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var opts map[string]any
	invalid := errors.New("invalid drawing options")
	if jsonv2.Unmarshal(raw, &opts) != nil || opts == nil {
		return nil, invalid
	}
	for key, val := range opts {
		switch key {
		case "sheet":
			if val != "a3" && val != "a4" {
				return nil, invalid
			}
		case "projection":
			if val != "first_angle" && val != "third_angle" {
				return nil, invalid
			}
		case "hidden_lines":
			if _, ok := val.(bool); !ok {
				return nil, invalid
			}
		case "assume_unit":
			if source != "stl" {
				return nil, invalid
			}
			switch val {
			case "mm", "cm", "m", "inch", "foot", "micrometre":
			default:
				return nil, invalid
			}
		default:
			return nil, invalid
		}
	}
	return opts, nil
}
