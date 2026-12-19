package main

import (
	"context"
	"encoding/json"
	"net/url"
	"time"

	"github.com/tileforge/octoconv-worker-cad/internal/convert"
)

type previewSink struct {
	convert.StageSink
	send func(context.Context, []byte)
}

func (s previewSink) PublishPreview(ctx context.Context, png []byte) { s.send(ctx, png) }

// The optional preview is independent of the final artifact list and the
// four progress reports allowed per second.
func (c *protocolClient) postPreview(ctx context.Context, a assignmentJSON, png []byte) error {
	body, err := json.Marshal(struct {
		Version int    `json:"protocol_version"`
		PNG     []byte `json:"png"`
	}{protocolVersion, png})
	if err != nil {
		return err
	}
	_, err = c.postCore(ctx, "/worker/v1/attempts/"+url.PathEscape(a.AttemptID)+"/preview", body, c.sessionToken, a.AttemptToken, false, time.Second)
	return err
}
