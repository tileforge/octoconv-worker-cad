package convert

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type failedPreviewSink struct{ t *testing.T }

func (s failedPreviewSink) Stage(StageUpdate) {}
func (s failedPreviewSink) PublishPreview(context.Context, []byte) {
	s.t.Fatal("timed-out draft was published")
}

func TestDraftTimeoutPreservesIGESRecovery(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// A single YZ triangle makes the recovery camera choose the left view.
	var mesh bytes.Buffer
	if err := binary.Write(&mesh, binary.LittleEndian, []float32{0, 0, 0, 0, 8, 0, 0, 0, 10}); err != nil {
		t.Fatal(err)
	}
	write("mesh", mesh.Bytes())
	write("cad-guard", []byte(`#!/bin/sh
echo 'CADVERDICT {"stage":"guard","verdict":"ok"}'
`))
	write("cad-mesh", []byte(`#!/bin/sh
/bin/cat "${0%/*}/mesh" >&3
echo '{"format":"iges","declared_unit":"mm","declared_unit_raw":"","applied_factor":1,"bbox":{"min":[0,0,0],"max":[0,8,10]},"solids":0,"closed_solids":0,"volume":null,"area":null,"null_reason":"no_solids","triangles":1}' > "$6"
echo 'CADVERDICT {"stage":"mesh","verdict":"ok","triangles":1}'
`))
	for name, margin := range map[string]int{"iso": 240, "left": 64} {
		img := image.NewRGBA(image.Rect(0, 0, 512, 512))
		draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
		draw.Draw(img, img.Bounds().Inset(margin), image.Black, image.Point{}, draw.Src)
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		write(name+".png", buf.Bytes())
	}
	// The optional 256 px draw exhausts its own render timeout. The 512 px
	// isometric frame has too little coverage, so only an axial retry can pass.
	write("cad-render", []byte(`#!/bin/sh
if [ "$4" = 256 ]; then
    echo started > "${0%/*}/draft-started"
    exec /bin/sleep 10
fi
for output do :; done
/bin/cat "${0%/*}/$2.png" > "$output"
echo 'CADVERDICT {"stage":"render","verdict":"ok","view":"'"$2"'","size":512,"background":"opaque"}'
`))
	in := write("model.iges", []byte("iges"))
	out := filepath.Join(dir, "out.png")
	c := CADRenderConverter{CADConverter: CADConverter{RenderTimeout: time.Second}}
	opts := map[string]any{"progressive": true, "dimensions": false, "size": 512}
	err := c.ConvertWithStages(t.Context(), in, out, opts, failedPreviewSink{t})
	if _, statErr := os.Stat(filepath.Join(dir, "draft-started")); statErr != nil {
		t.Fatalf("draft did not run: %v, %v", statErr, err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(CADMeasurementsPath(out)); err != nil {
		t.Fatal(err)
	}
}
