package main

import (
	"context"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tileforge/octoconv-worker-cad/internal/convert"
	"github.com/tileforge/octoconv-worker-cad/schema"
)

func TestProtocolDialReadsCadVariables(t *testing.T) {
	dir := t.TempDir()
	cert := filepath.Join(dir, "cert.pem")
	key := filepath.Join(dir, "key.pem")
	ca := filepath.Join(dir, "ca.pem")
	manifest := filepath.Join(dir, "manifest.json")
	for _, path := range []string{cert, key, ca, manifest} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	id := uuid.New()
	t.Setenv("CAD_PROTOCOL_CORE_URL", "https://core.example")
	t.Setenv("CAD_PROTOCOL_CLIENT_CERT", cert)
	t.Setenv("CAD_PROTOCOL_CLIENT_KEY", key)
	t.Setenv("CAD_PROTOCOL_CLIENT_CA", ca)
	t.Setenv("CAD_PROTOCOL_WORKER_ID", id.String())
	t.Setenv("CAD_PROTOCOL_MANIFEST_PATH", manifest)
	t.Setenv("CAD_WORKER_CONCURRENCY", "2")
	dial, err := loadProtocolDial()
	if err != nil {
		t.Fatal(err)
	}
	if !dial.ready || dial.workerID != id || dial.freeSlots != 2 || dial.core.Host != "core.example" {
		t.Fatalf("dial %+v", dial)
	}
}

func TestProtocolDialRejectsPartialEnvironment(t *testing.T) {
	t.Setenv("CAD_PROTOCOL_CORE_URL", "https://core.example")
	if _, err := loadProtocolDial(); err == nil {
		t.Fatal("partial dial")
	}
}

func TestRefuseLegacyStores(t *testing.T) {
	if err := refuseLegacyStores(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", "postgres://db.example/octo")
	if err := refuseLegacyStores(); err == nil {
		t.Fatal("database url")
	}
	t.Setenv("DATABASE_URL", "")
	t.Setenv("REDIS_ADDR", "redis.example:6379")
	if err := refuseLegacyStores(); err == nil {
		t.Fatal("redis")
	}
}

func TestManifestOperation(t *testing.T) {
	convertManifest, err := os.ReadFile(filepath.Join("..", "..", "schema", "manifest-cad-convert.json"))
	if err != nil {
		t.Fatal(err)
	}
	renderManifest, err := os.ReadFile(filepath.Join("..", "..", "schema", "manifest-cad-render.json"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := manifestOperation(convertManifest)
	if err != nil || got != convert.OperationConvert {
		t.Fatalf("convert operation %q %v", got, err)
	}
	got, err = manifestOperation(renderManifest)
	if err != nil || got != convert.OperationRender {
		t.Fatalf("render operation %q %v", got, err)
	}
	drawConvert, err := os.ReadFile(filepath.Join("..", "..", "schema", "manifest-caddraw-convert.json"))
	if err != nil {
		t.Fatal(err)
	}
	drawRender, err := os.ReadFile(filepath.Join("..", "..", "schema", "manifest-caddraw-render.json"))
	if err != nil {
		t.Fatal(err)
	}
	got, err = manifestOperation(drawConvert)
	if err != nil || got != convert.OperationConvert {
		t.Fatalf("drawing convert operation %q %v", got, err)
	}
	got, err = manifestOperation(drawRender)
	if err != nil || got != convert.OperationRender {
		t.Fatalf("drawing render operation %q %v", got, err)
	}
}

func TestManifestPairsStayDisjoint(t *testing.T) {
	type pair struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	type document struct {
		Capabilities []struct {
			ID     string `json:"id"`
			Legacy struct {
				Operation string `json:"operation"`
				Engine    string `json:"engine"`
			} `json:"legacy"`
			Formats []pair `json:"formats"`
		} `json:"capabilities"`
	}
	type expect struct {
		id        string
		operation string
		pairs     []pair
	}
	type claim struct{ op, from, to string }
	want := map[string]expect{
		"manifest-cad-convert.json": {
			id:        "octoconv.convert.cad",
			operation: "convert",
			pairs:     []pair{{From: "step", To: "stl"}, {From: "iges", To: "stl"}, {From: "step", To: "glb"}, {From: "iges", To: "glb"}, {From: "stl", To: "glb"}},
		},
		"manifest-cad-render.json": {
			id:        "octoconv.render.cad",
			operation: "render",
			pairs: []pair{
				{From: "step", To: "png"},
				{From: "iges", To: "png"},
				{From: "stl", To: "png"},
			},
		},
		"manifest-caddraw-convert.json": {
			id:        "octoconv.convert.caddraw",
			operation: "convert",
			pairs: []pair{
				{From: "dxf", To: "svg"}, {From: "dxf", To: "pdf"},
				{From: "dwg", To: "svg"}, {From: "dwg", To: "pdf"}, {From: "dwg", To: "png"},
			},
		},
		"manifest-caddraw-render.json": {
			id:        "octoconv.render.caddraw",
			operation: "render",
			pairs:     []pair{{From: "dxf", To: "png"}, {From: "dwg", To: "png"}},
		},
	}
	seen := map[claim]string{}
	for name, spec := range want {
		raw, err := os.ReadFile(filepath.Join("..", "..", "schema", name))
		if err != nil {
			t.Fatal(err)
		}
		var parsed document
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatal(err)
		}
		if len(parsed.Capabilities) != 1 {
			t.Fatalf("%s capabilities = %d", name, len(parsed.Capabilities))
		}
		gotCap := parsed.Capabilities[0]
		if gotCap.ID != spec.id || gotCap.Legacy.Engine != "cad" || gotCap.Legacy.Operation != spec.operation {
			t.Fatalf("%s id %s operation %s engine %s", name, gotCap.ID, gotCap.Legacy.Operation, gotCap.Legacy.Engine)
		}
		if len(gotCap.Formats) != len(spec.pairs) {
			t.Fatalf("%s formats = %d", name, len(gotCap.Formats))
		}
		got := map[pair]struct{}{}
		for _, format := range gotCap.Formats {
			got[format] = struct{}{}
			key := claim{spec.operation, format.From, format.To}
			if prev, ok := seen[key]; ok {
				t.Fatalf("%s %s to %s in %s and %s", key.op, format.From, format.To, prev, name)
			}
			seen[key] = name
		}
		for _, format := range spec.pairs {
			if _, ok := got[format]; !ok {
				t.Fatalf("%s missing %s to %s", name, format.From, format.To)
			}
		}
	}
	if len(seen) != 15 {
		t.Fatalf("pairs = %d", len(seen))
	}
}

func TestCadEngineCode(t *testing.T) {
	if cadEngineCode(convert.ErrCADMeshTimeout) != "cad_mesh_timeout" {
		t.Fatal("mesh timeout")
	}
	if cadEngineCode(convert.ErrCADUnreadable) != "cad_unreadable" {
		t.Fatal("unreadable")
	}
	if cadEngineCode(convert.ErrCADDWGTimeout) != "cad_too_complex" {
		t.Fatal("dwg timeout")
	}
	if cadEngineCode(convert.ErrEngineSandboxUnavailable) != "timeout" {
		t.Fatal("sandbox")
	}
	if cadEngineCode(convert.ErrCADUnknownLayout) != "engine_error" {
		t.Fatal("unknown layout")
	}
}

func TestWorkerSourcesDoNotImportStores(t *testing.T) {
	forbidden := []string{
		"database/sql",
		"github.com/jackc/pgx",
		"github.com/redis/go-redis",
		"github.com/hibiken/asynq",
		"github.com/minio/minio-go",
	}
	set := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		file, err := parser.ParseFile(set, entry.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range file.Imports {
			path := strings.Trim(spec.Path.Value, `"`)
			for _, bad := range forbidden {
				if path == bad || strings.HasPrefix(path, bad+"/") {
					t.Fatalf("%s imports %s", entry.Name(), path)
				}
			}
		}
	}
}

func TestAssignmentOutputs(t *testing.T) {
	primary := fileLinkJSON{Role: "primary", Href: "https://files/primary", Format: "png"}
	measure := fileLinkJSON{Role: "measurements", Href: "https://files/measure", Format: "json"}
	got, extra, ok := assignmentOutputs([]fileLinkJSON{primary})
	if !ok || extra != nil || got.Href != primary.Href {
		t.Fatalf("primary only: %+v extra=%v ok=%v", got, extra, ok)
	}
	_, extra, ok = assignmentOutputs([]fileLinkJSON{primary, measure})
	if !ok || extra == nil || extra.Href != measure.Href {
		t.Fatalf("measurements: %+v ok=%v", extra, ok)
	}
	if _, _, ok = assignmentOutputs([]fileLinkJSON{primary, primary}); ok {
		t.Fatal("two primaries accepted")
	}
	if _, _, ok = assignmentOutputs([]fileLinkJSON{primary, {Role: "sidecar", Href: "https://files/side", Format: "json"}}); ok {
		t.Fatal("sidecar accepted")
	}
	if _, _, ok = assignmentOutputs([]fileLinkJSON{primary, {Role: "measurements", Format: "json"}}); ok {
		t.Fatal("measurements without href accepted")
	}
}

func TestHeartbeatTerminateWakesIdleSession(t *testing.T) {
	c := &protocolClient{term: make(chan struct{})}
	c.applyHeartbeat(controlJSON{Terminate: true})
	if !c.sessionTerminating() {
		t.Fatal("idle session still accepts work")
	}
}

func TestHeartbeatTerminateNotifiesActiveAttempt(t *testing.T) {
	reported := make(chan []byte, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		reported <- raw
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	core, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	flag := &stopFlag{}
	_, cancel := context.WithCancelCause(context.Background())
	c := &protocolClient{
		core:         core,
		coreHTTP:     srv.Client(),
		term:         make(chan struct{}),
		sessionID:    "sess",
		sessionToken: "token",
		active: &liveAttempt{
			parent: context.Background(),
			cancel: cancel,
			flag:   flag,
			asgn:   assignmentJSON{AttemptID: "attempt", AttemptToken: "attempt-token"},
		},
	}
	c.applyHeartbeat(controlJSON{Terminate: true})
	if !c.sessionTerminating() {
		t.Fatal("session still accepts work")
	}
	if flag.outcome() != "terminate" {
		t.Fatalf("outcome %q", flag.outcome())
	}
	var body []byte
	select {
	case body = <-reported:
	case <-time.After(2 * time.Second):
		t.Fatal("stopped request")
	}
	if !strings.Contains(string(body), `"reason":"terminate"`) {
		t.Fatalf("stopped body %s", body)
	}
}

type deadlineTrip struct {
	base http.RoundTripper
	ok   bool
	left time.Duration
}

func (d *deadlineTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	if !d.ok {
		if dl, ok := r.Context().Deadline(); ok {
			d.ok = true
			d.left = time.Until(dl)
		}
	}
	return d.base.RoundTrip(r)
}

func protocolTestClient(t *testing.T, handler http.Handler, trip *deadlineTrip) *protocolClient {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	core, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	httpClient := srv.Client()
	if trip != nil {
		trip.base = httpClient.Transport
		httpClient.Transport = trip
	}
	return &protocolClient{
		core:     core,
		coreHTTP: httpClient,
		term:     make(chan struct{}),
	}
}

func TestHelloRequestHasDeadline(t *testing.T) {
	trip := &deadlineTrip{}
	c := protocolTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"session_id":"sess","session_token":"token"}`)
	}), trip)
	if _, err := c.hello(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !trip.ok {
		t.Fatal("hello has no deadline")
	}
	if trip.left > helloTimeout || trip.left < helloTimeout-2*time.Second {
		t.Fatalf("hello deadline %s", trip.left)
	}
}

func TestPullRequestAllowsLongPoll(t *testing.T) {
	const wait = 20
	trip := &deadlineTrip{}
	c := protocolTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"assignments":[]}`)
	}), trip)
	c.pullWait = wait
	c.sessionID = "sess"
	c.sessionToken = "token"
	if _, err := c.pull(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !trip.ok {
		t.Fatal("pull has no deadline")
	}
	limit := time.Duration(wait)*time.Second + pullGrace
	if trip.left > limit || trip.left < limit-2*time.Second {
		t.Fatalf("pull deadline %s, want about %s", trip.left, limit)
	}
}

func TestLeaseDrainIsRemembered(t *testing.T) {
	deadline := time.Now().Add(time.Hour)
	body := `{"lease_expires_at":"` + deadline.Format(time.RFC3339Nano) + `","control":{"drain":true}}`
	c := protocolTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/lease") {
			t.Errorf("path %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}), nil)
	parent, stop := context.WithCancel(context.Background())
	attempt, cancelAttempt := context.WithCancelCause(parent)
	flag := &stopFlag{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.renewLoop(parent, attempt, cancelAttempt, flag, assignmentJSON{AttemptID: "attempt", AttemptToken: "tok"}, time.Now().Add(time.Minute), deadline)
	}()
	waitUntil := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitUntil) && !c.sessionDraining() {
		time.Sleep(5 * time.Millisecond)
	}
	if !c.sessionDraining() {
		stop()
		t.Fatal("drain was not recorded")
	}
	if attempt.Err() != nil || flag.outcome() != "" {
		stop()
		t.Fatalf("drain stopped the attempt: %v %q", attempt.Err(), flag.outcome())
	}
	stop()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("renew loop did not return")
	}
}

func TestAttemptDeadlineStopsStalledDownload(t *testing.T) {
	failed := make(chan []byte, 1)
	c := protocolTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			<-r.Context().Done()
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(r.URL.Path, "/fail") {
			failed <- raw
		}
		w.WriteHeader(http.StatusNoContent)
	}), nil)
	c.fileHTTP = c.coreHTTP
	c.operation = convert.OperationConvert
	href := c.core.String() + "/objects"
	asgn := assignmentJSON{
		AttemptID:       "attempt",
		AttemptToken:    "tok",
		AttemptDeadline: time.Now().Add(300 * time.Millisecond).Format(time.RFC3339Nano),
		LeaseExpiresAt:  time.Now().Add(time.Hour).Format(time.RFC3339Nano),
		Inputs:          []fileLinkJSON{{Role: "source", Ordinal: 0, Href: href, Format: "step"}},
		Outputs:         []fileLinkJSON{{Role: "primary", Ordinal: 0, Href: href, Format: "stl"}},
	}
	done := make(chan error, 1)
	go func() {
		done <- c.runAssignment(context.Background(), asgn, controlJSON{})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("attempt ignored the deadline")
	}
	select {
	case body := <-failed:
		if !strings.Contains(string(body), `"engine_code":"timeout"`) {
			t.Fatalf("fail body %s", body)
		}
	default:
		t.Fatal("fail was not posted")
	}
}

func TestProgressDeadlineReportsTimeout(t *testing.T) {
	failed := make(chan []byte, 4)
	puts := make(chan struct{}, 4)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	c := protocolTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/progress") {
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case <-r.Context().Done():
			case <-release:
			}
			return
		}
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte("step"))
			return
		}
		if r.Method == http.MethodPut {
			select {
			case puts <- struct{}{}:
			default:
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(r.URL.Path, "/fail") {
			w.WriteHeader(http.StatusNoContent)
			select {
			case failed <- raw:
			default:
			}
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}), nil)
	c.fileHTTP = c.coreHTTP
	useStageTestConverters(t)
	c.engineLimit = time.Minute
	c.operation = convert.OperationConvert
	href := c.core.String() + "/objects"
	asgn := assignmentJSON{
		AttemptID:       "attempt",
		AttemptToken:    "tok",
		AttemptDeadline: time.Now().Add(300 * time.Millisecond).Format(time.RFC3339Nano),
		LeaseExpiresAt:  time.Now().Add(time.Hour).Format(time.RFC3339Nano),
		Inputs:          []fileLinkJSON{{Role: "source", Ordinal: 0, Href: href, Format: "step"}},
		Outputs:         []fileLinkJSON{{Role: "primary", Ordinal: 0, Href: href, Format: "stl"}},
	}
	done := make(chan error, 1)
	go func() {
		done <- c.runAssignment(context.Background(), asgn, controlJSON{})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("progress ignored the deadline")
	}
	select {
	case body := <-failed:
		if !strings.Contains(string(body), `"engine_code":"timeout"`) {
			t.Fatalf("fail body %s", body)
		}
	default:
		t.Fatal("fail was not posted")
	}
	select {
	case <-puts:
		t.Fatal("upload after the progress deadline")
	default:
	}
	select {
	case extra := <-failed:
		t.Fatalf("second fail %s", extra)
	default:
	}
}

func TestProgressLeaseLossStopsAssignment(t *testing.T) {
	stopped := make(chan []byte, 2)
	failed := make(chan struct{}, 2)
	c := protocolTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte("step"))
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(r.URL.Path, "/progress") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"attempt_not_active"}`))
			return
		}
		if strings.Contains(r.URL.Path, "/stopped") {
			w.WriteHeader(http.StatusNoContent)
			stopped <- raw
			return
		}
		if strings.Contains(r.URL.Path, "/fail") {
			w.WriteHeader(http.StatusNoContent)
			failed <- struct{}{}
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}), nil)
	c.fileHTTP = c.coreHTTP
	useStageTestConverters(t)
	c.engineLimit = time.Minute
	c.operation = convert.OperationConvert
	href := c.core.String() + "/objects"
	later := time.Now().Add(time.Hour).Format(time.RFC3339Nano)
	asgn := assignmentJSON{
		AttemptID:       "attempt",
		AttemptToken:    "tok",
		AttemptDeadline: later,
		LeaseExpiresAt:  later,
		Inputs:          []fileLinkJSON{{Role: "source", Ordinal: 0, Href: href, Format: "step"}},
		Outputs:         []fileLinkJSON{{Role: "primary", Ordinal: 0, Href: href, Format: "stl"}},
	}
	done := make(chan error, 1)
	go func() {
		done <- c.runAssignment(context.Background(), asgn, controlJSON{})
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("assignment continued after lease loss")
	}
	select {
	case body := <-stopped:
		if !strings.Contains(string(body), `"reason":"lease_lost"`) {
			t.Fatalf("stopped body %s", body)
		}
	default:
		t.Fatal("stopped was not posted")
	}
	select {
	case <-failed:
		t.Fatal("fail after lease loss")
	default:
	}
}

func TestProtocolFileCapCoversCADTransfers(t *testing.T) {
	floors := []struct {
		name string
		n    int64
	}{
		{name: "iges input", n: convert.CADMaxIGESBytes},
		{name: "dxf input", n: convert.CADMaxDXFBytes},
		{name: "svg output", n: convert.CADMaxDXFSVGBytes},
		{name: "stl", n: convert.CADMaxSTLBytes},
	}
	for _, floor := range floors {
		if int64(maxProtocolFileBytes) < floor.n {
			t.Errorf("maxProtocolFileBytes %d is below %s %d", maxProtocolFileBytes, floor.name, floor.n)
		}
	}
	if maxProtocolFileBytes <= 100<<20 {
		t.Fatalf("maxProtocolFileBytes = %d, want a ceiling above 100 MiB", maxProtocolFileBytes)
	}
}

func TestReadLimitedJobFileHonorsAssignmentCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.svg")
	if err := os.WriteFile(path, []byte("abcd"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readLimitedJobFile(path, convert.CADMaxDXFSVGBytes); err != nil {
		t.Fatal(err)
	}
	if _, err := readLimitedJobFile(path, 3); !errors.Is(err, errOutputTooLarge) {
		t.Fatalf("readLimitedJobFile: %v", err)
	}
}

// Echoes the options into the primary artifact so the test observes the converter boundary.
type optionsRenderConverter struct{ convert.CADRenderConverter }

func (optionsRenderConverter) Pairs() []convert.Pair {
	return []convert.Pair{{From: "step", To: "png"}, {From: "stl", To: "png"}, {From: "dxf", To: "png"}}
}

func (optionsRenderConverter) Convert(_ context.Context, _, output string, opts map[string]any) error {
	body, err := json.Marshal(opts)
	if err != nil {
		return err
	}
	return os.WriteFile(output, body, 0o600)
}

func TestProtocolModelRenderParameters(t *testing.T) {
	old := convert.Default
	convert.Default = convert.NewRegistry()
	t.Cleanup(func() { convert.Default = old })
	convert.Default.Register(optionsRenderConverter{})
	const custom = `{"color":"blue","dimensions":false,"finish":"anodized","material":"aluminum","render_mode":"technical","size":512}`
	for _, tc := range []struct {
		name, cap, from           string
		version                   int
		raw, wantOutput, errorKey string
	}{
		{"brushed STL", "cad", "stl", 3, `{"finish":"brushed"}`, `{"finish":"brushed"}`, ""},
		{"blasted solid", "cad", "step", 3, `{"body_surfaces":[{"body":0,"finish":"sandblasted"}]}`, `{"body_surfaces":[{"body":0,"finish":"sandblasted"}]}`, ""},
		{"v2 has no brushed finish", "cad", "step", 2, `{"finish":"brushed"}`, "", "finish"},
		{"v2 has no blasted finish", "cad", "iges", 2, `{"finish":"sandblasted"}`, "", "finish"},
		{"body surfaces", "cad", "step", 3, `{"body_surfaces":[{"body":0,"color":"blue"}]}`, `{"body_surfaces":[{"body":0,"color":"blue"}]}`, ""},
		{"v2 has no overrides", "cad", "step", 2, `{"body_surfaces":[{"body":0,"material":"steel"}]}`, "", "body_surfaces"},
		{"source colors", "cad", "step", 3, `{"color":"source"}`, `{"color":"source"}`, ""},
		{"v2 has no source colors", "cad", "step", 2, `{"color":"source"}`, "", "color"},
		{"automatic view", "cad", "step", 3, `{"view":"auto"}`, `{"view":"auto"}`, ""},
		{"v2 has no progressive preview", "cad", "step", 2, `{"progressive":true}`, "", "progressive"},
		{"v2 has no auto view", "cad", "step", 2, `{"view":"auto"}`, "", "view"},
		{"unknown model version", "cad", "step", 4, custom, "", "version"},
		{"surface and render options", "cad", "step", 2, custom, custom, ""},
		{"STL realistic", "cad", "stl", 2, `{"render_mode":"realistic"}`, `{"render_mode":"realistic"}`, ""},
		{"legacy surface", "cad", "step", 2, `{"material":"steel"}`, `{"material":"steel"}`, ""},
		{"omitted", "cad", "step", 2, "", "null", ""},
		{"drawing stays optionless", "caddraw", "dxf", 1, custom, "null", ""},
		{"previous manifest", "cad", "step", 1, custom, "null", ""},
		{"invalid mode", "cad", "step", 2, `{"render_mode":"fine"}`, "", "render_mode"},
		{"invalid material", "cad", "step", 2, `{"material":"silver"}`, "", "material"},
		{"quality on STL", "cad", "stl", 2, `{"quality":"fine"}`, "", "quality"},
		{"invalid object", "cad", "step", 2, `[]`, "", "object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upload := make(chan string, 1)
			failure := make(chan failJSON, 1)
			c := protocolTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet:
					_, _ = io.WriteString(w, "model")
				case r.Method == http.MethodPut:
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					upload <- string(body)
				case strings.HasSuffix(r.URL.Path, "/fail"):
					var body failJSON
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
					}
					failure <- body
				default:
					var msg struct {
						Version int `json:"protocol_version"`
					}
					if err := json.NewDecoder(r.Body).Decode(&msg); err != nil || msg.Version != 2 {
						t.Errorf("%s protocol version = %d, %v; want 2", r.URL.Path, msg.Version, err)
					}
				}
			}), nil)
			c.operation = convert.OperationRender
			c.fileHTTP = c.coreHTTP
			c.engineLimit = time.Minute
			href := c.core.String() + "/objects"
			asgn := assignmentJSON{
				AttemptID:         "attempt",
				AttemptToken:      "token",
				CapabilityID:      "octoconv.render." + tc.cap,
				CapabilityVersion: tc.version,
				AttemptDeadline:   time.Now().Add(time.Minute).Format(time.RFC3339Nano),
				LeaseExpiresAt:    time.Now().Add(time.Hour).Format(time.RFC3339Nano),
				Inputs:            []fileLinkJSON{{Role: "source", Format: tc.from, Href: href}},
				Outputs:           []fileLinkJSON{{Role: "primary", Format: "png", Href: href}},
			}
			if tc.raw != "" {
				if err := json.Unmarshal([]byte(`{"parameters":`+tc.raw+`}`), &asgn); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.runAssignment(t.Context(), asgn, controlJSON{}); err != nil {
				t.Fatal(err)
			}
			select {
			case body := <-failure:
				if tc.errorKey == "" || body.ProtocolVersion != 2 || body.EngineCode != "invalid_options" || !strings.Contains(body.Message, tc.errorKey) {
					t.Fatalf("unexpected failure: %+v", body)
				}
			case body := <-upload:
				if tc.errorKey != "" || body != tc.wantOutput {
					t.Fatalf("converter got %s; want %s", body, tc.wantOutput)
				}
			default:
				t.Fatal("assignment produced neither artifact nor failure")
			}
		})
	}
}

func TestCADRenderManifestCompatibility(t *testing.T) {
	raw, err := os.ReadFile("../../schema/manifest-cad-render.json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"version": 3`) {
		t.Error("extended preview options need a distinct capability version")
	}
	previous := strings.Replace(string(raw), "          \"progressive\": {\"type\": \"boolean\", \"default\": false},\n", "", 1)
	if previous == string(raw) {
		t.Fatal("progressive option missing")
	}
	if _, err := manifestOperation([]byte(previous)); err != nil {
		t.Fatalf("previous v3: %v", err)
	}
	for _, change := range [][2]string{{`"auto"`, `"unsupported"`}, {`"version": 3`, `"version": 4`}} {
		bad := strings.Replace(string(raw), change[0], change[1], 1)
		if _, err := manifestOperation([]byte(bad)); err == nil {
			t.Errorf("accepted a model manifest with %s", change[1])
		}
	}
}

func TestCADHelloAnnouncesOnlyTheBundledModelContract(t *testing.T) {
	for _, digest := range []string{schema.ModelRenderDigest(), strings.Repeat("a", 64)} {
		c := protocolTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var msg helloRequestJSON
			if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
				t.Error(err)
			}
			got, ok := msg.Extensions["cad_render_manifest_sha256"]
			if msg.ProtocolVersion != 2 || msg.ManifestSHA256 != digest || ok != (digest == schema.ModelRenderDigest()) || (ok && got != digest) {
				t.Errorf("unexpected HELLO %+v", msg)
			}
			_, _ = io.WriteString(w, `{"session_id":"sess","session_token":"token"}`)
		}), nil)
		c.manifestSHA = digest
		if _, err := c.hello(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMetalWarmupRequiresModelRenderManifest(t *testing.T) {
	for _, tc := range []struct {
		op, digest string
		want       bool
	}{
		{convert.OperationRender, schema.ModelRenderDigest(), true},
		{convert.OperationRender, "older-manifest", false},
		{convert.OperationConvert, schema.ModelRenderDigest(), false},
		{convert.OperationConvert, "convert-manifest", false},
	} {
		c := protocolClient{operation: tc.op, manifestSHA: tc.digest}
		if got := c.supportsMetalFinishes(); got != tc.want {
			t.Fatalf("%s %q: warmup = %v", tc.op, tc.digest, got)
		}
	}
}
