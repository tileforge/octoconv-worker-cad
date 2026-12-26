package convert

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
)

const (
	CADMinRenderSize     = 256
	CADMaxRenderSize     = 2048
	CADDefaultRenderSize = 1280
	CADMaxLayoutName     = 255
	// Seven bits per triangle identify an override. Zero means the base surface.
	CADMaxBodySurfaces = 127

	CADViewIso           = "iso"
	CADViewAuto          = "auto"
	CADColorSource       = "source"
	CADFinishBrushed     = "brushed"
	CADFinishSandblasted = "sandblasted"
	CADQualityStd        = "standard"
	CADBackgroundOpq     = "opaque"
	CADBackgroundTr      = "transparent"
)

var (
	cadViews = map[string]bool{
		CADViewAuto: true, CADViewIso: true, "front": true, "back": true, "left": true, "right": true, "top": true, "bottom": true,
	}
	cadQualities   = map[string]bool{"draft": true, "standard": true, "fine": true}
	cadBackgrounds = map[string]bool{"opaque": true, "transparent": true}
	cadUnits       = map[string]bool{"mm": true, "cm": true, "m": true, "inch": true, "foot": true, "micrometre": true}
	cadRenderModes = map[string]bool{"technical": true, "realistic": true}
	cadMaterials   = map[string]bool{"steel": true, "copper": true, "aluminum": true}
	cadColors      = map[string]bool{"natural": true, "blue": true, "black": true, CADColorSource: true}
	cadFinishes    = map[string]bool{"bare": true, "polished": true, "anodized": true, "matte_powder_coat": true, CADFinishBrushed: true, CADFinishSandblasted: true}
)

type CADBodySurface struct {
	Body     int    `json:"body"`
	Material string `json:"material,omitempty"`
	Color    string `json:"color,omitempty"`
	Finish   string `json:"finish,omitempty"`
}

type CADOpts struct {
	BodySurfaces []CADBodySurface `json:"body_surfaces,omitempty"`
	View         string           `json:"view,omitempty"`
	Size         *int             `json:"size,omitempty"`
	Quality      string           `json:"quality,omitempty"`
	Background   string           `json:"background,omitempty"`
	AssumeUnit   string           `json:"assume_unit,omitempty"`
	Progressive  bool             `json:"progressive,omitempty"`
	Dimensions   *bool            `json:"dimensions,omitempty"`
	RenderMode   string           `json:"render_mode,omitempty"`
	Material     string           `json:"material,omitempty"`
	Color        string           `json:"color,omitempty"`
	Finish       string           `json:"finish,omitempty"`
	Layout       string           `json:"layout,omitempty"`
}

func ParseCADOpts(raw []byte) (CADOpts, error) {
	if err := checkStrictObject(raw); err != nil {
		return CADOpts{}, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return CADOpts{}, fmt.Errorf("parse opts: %w", err)
	}
	var o CADOpts
	for key, value := range fields {
		switch key {
		case "body_surfaces":
			surfaces, err := parseBodySurfaces(value)
			if err != nil {
				return CADOpts{}, err
			}
			o.BodySurfaces = surfaces
		case "view":
			s, err := cadClosedString(key, value, cadViews)
			if err != nil {
				return CADOpts{}, err
			}
			o.View = s
		case "quality":
			s, err := cadClosedString(key, value, cadQualities)
			if err != nil {
				return CADOpts{}, err
			}
			o.Quality = s
		case "background":
			s, err := cadClosedString(key, value, cadBackgrounds)
			if err != nil {
				return CADOpts{}, err
			}
			o.Background = s
		case "assume_unit":
			s, err := cadClosedString(key, value, cadUnits)
			if err != nil {
				return CADOpts{}, err
			}
			o.AssumeUnit = s
		case "render_mode":
			s, err := cadClosedString(key, value, cadRenderModes)
			if err != nil {
				return CADOpts{}, err
			}
			o.RenderMode = s
		case "material":
			s, err := cadClosedString(key, value, cadMaterials)
			if err != nil {
				return CADOpts{}, err
			}
			o.Material = s
		case "color":
			s, err := cadClosedString(key, value, cadColors)
			if err != nil {
				return CADOpts{}, err
			}
			o.Color = s
		case "finish":
			s, err := cadClosedString(key, value, cadFinishes)
			if err != nil {
				return CADOpts{}, err
			}
			o.Finish = s
		case "size":
			n, err := cadSize(value)
			if err != nil {
				return CADOpts{}, err
			}
			o.Size = &n
		case "progressive":
			if string(value) != "true" && string(value) != "false" {
				return CADOpts{}, fmt.Errorf("parse opts: progressive must be a boolean")
			}
			o.Progressive = string(value) == "true"
		case "dimensions":
			var enabled bool
			if string(value) != "true" && string(value) != "false" {
				return CADOpts{}, fmt.Errorf("parse opts: dimensions must be a boolean")
			}
			if err := json.Unmarshal(value, &enabled); err != nil {
				return CADOpts{}, fmt.Errorf("parse opts: dimensions: %w", err)
			}
			o.Dimensions = &enabled
		case "layout":
			s, err := cadLayout(value)
			if err != nil {
				return CADOpts{}, err
			}
			o.Layout = s
		default:
			return CADOpts{}, fmt.Errorf("parse opts: unknown option %q", key)
		}
	}
	return o, nil
}

func parseBodySurfaces(raw json.RawMessage) ([]CADBodySurface, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || len(items) < 1 || len(items) > CADMaxBodySurfaces {
		return nil, fmt.Errorf("parse opts: body_surfaces must contain 1 to %d entries", CADMaxBodySurfaces)
	}
	out := make([]CADBodySurface, len(items))
	seen := make(map[int]bool, len(items))
	for i, item := range items {
		if err := checkStrictObject(item); err != nil {
			return nil, fmt.Errorf("body_surfaces[%d]: %w", i, err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(item, &fields); err != nil {
			return nil, fmt.Errorf("body_surfaces[%d]: %w", i, err)
		}
		body, err := strconv.ParseUint(string(fields["body"]), 10, 31)
		if err != nil || seen[int(body)] || len(fields) < 2 {
			return nil, fmt.Errorf("body_surfaces[%d] needs a unique nonnegative body index and a surface option", i)
		}
		seen[int(body)] = true
		out[i].Body = int(body)
		delete(fields, "body")
		for key, value := range fields {
			switch key {
			case "material":
				out[i].Material, err = cadClosedString(key, value, cadMaterials)
			case "color":
				out[i].Color, err = cadClosedString(key, value, cadColors)
			case "finish":
				out[i].Finish, err = cadClosedString(key, value, cadFinishes)
			default:
				return nil, fmt.Errorf("body_surfaces[%d]: unknown option %q", i, key)
			}
			if err != nil {
				return nil, fmt.Errorf("body_surfaces[%d]: %w", i, err)
			}
		}
	}
	return out, nil
}

func (o CADOpts) usesSourceColors() bool {
	if o.Color == CADColorSource {
		return true
	}
	for _, s := range o.BodySurfaces {
		if s.Color == CADColorSource {
			return true
		}
	}
	return false
}

func cadClosedString(key string, raw json.RawMessage, allowed map[string]bool) (string, error) {
	var s string
	if len(raw) == 0 || raw[0] != '"' {
		return "", fmt.Errorf("parse opts: %s must be a string", key)
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("parse opts: %s: %w", key, err)
	}
	if !allowed[s] {
		return "", fmt.Errorf("unsupported %s %q", key, s)
	}
	return s, nil
}

func cadSize(raw json.RawMessage) (int, error) {
	text := string(bytes.TrimSpace(raw))
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("parse opts: size must be an integer")
	}
	if n < CADMinRenderSize || n > CADMaxRenderSize {
		return 0, fmt.Errorf("size %d is outside %d..%d", n, CADMinRenderSize, CADMaxRenderSize)
	}
	return n, nil
}

func cadLayout(raw json.RawMessage) (string, error) {
	var s string
	if len(raw) == 0 || raw[0] != '"' {
		return "", fmt.Errorf("parse opts: layout must be a string")
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("parse opts: layout: %w", err)
	}
	if s == "" || len([]rune(s)) > CADMaxLayoutName {
		return "", fmt.Errorf("layout must be 1 to %d characters", CADMaxLayoutName)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("layout must not contain control characters")
		}
	}
	return s, nil
}

func CADOptsFromMap(m map[string]any) (CADOpts, error) {
	if len(m) == 0 {
		return CADOpts{}, nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return CADOpts{}, fmt.Errorf("marshal opts: %w", err)
	}
	return ParseCADOpts(raw)
}

func (o CADOpts) hasSurface() bool {
	return o.Material != "" || o.Color != "" || o.Finish != "" || len(o.BodySurfaces) > 0
}

func (o CADOpts) Resolved() CADOpts {
	if o.View == "" {
		o.View = CADViewIso
	}
	if o.Size == nil {
		n := CADDefaultRenderSize
		o.Size = &n
	}
	if o.Quality == "" {
		o.Quality = CADQualityStd
	}
	if o.Background == "" {
		o.Background = CADBackgroundOpq
	}
	// Resolve legacy surface requests before applying the surface defaults.
	if o.RenderMode == "" {
		o.RenderMode = "technical"
		if o.hasSurface() {
			o.RenderMode = "realistic"
		}
	}
	if o.Material == "" {
		o.Material = "steel"
	}
	if o.Color == "" {
		o.Color = "natural"
	}
	if o.Finish == "" {
		o.Finish = "bare"
	}
	if o.Dimensions == nil {
		enabled := true
		o.Dimensions = &enabled
	}
	return o
}

func (o CADOpts) isZero() bool {
	return reflect.ValueOf(o).IsZero()
}

func ValidateCADApplicability(engine, operation, source, target string, o CADOpts) error {
	if o.isZero() {
		return nil
	}
	if engine != EngineCAD {
		return fmt.Errorf("cad options are only valid for cad-engine conversions")
	}
	format := NormalizeFormat(source)
	if o.Progressive && (operation != OperationRender || NormalizeFormat(target) != "png" ||
		(format != "step" && format != "iges" && format != "stl")) {
		return fmt.Errorf("progressive requires a 3D CAD render")
	}
	if len(o.BodySurfaces) > 0 && (operation != OperationRender || (format != "step" && format != "iges") || NormalizeFormat(target) != "png") {
		return fmt.Errorf("body_surfaces requires a STEP or IGES preview")
	}
	if o.RenderMode != "" || o.hasSurface() {
		if operation != OperationRender || (format != "step" && format != "iges" && format != "stl") || NormalizeFormat(target) != "png" {
			return fmt.Errorf("render_mode, material, color and finish apply only to 3D CAD renders")
		}
	}
	if o.usesSourceColors() && format != "step" {
		return fmt.Errorf("source colors apply only to a STEP preview")
	}
	if format == "dxf" || format == "dwg" {
		switch {
		case operation == OperationConvert:
			other := o
			other.Layout = ""
			if !other.isZero() {
				return fmt.Errorf("only layout applies to a %s conversion", format)
			}
			return nil
		case operation == OperationRender && o.View != "":
			return fmt.Errorf("view does not apply to a %s source", format)
		case operation == OperationRender && o.Quality != "":
			return fmt.Errorf("quality does not apply to a %s source", format)
		case operation == OperationRender && o.Dimensions != nil:
			return fmt.Errorf("dimensions does not apply to a %s source", format)
		}
	} else if o.Layout != "" {
		return fmt.Errorf("layout does not apply to a %s source", format)
	}
	switch operation {
	case OperationConvert:
		if NormalizeFormat(source) == "stl" && o.Quality != "" {
			return fmt.Errorf("quality does not apply to an stl source")
		}
		other := o
		other.Quality = ""
		if !other.isZero() {
			return fmt.Errorf("only quality applies to a cad conversion")
		}
	case OperationRender:
		if o.Quality != "" && NormalizeFormat(source) == "stl" {
			return fmt.Errorf("quality does not apply to an stl source")
		}
	default:
		return fmt.Errorf("cad options do not apply to operation %q", operation)
	}
	return nil
}
