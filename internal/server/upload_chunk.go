package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// A finite POST is fully consumed before a small JSON receipt is sent. This
// works through proxies that buffer requests or do not support SSE/full duplex.
func (s *PrivateAPIService) receiveUploadChunk(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	size, err := strconv.ParseInt(r.URL.Query().Get("chunkBytes"), 10, 64)
	if err != nil || size <= 0 || size > 4<<20 || r.ContentLength != size || r.URL.Query().Get("durationMs") != "" {
		writeHTTPError(s.store.logger, w, r, model.NewError(model.ErrorInvalidArgument, "invalid finite upload size", false))
		return
	}
	started := time.Now()
	received, err := io.Copy(io.Discard, io.LimitReader(r.Body, size+1))
	if err != nil || ctx.Err() != nil || received != size {
		writeHTTPError(s.store.logger, w, r, model.NewError(model.ErrorInvalidArgument, "upload body incomplete", true))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-FnCPN-Upload-Mode", "chunks-v1")
	_ = json.NewEncoder(w).Encode(model.SpeedTestStats{Bytes: received, TotalBytes: received, ElapsedMS: time.Since(started).Milliseconds()})
}
