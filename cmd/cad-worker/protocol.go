package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/tileforge/octoconv/workerpreview"
	"github.com/tileforge/octoconv/workertelemetry"

	"github.com/tileforge/octoconv-worker-cad/internal/convert"
	"github.com/tileforge/octoconv-worker-cad/schema"
)

const (
	protocolVersion     = 2
	protocolVersionBody = `{"protocol_version":2}`

	envProtocolCoreURL  = "CAD_PROTOCOL_CORE_URL"
	envProtocolCert     = "CAD_PROTOCOL_CLIENT_CERT"
	envProtocolKey      = "CAD_PROTOCOL_CLIENT_KEY"
	envProtocolCA       = "CAD_PROTOCOL_CLIENT_CA"
	envProtocolWorkerID = "CAD_PROTOCOL_WORKER_ID"
	envProtocolManifest = "CAD_PROTOCOL_MANIFEST_PATH"

	maxProtocolFileBytes = max(
		convert.CADMaxDXFBytes,
		convert.CADMaxDXFSVGBytes,
		convert.CADMaxIGESBytes,
		convert.CADMaxSTLBytes,
	)
	maxProtocolJSONBytes = 262144

	stoppedNotifyTimeout  = 5 * time.Second
	terminalReportTimeout = 5 * time.Second
	helloTimeout          = 10 * time.Second
	pullGrace             = 5 * time.Second
)

var (
	errOriginRejected   = errors.New("origin_rejected")
	errSessionClosed    = errors.New("session_closed")
	errAttemptNotActive = errors.New("attempt_not_active")
	errOutputTooLarge   = errors.New("output too large")
)

func cadEngineCode(err error) string {
	switch {
	case errors.Is(err, convert.ErrCADInputTooLarge):
		return "input_too_large"
	case errors.Is(err, convert.ErrCADTooComplex), errors.Is(err, convert.ErrCADEngineKilled),
		errors.Is(err, convert.ErrCADRenderTimeout), errors.Is(err, convert.ErrCADDXFTimeout),
		errors.Is(err, convert.ErrCADDWGTimeout), errors.Is(err, convert.ErrCADRsvgTimeout):
		return "cad_too_complex"
	case errors.Is(err, convert.ErrCADUnreadable), errors.Is(err, convert.ErrCADCompareSolid):
		return "cad_unreadable"
	case errors.Is(err, convert.ErrCADNothingDrawable), errors.Is(err, convert.ErrCADEmptyResult),
		errors.Is(err, convert.ErrCADRenderRejected), errors.Is(err, convert.ErrCADPDFRejected):
		return "cad_empty_result"
	case errors.Is(err, convert.ErrCADMeshTimeout):
		return "cad_mesh_timeout"
	case err == nil || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, convert.ErrEngineSandboxUnavailable) ||
		errors.Is(err, convert.ErrCADRenderFailed) ||
		errors.Is(err, convert.ErrCADDrawingFailed):
		return "timeout"
	default:
		return "engine_error"
	}
}

// protocolSuiteOK accepts the three TLS 1.3 suites the published protocol allows.
func protocolSuiteOK(state tls.ConnectionState) error {
	if state.Version != tls.VersionTLS13 {
		return errors.New("tls version")
	}
	switch state.CipherSuite {
	case tls.TLS_AES_128_GCM_SHA256, tls.TLS_AES_256_GCM_SHA384, tls.TLS_CHACHA20_POLY1305_SHA256:
		return nil
	default:
		return errors.New("tls suite")
	}
}

type protocolDial struct {
	ready        bool
	core         *url.URL
	certFile     string
	keyFile      string
	caFile       string
	manifestFile string
	workerID     uuid.UUID
	freeSlots    int
	engineLimit  time.Duration
}

func manifestOperation(manifest []byte) (string, error) {
	var doc struct {
		Capabilities []struct {
			ID      string `json:"id"`
			Version int    `json:"version"`
			Legacy  *struct {
				Operation string `json:"operation"`
				Engine    string `json:"engine"`
			} `json:"legacy"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(manifest, &doc); err != nil || len(doc.Capabilities) != 1 || doc.Capabilities[0].Legacy == nil {
		return "", errors.New("cad protocol manifest")
	}
	capability := doc.Capabilities[0]
	if capability.ID == "octoconv.render.cad" && capability.Version >= 3 {
		sum := sha256.Sum256(manifest)
		if capability.Version != 3 || !schema.SupportedModelRenderDigest(hex.EncodeToString(sum[:])) {
			return "", errors.New("cad protocol: render manifest does not match the worker build")
		}
	}
	legacy := capability.Legacy
	if legacy.Engine != convert.EngineCAD {
		return "", errors.New("cad protocol manifest")
	}
	if capability.ID == fingerprintCapability || legacy.Operation == fingerprintOperation {
		sum := sha256.Sum256(manifest)
		if hex.EncodeToString(sum[:]) != schema.FingerprintDigest() {
			return "", errors.New("cad protocol: fingerprint manifest does not match the worker build")
		}
		return fingerprintOperation, nil
	}
	if capability.ID == drawingCapability && capability.Version == 1 && legacy.Operation == drawingOperation {
		return legacy.Operation, nil
	}
	if capability.ID == repairCapability && capability.Version == 1 && legacy.Operation == repairOperation {
		return legacy.Operation, nil
	}
	if (capability.ID == compareCapability || capability.ID == drawingCompareCapability) && capability.Version == 1 && legacy.Operation == compareOperation {
		return legacy.Operation, nil
	}
	if legacy.Operation != convert.OperationConvert && legacy.Operation != convert.OperationRender {
		return "", errors.New("cad protocol manifest")
	}
	return legacy.Operation, nil
}

func loadProtocolDial() (protocolDial, error) {
	values := []string{
		os.Getenv(envProtocolCoreURL),
		os.Getenv(envProtocolCert),
		os.Getenv(envProtocolKey),
		os.Getenv(envProtocolCA),
		os.Getenv(envProtocolWorkerID),
		os.Getenv(envProtocolManifest),
	}
	present := 0
	for _, value := range values {
		if value != "" {
			present++
		}
	}
	if present != len(values) {
		return protocolDial{}, errors.New("cad protocol dial environment is incomplete")
	}
	core, err := url.Parse(values[0])
	if err != nil || !core.IsAbs() || core.Scheme != "https" || core.Hostname() == "" {
		return protocolDial{}, errors.New("CAD_PROTOCOL_CORE_URL must be an absolute https URL")
	}
	workerID, err := uuid.Parse(values[4])
	if err != nil || workerID.String() != strings.ToLower(values[4]) {
		return protocolDial{}, errors.New("CAD_PROTOCOL_WORKER_ID must be a UUID")
	}
	names := []string{envProtocolCert, envProtocolKey, envProtocolCA, envProtocolManifest}
	paths := []string{values[1], values[2], values[3], values[5]}
	for i, path := range paths {
		info, statErr := os.Stat(path)
		if statErr != nil || !info.Mode().IsRegular() {
			return protocolDial{}, fmt.Errorf("%s must be a file", names[i])
		}
	}
	slots := envInt("CAD_WORKER_CONCURRENCY", 1)
	if slots < 1 {
		slots = 1
	}
	limit := envDuration("CAD_ENGINE_TIMEOUT", convert.CADDefaultEngineTimeout)
	if limit <= 0 {
		limit = convert.CADDefaultEngineTimeout
	}
	return protocolDial{
		ready:        true,
		core:         core,
		certFile:     values[1],
		keyFile:      values[2],
		caFile:       values[3],
		manifestFile: values[5],
		workerID:     workerID,
		freeSlots:    slots,
		engineLimit:  limit,
	}, nil
}

type protocolClient struct {
	drawingDiff  *convert.CADConverter
	diff         *convert.CADConverter
	previews     *convert.STEPPreviewCache
	core         *url.URL
	coreHTTP     *http.Client
	fileHTTP     *http.Client
	workerID     uuid.UUID
	manifestSHA  string
	freeSlots    int
	engineLimit  time.Duration
	operation    string
	sessionID    string
	sessionToken string
	leaseSeconds int
	pullWait     int
	beatEvery    time.Duration

	mu       sync.Mutex
	active   *liveAttempt
	draining bool
	term     chan struct{}
}

func newProtocolClient(dial protocolDial) (*protocolClient, error) {
	cert, err := tls.LoadX509KeyPair(dial.certFile, dial.keyFile)
	if err != nil {
		return nil, errors.New("cad protocol client certificate")
	}
	caPEM, err := os.ReadFile(dial.caFile)
	if err != nil {
		return nil, errors.New("cad protocol client CA")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("cad protocol client CA")
	}
	manifest, err := os.ReadFile(dial.manifestFile)
	if err != nil {
		return nil, errors.New("cad protocol manifest")
	}
	operation, err := manifestOperation(manifest)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(manifest)
	coreTLS := protocolTLS(pool, cert, dial.core.Hostname())
	fileTLS := protocolTLS(pool, cert, "")
	client := &protocolClient{
		core:        dial.core,
		coreHTTP:    protocolHTTP(coreTLS),
		fileHTTP:    protocolHTTP(fileTLS),
		workerID:    dial.workerID,
		manifestSHA: hex.EncodeToString(sum[:]),
		freeSlots:   dial.freeSlots,
		operation:   operation,
		engineLimit: dial.engineLimit,
		term:        make(chan struct{}),
	}
	if operation == convert.OperationRender && schema.SupportedModelRenderDigest(client.manifestSHA) {
		client.previews, err = convert.STEPPreviewCacheFromEnv()
		if err != nil {
			return nil, err
		}
	}
	return client, nil
}

func protocolTLS(pool *x509.CertPool, cert tls.Certificate, serverName string) *tls.Config {
	cfg := &tls.Config{
		MinVersion:             tls.VersionTLS13,
		MaxVersion:             tls.VersionTLS13,
		RootCAs:                pool,
		Certificates:           []tls.Certificate{cert},
		CurvePreferences:       []tls.CurveID{tls.X25519, tls.CurveP256},
		SessionTicketsDisabled: true,
		Renegotiation:          tls.RenegotiateNever,
		VerifyConnection:       protocolSuiteOK,
	}
	if serverName != "" {
		cfg.ServerName = serverName
	}
	return cfg
}

func protocolHTTP(cfg *tls.Config) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: cfg,
			Proxy:           nil,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errOriginRejected
		},
	}
}

func (c *protocolClient) close() {
	c.previews.Clear()
	c.coreHTTP.CloseIdleConnections()
	c.fileHTTP.CloseIdleConnections()
}

func (c *protocolClient) supportsMetalFinishes() bool {
	return c.operation == convert.OperationRender && schema.SupportedModelRenderDigest(c.manifestSHA)
}

func runProtocol(ctx context.Context, client *protocolClient) error {
	defer client.close()
	err := client.loop(ctx)
	if err == nil || (ctx.Err() != nil && !errors.Is(err, errSessionClosed)) {
		return nil
	}
	return scrubURL(err)
}

func (c *protocolClient) loop(ctx context.Context) error {
	hello, err := c.hello(ctx)
	if err != nil {
		return err
	}
	c.beatEvery = heartbeatEvery(hello.HeartbeatIntervalSeconds)
	sessionCtx, cancelSession := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		c.heartbeatLoop(sessionCtx)
	}()
	defer func() {
		cancelSession()
		wg.Wait()
	}()
	if hello.Control.Drain {
		return c.deleteSession(ctx)
	}
	if hello.Control.Terminate {
		return nil
	}
	for {
		if ctx.Err() != nil || c.sessionTerminating() {
			return nil
		}
		if c.sessionDraining() {
			return c.deleteSession(ctx)
		}
		pullCtx, cancelPull := context.WithCancel(ctx)
		go func() {
			select {
			case <-c.term:
				cancelPull()
			case <-pullCtx.Done():
			}
		}()
		pull, err := c.pull(pullCtx)
		cancelPull()
		if c.sessionTerminating() {
			return nil
		}
		if ctx.Err() != nil && !errors.Is(err, errSessionClosed) {
			return nil
		}
		if err != nil {
			return err
		}
		if len(pull.Assignments) == 0 {
			if pull.Control.Terminate {
				return nil
			}
			if pull.Control.Drain || c.sessionDraining() {
				return c.deleteSession(ctx)
			}
			select {
			case <-ctx.Done():
				return nil
			case <-c.term:
				return nil
			case <-time.After(200 * time.Millisecond):
			}
			continue
		}
		for _, asgn := range pull.Assignments {
			if err := c.runAssignment(ctx, asgn, pull.Control); err != nil {
				return err
			}
			if pull.Control.Terminate || c.sessionTerminating() {
				return nil
			}
			if pull.Control.Drain || c.sessionDraining() {
				return c.deleteSession(ctx)
			}
		}
	}
}

func heartbeatEvery(seconds int) time.Duration {
	if seconds <= 0 {
		return 10 * time.Second
	}
	return time.Duration(seconds) * time.Second
}

func (c *protocolClient) heartbeatLoop(ctx context.Context) {
	sampler := workertelemetry.New()
	timer := time.NewTimer(c.beatEvery)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if ctx.Err() != nil {
				return
			}
			c.postHeartbeat(ctx, sampler.Heartbeat())
			timer.Reset(c.beatEvery)
		}
	}
}

func (c *protocolClient) postHeartbeat(ctx context.Context, body []byte) {
	raw, err := c.postCore(
		ctx,
		"/worker/v1/sessions/"+url.PathEscape(c.sessionID)+"/heartbeat",
		body,
		c.sessionToken,
		"",
		false,
		terminalReportTimeout,
	)
	if err != nil {
		return
	}
	var resp struct {
		Control controlJSON `json:"control"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return
	}
	c.applyHeartbeat(resp.Control)
}

func (c *protocolClient) applyHeartbeat(ctrl controlJSON) {
	c.mu.Lock()
	if ctrl.Drain {
		c.draining = true
	}
	run := c.active
	c.mu.Unlock()
	if ctrl.Terminate {
		c.markTerminated()
		if run != nil {
			c.stopAttempt(run.parent, run.cancel, run.flag, run.asgn, "terminate", errors.New("terminate"))
		}
		return
	}
	if run == nil {
		return
	}
	if containsID(ctrl.CancelAttemptIDs, run.asgn.AttemptID) {
		c.stopAttempt(run.parent, run.cancel, run.flag, run.asgn, "cancel", errors.New("cancel"))
	}
}

func (c *protocolClient) markTerminated() {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.term:
	default:
		close(c.term)
	}
}

func (c *protocolClient) sessionTerminating() bool {
	select {
	case <-c.term:
		return true
	default:
		return false
	}
}

func (c *protocolClient) sessionDraining() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.draining
}

func (c *protocolClient) setActive(run *liveAttempt) {
	c.mu.Lock()
	c.active = run
	c.mu.Unlock()
}

func (c *protocolClient) clearActive() {
	c.mu.Lock()
	c.active = nil
	c.mu.Unlock()
}

func (c *protocolClient) deleteSession(ctx context.Context) error {
	target, err := url.JoinPath(c.core.String(), "worker/v1/sessions", c.sessionID)
	if err != nil {
		return err
	}
	tryCtx, cancel := context.WithTimeout(ctx, terminalReportTimeout)
	defer cancel()
	_, err = c.do(
		tryCtx,
		c.coreHTTP,
		http.MethodDelete,
		target,
		[]byte(protocolVersionBody),
		c.sessionToken,
		"",
		"",
		maxProtocolJSONBytes,
	)
	return err
}

type liveAttempt struct {
	asgn   assignmentJSON
	parent context.Context
	cancel context.CancelCauseFunc
	flag   *stopFlag
}

type controlJSON struct {
	CancelAttemptIDs []string `json:"cancel_attempt_ids"`
	Drain            bool     `json:"drain"`
	Terminate        bool     `json:"terminate"`
}

type helloJSON struct {
	SessionID                string      `json:"session_id"`
	SessionToken             string      `json:"session_token"`
	LeaseSeconds             int         `json:"lease_seconds"`
	PullWaitSeconds          int         `json:"pull_wait_seconds"`
	HeartbeatIntervalSeconds int         `json:"heartbeat_interval_seconds"`
	Control                  controlJSON `json:"control"`
}

type helloRequestJSON struct {
	Extensions      map[string]string `json:"extensions,omitempty"`
	ProtocolVersion int               `json:"protocol_version"`
	WorkerID        string            `json:"worker_id"`
	ManifestSHA256  string            `json:"manifest_sha256"`
	FreeSlots       int               `json:"free_slots"`
}

func (c *protocolClient) hello(ctx context.Context) (helloJSON, error) {
	var extensions map[string]string
	if digest := c.manifestSHA; schema.SupportedModelRenderDigest(digest) {
		extensions = map[string]string{"cad_render_manifest_sha256": digest}
	}
	body, err := json.Marshal(helloRequestJSON{
		Extensions:      extensions,
		ProtocolVersion: protocolVersion,
		WorkerID:        c.workerID.String(),
		ManifestSHA256:  c.manifestSHA,
		FreeSlots:       c.freeSlots,
	})
	if err != nil {
		return helloJSON{}, err
	}
	raw, err := c.postCore(ctx, "/worker/v1/sessions", body, "", "", false, helloTimeout)
	if err != nil {
		return helloJSON{}, err
	}
	var hello helloJSON
	if err := json.Unmarshal(raw, &hello); err != nil || hello.SessionID == "" || hello.SessionToken == "" {
		return helloJSON{}, errors.New("hello")
	}
	c.sessionID = hello.SessionID
	c.sessionToken = hello.SessionToken
	c.leaseSeconds = hello.LeaseSeconds
	c.pullWait = hello.PullWaitSeconds
	return hello, nil
}

type pullRequestJSON struct {
	ProtocolVersion int    `json:"protocol_version"`
	PullRequestID   string `json:"pull_request_id"`
	FreeSlots       int    `json:"free_slots"`
	WaitSeconds     int    `json:"wait_seconds"`
}

type fileLinkJSON struct {
	Role      string `json:"role"`
	Ordinal   int    `json:"ordinal"`
	Format    string `json:"format"`
	Href      string `json:"href"`
	ExpiresAt string `json:"expires_at"`
}

type assignmentJSON struct {
	JobID             string                     `json:"job_id"`
	StepID            string                     `json:"step_id"`
	AttemptID         string                     `json:"attempt_id"`
	AttemptToken      string                     `json:"attempt_token"`
	CapabilityID      string                     `json:"capability_id"`
	CapabilityVersion int                        `json:"capability_version"`
	AttemptDeadline   string                     `json:"attempt_deadline"`
	LeaseExpiresAt    string                     `json:"lease_expires_at"`
	Limits            limitsJSON                 `json:"limits"`
	Inputs            []fileLinkJSON             `json:"inputs"`
	Outputs           []fileLinkJSON             `json:"outputs"`
	Parameters        json.RawMessage            `json:"parameters,omitempty"`
	Extensions        map[string]json.RawMessage `json:"extensions,omitempty"`
}

type limitsJSON struct {
	MaxOutputBytes int64 `json:"max_output_bytes"`
}

type pullResponseJSON struct {
	Assignments []assignmentJSON `json:"assignments"`
	Control     controlJSON      `json:"control"`
}

func (c *protocolClient) pull(ctx context.Context) (pullResponseJSON, error) {
	wait := c.pullWait
	if wait < 0 {
		wait = 0
	}
	if wait > 20 {
		wait = 20
	}
	body, err := json.Marshal(pullRequestJSON{
		ProtocolVersion: protocolVersion,
		PullRequestID:   uuid.NewString(),
		FreeSlots:       c.freeSlots,
		WaitSeconds:     wait,
	})
	if err != nil {
		return pullResponseJSON{}, err
	}
	budget := time.Duration(wait)*time.Second + pullGrace
	raw, err := c.postCore(
		ctx,
		"/worker/v1/sessions/"+url.PathEscape(c.sessionID)+"/pull",
		body,
		c.sessionToken,
		"",
		true,
		budget,
	)
	if err != nil {
		var status *statusError
		if errors.As(err, &status) && status.code == "rate_limited" {
			select {
			case <-ctx.Done():
				return pullResponseJSON{}, ctx.Err()
			case <-time.After(time.Second):
			}
			return c.pull(ctx)
		}
		return pullResponseJSON{}, err
	}
	var pull pullResponseJSON
	if err := json.Unmarshal(raw, &pull); err != nil {
		return pullResponseJSON{}, errors.New("pull")
	}
	if pull.Assignments == nil {
		pull.Assignments = []assignmentJSON{}
	}
	return pull, nil
}

func (c *protocolClient) runAssignment(ctx context.Context, asgn assignmentJSON, ctrl controlJSON) error {
	if ctrl.Terminate {
		return c.postStopped(ctx, asgn, "terminate")
	}
	if containsID(ctrl.CancelAttemptIDs, asgn.AttemptID) {
		return c.postStopped(ctx, asgn, "cancel")
	}
	if asgn.AttemptID == "" || asgn.AttemptToken == "" {
		return errors.New("assignment")
	}
	outputs, ok := asgn.validatedOutputs(c.operation)
	if !ok || c.operation == compareOperation && (asgn.CapabilityID == drawingCompareCapability) != (c.drawingDiff != nil) {
		return c.fail(ctx, asgn, "engine_error", "assignment")
	}
	in, out := asgn.Inputs[0], outputs[0]
	for _, links := range [][]fileLinkJSON{asgn.Inputs, outputs} {
		for _, link := range links {
			if _, err := requireHTTPS(link.Href); err != nil {
				return err
			}
		}
	}
	deadline, err := time.Parse(time.RFC3339Nano, asgn.AttemptDeadline)
	if err != nil {
		return c.fail(ctx, asgn, "engine_error", "assignment")
	}
	leaseUntil, err := time.Parse(time.RFC3339Nano, asgn.LeaseExpiresAt)
	if err != nil {
		return c.fail(ctx, asgn, "engine_error", "assignment")
	}
	opts, err := asgn.renderOptions(c.operation, in.Format, out.Format)
	if err != nil {
		return c.fail(ctx, asgn, "invalid_options", safeMessage(err))
	}

	bounded, cancelDeadline := context.WithDeadline(ctx, deadline)
	attemptCtx, cancelAttempt := context.WithCancelCause(bounded)
	flag := stopFlag{previewLease: leaseUntil}
	c.setActive(&liveAttempt{asgn: asgn, parent: ctx, cancel: cancelAttempt, flag: &flag})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		c.renewLoop(ctx, attemptCtx, cancelAttempt, &flag, asgn, leaseUntil, deadline)
	}()
	defer func() {
		c.clearActive()
		cancelAttempt(context.Canceled)
		cancelDeadline()
		wg.Wait()
	}()

	if done, err := c.alreadyStopped(ctx, &flag); done {
		return err
	}
	src, err := c.getFile(attemptCtx, in.Href)
	if done, stopErr := c.alreadyStopped(ctx, &flag); done {
		return stopErr
	}
	if err != nil {
		if errors.Is(err, errOriginRejected) {
			return errOriginRejected
		}
		return c.fail(ctx, asgn, cadEngineCode(err), safeMessage(err))
	}
	// The converter reports stage entry synchronously. Stop its engine
	// context on a failed progress call and preserve the protocol error.
	engineCtx, stopEngine := context.WithTimeout(attemptCtx, c.engineLimit)
	defer stopEngine()
	var progressErr error
	var sink convert.StageSink = stageSink(func(update convert.StageUpdate) {
		if progressErr != nil {
			return
		}
		progressErr = c.postStage(engineCtx, asgn, update)
		if progressErr != nil {
			stopEngine()
		}
	})
	if opts["progressive"] == true && c.manifestSHA == schema.ModelRenderDigest() {
		sink = previewSink{StageSink: sink, send: func(draftCtx context.Context, png []byte) {
			err := c.postPreview(draftCtx, asgn, png)
			if errors.Is(err, errSessionClosed) || errors.Is(err, errAttemptNotActive) {
				progressErr = err
				stopEngine()
			}
		}}
	}
	var previews conversionPreview
	if c.operation == convert.OperationConvert {
		previews.work = workerpreview.New(asgn.Extensions["preview"])
		defer previews.cleanup()
	}
	var bodies [][]byte
	if c.operation == drawingOperation {
		if c.diff == nil {
			return c.fail(ctx, asgn, "engine_error", "CAD model stack required")
		}
		bodies, err = c.diff.DrawingSheet(engineCtx, in.Format, out.Format, src, opts)
		if err == nil {
			for i, b := range bodies {
				limit := [2]int64{16 << 20, 1 << 20}[i]
				if asgn.Limits.MaxOutputBytes > 0 {
					limit = min(limit, asgn.Limits.MaxOutputBytes)
				}
				if int64(len(b)) > limit {
					err = errOutputTooLarge
				}
			}
		}
	} else if c.operation == fingerprintOperation {
		bodies, err = c.fingerprint(engineCtx, src, asgn.Limits.MaxOutputBytes)
	} else if c.operation == repairOperation {
		bodies, err = c.repair(engineCtx, src, opts["fill_holes"] == true, asgn.Limits.MaxOutputBytes)
	} else if c.operation == compareOperation && asgn.CapabilityID == drawingCompareCapability {
		bodies, err = c.compareDrawings(engineCtx, asgn, src, opts)
	} else if c.operation == compareOperation {
		bodies, err = c.compare(engineCtx, asgn, src, opts["align"] == true)
	} else {
		var produced, measured []byte
		produced, measured, err = c.convert(engineCtx, in.Format, out.Format, src, asgn.Limits.MaxOutputBytes, opts, asgn.stepCacheScope(), sink, &previews)
		bodies = [][]byte{produced, measured}
	}
	if done, stopErr := c.alreadyStopped(ctx, &flag); done {
		return stopErr
	}
	if progressErr != nil {
		if errors.Is(progressErr, errAttemptNotActive) {
			return c.lostLease(ctx, &flag, asgn)
		}
		if errors.Is(progressErr, context.DeadlineExceeded) {
			return c.fail(ctx, asgn, cadEngineCode(progressErr), safeMessage(progressErr))
		}
		return progressErr
	}
	if err != nil {
		if errors.Is(err, errOriginRejected) {
			return errOriginRejected
		}
		if errors.Is(err, errOutputTooLarge) {
			return c.fail(ctx, asgn, "engine_error", "output too large")
		}
		return c.fail(ctx, asgn, cadEngineCode(err), safeMessage(err))
	}
	artifacts := make([]artifactJSON, 0, len(outputs))
	for i, link := range outputs {
		if len(bodies[i]) == 0 {
			return c.fail(ctx, asgn, "engine_error", "assignment")
		}
		if err := c.putFile(attemptCtx, link.Href, bodies[i], convert.MIMEType(link.Format)); err != nil {
			if done, stopErr := c.alreadyStopped(ctx, &flag); done {
				return stopErr
			}
			if errors.Is(err, errOriginRejected) {
				return errOriginRejected
			}
			return c.fail(ctx, asgn, cadEngineCode(err), safeMessage(err))
		}
		artifacts = append(artifacts, artifactFor(link.Role, link.Ordinal, link.Format, bodies[i]))
	}
	flag.mu.Lock()
	previewLease := flag.previewLease
	flag.mu.Unlock()
	previewReceipts := previews.publish(attemptCtx, previewLease, c.putFile)
	if !flag.claim("complete", nil) {
		if errors.Is(flag.cause(), errSessionClosed) {
			return errSessionClosed
		}
		return nil
	}
	completeBody, err := json.Marshal(completeJSON{
		ProtocolVersion: protocolVersion,
		Artifacts:       artifacts,
		Extensions:      previewReceipts,
	})
	if err != nil {
		return err
	}
	_, err = c.postCore(
		ctx,
		"/worker/v1/attempts/"+url.PathEscape(asgn.AttemptID)+"/complete",
		completeBody,
		c.sessionToken,
		asgn.AttemptToken,
		true,
		terminalReportTimeout,
	)
	if errors.Is(err, errAttemptNotActive) {
		return c.lostLease(ctx, &flag, asgn)
	}
	return err
}

func artifactFor(role string, ordinal int, format string, body []byte) artifactJSON {
	sum := sha256.Sum256(body)
	return artifactJSON{
		Role:        role,
		Ordinal:     ordinal,
		Format:      format,
		ContentType: convert.MIMEType(format),
		SHA256:      hex.EncodeToString(sum[:]),
		ByteSize:    int64(len(body)),
	}
}

func assignmentOutputs(links []fileLinkJSON) (fileLinkJSON, *fileLinkJSON, bool) {
	var primary fileLinkJSON
	var measurements *fileLinkJSON
	var nPrimary, nMeasure int
	for _, link := range links {
		switch link.Role {
		case "primary":
			nPrimary++
			primary = link
		case "measurements":
			copied := link
			nMeasure++
			measurements = &copied
		default:
			return fileLinkJSON{}, nil, false
		}
	}
	if nPrimary != 1 || primary.Ordinal != 0 || primary.Href == "" || nMeasure > 1 {
		return fileLinkJSON{}, nil, false
	}
	if measurements != nil && (measurements.Href == "" || measurements.Format == "") {
		return fileLinkJSON{}, nil, false
	}
	return primary, measurements, true
}

func (a assignmentJSON) renderOptions(operation, from, to string) (map[string]any, error) {
	if operation == drawingOperation {
		return drawingOptions(from, a.Parameters)
	}
	if operation == fingerprintOperation {
		var opts map[string]any
		if len(a.Parameters) != 0 && (json.Unmarshal(a.Parameters, &opts) != nil || opts == nil || len(opts) != 0) {
			return nil, errors.New("fingerprint accepts no options")
		}
		return nil, nil
	}
	if operation == repairOperation {
		return repairOptions(a.Parameters)
	}
	if operation == compareOperation {
		return parseDiffOptions(a.Parameters, a.CapabilityID == drawingCompareCapability && from == "pdf")
	}
	// Earlier model manifests and the drawing and conversion workers consume no parameters.
	if operation != convert.OperationRender || a.CapabilityID != "octoconv.render.cad" || a.CapabilityVersion == 1 {
		return nil, nil
	}
	if a.CapabilityVersion != 2 && a.CapabilityVersion != 3 {
		return nil, errors.New("unsupported CAD render capability version")
	}
	if len(a.Parameters) == 0 {
		return nil, nil
	}
	parsed, err := convert.ParseCADOpts(a.Parameters)
	if err != nil {
		return nil, err
	}
	if parsed.Progressive && a.CapabilityVersion != 3 {
		return nil, errors.New("progressive requires CAD render version 3")
	}
	if a.CapabilityVersion == 2 && len(parsed.BodySurfaces) > 0 {
		return nil, errors.New("body_surfaces requires CAD render version 3")
	}
	if a.CapabilityVersion == 2 && (parsed.Finish == convert.CADFinishBrushed || parsed.Finish == convert.CADFinishSandblasted) {
		return nil, errors.New("metal finish requires CAD render version 3")
	}
	if a.CapabilityVersion == 2 && parsed.Color == convert.CADColorSource {
		return nil, errors.New("source color requires CAD render version 3")
	}
	if a.CapabilityVersion == 2 && parsed.View == convert.CADViewAuto {
		return nil, errors.New("automatic view requires CAD render version 3")
	}
	if err := convert.ValidateCADApplicability(convert.EngineCAD, operation, from, to, parsed); err != nil {
		return nil, err
	}
	var opts map[string]any
	err = json.Unmarshal(a.Parameters, &opts)
	return opts, err
}

func (a assignmentJSON) stepCacheScope() string {
	if a.CapabilityID != "octoconv.render.cad" || a.CapabilityVersion != 3 {
		return ""
	}
	var scope string
	if json.Unmarshal(a.Extensions["cad_step_cache_scope"], &scope) != nil {
		return ""
	}
	return scope
}

func (c *protocolClient) convert(ctx context.Context, from, to string, src []byte, maxOut int64, opts map[string]any, scope string, sink convert.StageSink, previews *conversionPreview) ([]byte, []byte, error) {
	conv, ok := convert.Default.LookupOp(c.operation, from, to)
	if !ok {
		return nil, nil, fmt.Errorf("no converter for %s %s to %s", c.operation, from, to)
	}
	if renderer, ok := conv.(convert.CADRenderConverter); ok && scope != "" {
		conv = renderer.WithSTEPPreviewCache(c.previews, scope)
	}
	dir, err := os.MkdirTemp("", "octoconv-cad-")
	if err != nil {
		return nil, nil, err
	}
	if previews.work != nil {
		previews.dir = dir
	} else {
		defer os.RemoveAll(dir)
	}
	inPath := filepath.Join(dir, "in."+from)
	outPath := filepath.Join(dir, "out."+to)
	if err := os.WriteFile(inPath, src, 0o600); err != nil {
		return nil, nil, err
	}
	if staged, ok := conv.(convert.StageConverter); ok {
		err = staged.ConvertWithStages(ctx, inPath, outPath, opts, sink)
	} else {
		err = conv.Convert(ctx, inPath, outPath, opts)
	}
	if err != nil {
		return nil, nil, err
	}
	primary, err := readLimitedJobFile(outPath, maxOut)
	if err != nil {
		return nil, nil, err
	}
	if previews.work != nil {
		if renderer, ok := convert.Default.LookupOp(convert.OperationRender, from, "png"); ok {
			previews.renderer = renderer
			previews.input = inPath
			previews.deadline, _ = ctx.Deadline()
		}
	}
	sidePath := convert.CADMeasurementsPath(outPath)
	info, statErr := os.Stat(sidePath)
	if os.IsNotExist(statErr) {
		return primary, nil, nil
	}
	if statErr != nil {
		return nil, nil, statErr
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("measurements")
	}
	measured, err := readLimitedJobFile(sidePath, maxOut)
	if err != nil {
		return nil, nil, err
	}
	return primary, measured, nil
}

func readLimitedJobFile(path string, maxOut int64) ([]byte, error) {
	f, _, err := convert.OpenJobFile(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	limit := int64(maxProtocolFileBytes)
	if maxOut > 0 && maxOut < limit {
		limit = maxOut
	}
	payload, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(payload)) > limit {
		return nil, errOutputTooLarge
	}
	return payload, nil
}

func (c *protocolClient) renewLoop(parent, attempt context.Context, cancelAttempt context.CancelCauseFunc, flag *stopFlag, asgn assignmentJSON, leaseUntil, deadline time.Time) {
	wait := renewEvery(c.leaseSeconds)
	if leaseCovers(leaseUntil, deadline) {
		wait = untilFire(leaseUntil)
	} else {
		wait = cappedWait(leaseUntil, wait)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case <-parent.Done():
			return
		case <-attempt.Done():
			return
		case <-timer.C:
			if parent.Err() != nil {
				return
			}
			if !leaseUntil.IsZero() && !time.Now().Before(leaseUntil) {
				c.stopAttempt(parent, cancelAttempt, flag, asgn, "lease_lost", errAttemptNotActive)
				return
			}
			if leaseCovers(leaseUntil, deadline) {
				timer.Reset(untilFire(leaseUntil))
				continue
			}
			next, ctrl, err := c.renewUntil(attempt, asgn, leaseUntil)
			if parent.Err() != nil {
				return
			}
			if !leaseUntil.IsZero() && !time.Now().Before(leaseUntil) {
				c.stopAttempt(parent, cancelAttempt, flag, asgn, "lease_lost", errAttemptNotActive)
				return
			}
			if attempt.Err() != nil {
				return
			}
			if errors.Is(err, errSessionClosed) {
				flag.claim("session_closed", errSessionClosed)
				cancelAttempt(errSessionClosed)
				return
			}
			if errors.Is(err, errAttemptNotActive) {
				c.stopAttempt(parent, cancelAttempt, flag, asgn, "lease_lost", errAttemptNotActive)
				return
			}
			if err != nil {
				timer.Reset(cappedWait(leaseUntil, renewEvery(c.leaseSeconds)))
				continue
			}
			if ctrl.Drain {
				c.mu.Lock()
				c.draining = true
				c.mu.Unlock()
			}
			if ctrl.Terminate {
				c.markTerminated()
				c.stopAttempt(parent, cancelAttempt, flag, asgn, "terminate", errors.New("terminate"))
				return
			}
			if containsID(ctrl.CancelAttemptIDs, asgn.AttemptID) {
				c.stopAttempt(parent, cancelAttempt, flag, asgn, "cancel", errors.New("cancel"))
				return
			}
			if !next.IsZero() {
				leaseUntil = next
				flag.mu.Lock()
				flag.previewLease = next
				flag.mu.Unlock()
			}
			if leaseCovers(leaseUntil, deadline) {
				timer.Reset(untilFire(leaseUntil))
				continue
			}
			timer.Reset(cappedWait(leaseUntil, renewEvery(c.leaseSeconds)))
		}
	}
}

func cappedWait(leaseUntil time.Time, interval time.Duration) time.Duration {
	if leaseUntil.IsZero() {
		return interval
	}
	remaining := time.Until(leaseUntil)
	if remaining < 0 {
		return 0
	}
	if interval < remaining {
		return interval
	}
	return remaining
}

func leaseCovers(leaseUntil, deadline time.Time) bool {
	return !deadline.IsZero() && !leaseUntil.IsZero() && !leaseUntil.Before(deadline)
}

func untilFire(at time.Time) time.Duration {
	d := time.Until(at)
	if d < 0 {
		return 0
	}
	return d
}

func renewEvery(seconds int) time.Duration {
	if seconds <= 0 {
		return time.Millisecond
	}
	half := time.Duration(seconds) * time.Second / 2
	if half <= 0 {
		return time.Millisecond
	}
	return half
}

func (c *protocolClient) stopAttempt(parent context.Context, cancelAttempt context.CancelCauseFunc, flag *stopFlag, asgn assignmentJSON, reason string, cause error) {
	if parent.Err() != nil {
		return
	}
	claimed := flag.claim(reason, cause)
	cancelAttempt(cause)
	if !claimed {
		return
	}
	_ = c.postStopped(parent, asgn, reason)
}

func (c *protocolClient) lostLease(ctx context.Context, flag *stopFlag, asgn assignmentJSON) error {
	if flag.outcome() == "lease_lost" || flag.outcome() == "terminate" || flag.outcome() == "cancel" {
		return nil
	}
	if flag.claim("lease_lost", errAttemptNotActive) {
		return c.postStopped(ctx, asgn, "lease_lost")
	}
	if errors.Is(flag.cause(), errSessionClosed) {
		return errSessionClosed
	}
	return nil
}

func (c *protocolClient) alreadyStopped(ctx context.Context, flag *stopFlag) (bool, error) {
	if errors.Is(flag.cause(), errSessionClosed) {
		return true, errSessionClosed
	}
	if flag.outcome() != "" && flag.outcome() != "complete" {
		return true, nil
	}
	if ctx.Err() != nil {
		return true, nil
	}
	return false, nil
}

type leaseResponseJSON struct {
	LeaseExpiresAt string      `json:"lease_expires_at"`
	Control        controlJSON `json:"control"`
}

func (c *protocolClient) renewUntil(attempt context.Context, asgn assignmentJSON, leaseUntil time.Time) (time.Time, controlJSON, error) {
	ctx := attempt
	if !leaseUntil.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(attempt, leaseUntil)
		defer cancel()
	}
	return c.renew(ctx, asgn)
}

func (c *protocolClient) renew(ctx context.Context, asgn assignmentJSON) (time.Time, controlJSON, error) {
	body := []byte(protocolVersionBody)
	raw, err := c.postCore(
		ctx,
		"/worker/v1/attempts/"+url.PathEscape(asgn.AttemptID)+"/lease",
		body,
		c.sessionToken,
		asgn.AttemptToken,
		false,
		0,
	)
	if err != nil {
		return time.Time{}, controlJSON{}, err
	}
	var lease leaseResponseJSON
	if err := json.Unmarshal(raw, &lease); err != nil {
		return time.Time{}, controlJSON{}, errors.New("lease")
	}
	when, err := time.Parse(time.RFC3339Nano, lease.LeaseExpiresAt)
	if err != nil {
		return time.Time{}, lease.Control, nil
	}
	return when, lease.Control, nil
}

type stageSink func(convert.StageUpdate)

func (s stageSink) Stage(u convert.StageUpdate) { s(u) }

type progressJSON struct {
	ProtocolVersion int    `json:"protocol_version"`
	Percent         *int   `json:"percent"` // Required null for stage-based CAD progress.
	Stage           string `json:"stage"`
	StageIndex      int    `json:"stage_index"`
	StageCount      int    `json:"stage_count"`
}

func (c *protocolClient) postStage(ctx context.Context, asgn assignmentJSON, u convert.StageUpdate) error {
	body, err := json.Marshal(progressJSON{ProtocolVersion: protocolVersion, Stage: u.Stage, StageIndex: u.Index, StageCount: u.Count})
	if err != nil {
		return err
	}
	path := "/worker/v1/attempts/" + url.PathEscape(asgn.AttemptID) + "/progress"
	send := func() error {
		_, err := c.postCore(ctx, path, body, c.sessionToken, asgn.AttemptToken, false, 0)
		return err
	}
	err = send()
	// A drawing can enter five or six stages inside the core's four-update
	// window. A 429 leaves the attempt active. Retry only that stage once.
	var status *statusError
	if !errors.As(err, &status) || status.status != http.StatusTooManyRequests || status.code != "rate_limited" {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second):
		return send()
	}
}

type failJSON struct {
	ProtocolVersion int    `json:"protocol_version"`
	EngineCode      string `json:"engine_code"`
	Message         string `json:"message"`
}

func protocolFailureCode(operation, code string) string {
	switch code {
	case "timeout", "engine_error", "invalid_options":
		return code
	case "cad_unreadable", "cad_too_complex", "cad_empty_result", "input_too_large":
		if operation == compareOperation || operation == repairOperation || operation == drawingOperation || operation == fingerprintOperation {
			return code
		}
	}
	return "engine_error"
}

func (c *protocolClient) fail(ctx context.Context, asgn assignmentJSON, code, message string) error {
	if ctx.Err() != nil {
		return nil
	}
	code = protocolFailureCode(c.operation, code)
	if message == "" {
		message = "conversion failed"
	}
	body, err := json.Marshal(failJSON{ProtocolVersion: protocolVersion, EngineCode: code, Message: message})
	if err != nil {
		return err
	}
	_, err = c.postCore(
		ctx,
		"/worker/v1/attempts/"+url.PathEscape(asgn.AttemptID)+"/fail",
		body,
		c.sessionToken,
		asgn.AttemptToken,
		false,
		terminalReportTimeout,
	)
	if errors.Is(err, errAttemptNotActive) || errors.Is(err, errSessionClosed) {
		return err
	}
	return err
}

type stoppedJSON struct {
	ProtocolVersion int    `json:"protocol_version"`
	Reason          string `json:"reason"`
}

func (c *protocolClient) postStopped(ctx context.Context, asgn assignmentJSON, reason string) error {
	if ctx.Err() != nil {
		return nil
	}
	notify, cancel := context.WithTimeout(ctx, stoppedNotifyTimeout)
	defer cancel()
	body, err := json.Marshal(stoppedJSON{ProtocolVersion: protocolVersion, Reason: reason})
	if err != nil {
		return err
	}
	_, err = c.postCore(
		notify,
		"/worker/v1/attempts/"+url.PathEscape(asgn.AttemptID)+"/stopped",
		body,
		c.sessionToken,
		asgn.AttemptToken,
		false,
		0,
	)
	if errors.Is(err, errAttemptNotActive) {
		return nil
	}
	return err
}

type completeJSON struct {
	Extensions      map[string]any `json:"extensions,omitempty"`
	ProtocolVersion int            `json:"protocol_version"`
	Artifacts       []artifactJSON `json:"artifacts"`
}

type artifactJSON struct {
	Role        string `json:"role"`
	Ordinal     int    `json:"ordinal"`
	Format      string `json:"format"`
	ContentType string `json:"content_type"`
	SHA256      string `json:"sha256"`
	ByteSize    int64  `json:"byte_size"`
}

func (c *protocolClient) getFile(ctx context.Context, href string) ([]byte, error) {
	if _, err := requireHTTPS(href); err != nil {
		return nil, err
	}
	return c.do(ctx, c.fileHTTP, http.MethodGet, href, nil, "", "", "", maxProtocolFileBytes)
}

func (c *protocolClient) putFile(ctx context.Context, href string, body []byte, contentType string) error {
	if _, err := requireHTTPS(href); err != nil {
		return err
	}
	_, err := c.do(ctx, c.fileHTTP, http.MethodPut, href, body, "", "", contentType, maxProtocolJSONBytes)
	return err
}

func (c *protocolClient) postCore(ctx context.Context, path string, body []byte, bearer, attempt string, retry bool, perTry time.Duration) ([]byte, error) {
	target, err := url.JoinPath(c.core.String(), strings.TrimPrefix(path, "/"))
	if err != nil {
		return nil, err
	}
	attempts := 1
	if retry {
		attempts = 2
	}
	var last error
	for try := 0; try < attempts; try++ {
		raw, err := func() ([]byte, error) {
			tryCtx := ctx
			if perTry > 0 {
				var cancel context.CancelFunc
				tryCtx, cancel = context.WithTimeout(ctx, perTry)
				defer cancel()
			}
			return c.do(tryCtx, c.coreHTTP, http.MethodPost, target, body, bearer, attempt, "", maxProtocolJSONBytes)
		}()
		if err == nil {
			return raw, nil
		}
		last = err
		if ctx.Err() != nil || errors.Is(err, errSessionClosed) || errors.Is(err, errAttemptNotActive) || errors.Is(err, errOriginRejected) {
			return nil, err
		}
		var status *statusError
		if errors.As(err, &status) {
			return nil, err
		}
	}
	return nil, last
}

type statusError struct {
	status int
	code   string
}

func (e *statusError) Error() string {
	if e.code != "" {
		return e.code
	}
	return fmt.Sprintf("status %d", e.status)
}

func (c *protocolClient) do(ctx context.Context, client *http.Client, method, rawURL string, body []byte, bearer, attempt, contentType string, limit int64) ([]byte, error) {
	if _, err := requireHTTPS(rawURL); err != nil {
		return nil, err
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return nil, err
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if attempt != "" {
		req.Header.Set("Octoconv-Attempt", attempt)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(payload)) > limit {
		return nil, errors.New("response too large")
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return payload, nil
	}
	code := wireCode(payload)
	if resp.StatusCode == http.StatusUnauthorized && code == "session_closed" {
		return nil, errSessionClosed
	}
	if resp.StatusCode == http.StatusConflict && code == "attempt_not_active" {
		return nil, errAttemptNotActive
	}
	return nil, &statusError{status: resp.StatusCode, code: code}
}

func requireHTTPS(raw string) (*url.URL, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return nil, errOriginRejected
	}
	return parsed, nil
}

func wireCode(payload []byte) string {
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return ""
	}
	return body.Code
}

func containsID(ids []string, id string) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

func oneLink(links []fileLinkJSON, role string) bool {
	return len(links) == 1 && links[0].Role == role && links[0].Ordinal == 0 && links[0].Href != ""
}

func scrubURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return scrubURL(urlErr.Err)
	}
	return err
}

func safeMessage(err error) string {
	err = scrubURL(err)
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if msg == "" {
		return "conversion failed"
	}
	if len(msg) > 400 {
		return msg[:400]
	}
	return msg
}

type stopFlag struct {
	previewLease time.Time
	mu           sync.Mutex
	reason       string
	err          error
}

func (s *stopFlag) claim(reason string, err error) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reason != "" || s.err != nil {
		return false
	}
	s.reason = reason
	s.err = err
	return true
}

func (s *stopFlag) outcome() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reason
}

func (s *stopFlag) cause() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}
