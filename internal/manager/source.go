package manager

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/script-hub-org/script-hub/internal/cache"
	"github.com/script-hub-org/script-hub/internal/types"
)

type ConditionalFetchFunc func(context.Context, string, map[string]string, io.Writer) (int, http.Header, error)
type sourceFlight struct {
	done   chan struct{}
	forced bool
	err    error
}
type refreshSourceKey struct{}

func closeBody(rd types.ResponseData) {
	if rd.File != nil {
		rd.File.Close()
	}
}
func copyBody(dst io.Writer, rd types.ResponseData) error {
	var r io.Reader = strings.NewReader(rd.Body)
	if rd.File != nil {
		r = rd.File.Reader()
	}
	_, err := io.Copy(dst, r)
	return err
}
func sourceKey(source string, headers map[string]string) string {
	canonical := map[string]string{}
	for k, v := range headers {
		canonical[http.CanonicalHeaderKey(k)] = v
	}
	b, _ := json.Marshal(struct {
		URL     string
		Headers map[string]string
	}{source, canonical})
	return "manager-source:v1:" + digest(string(b))
}

// Source bytes live only in the common disk cache. Locks merge requests across targets.
func (h *Handler) fetch(ctx context.Context, source string, headers map[string]string, dst io.Writer) (err error) {
	started := time.Now()
	if err := ctx.Err(); err != nil {
		return err
	}
	defer func() { h.stats.observe("fetch", time.Since(started)) }()
	key := sourceKey(source, headers)
	force, _ := ctx.Value(refreshSourceKey{}).(time.Time)
	guard, guarded := sourceGuardFromContext(ctx)
	if guarded {
		guard = h.bindSourceGuard(guard)
	}
	if hit, cerr := h.fetchCached(ctx, key, source, headers, force, guard, guarded, dst); hit {
		return cerr
	}
	h.sourceMu.Lock()
	if until := h.sourceFailures[key]; force.IsZero() && time.Now().Before(until) {
		h.sourceMu.Unlock()
		h.stats.sourceCooldownHits.Add(1)
		return h.guardOrError(ctx, guard, guarded, source, headers, dst, errSourceCoolingDown)
	}
	if h.cfg.Cache == nil {
		h.sourceMu.Unlock()
		err = h.fetchRaw(ctx, source, headers, dst)
		h.sourceMu.Lock()
		h.recordSourceResult(key, err)
		h.sourceMu.Unlock()
		return err
	}
	if done := h.sourceFlights[key]; done != nil {
		return h.waitSourceFlight(ctx, done, key, source, headers, force, guard, guarded, dst)
	}
	done := &sourceFlight{done: make(chan struct{}), forced: !force.IsZero()}
	h.sourceFlights[key] = done
	h.sourceMu.Unlock()
	defer func() {
		h.sourceMu.Lock()
		delete(h.sourceFlights, key)
		h.recordSourceResult(key, err)
		done.err = err
		close(done.done)
		h.sourceMu.Unlock()
	}()
	// A completed flight may have published between the initial lookup and locking.
	if hit, cerr := h.fetchCached(ctx, key, source, headers, force, guard, guarded, dst); hit {
		return cerr
	}
	old, hasOld := h.cfg.Cache.GetRetained(key)
	if hasOld {
		defer closeBody(old)
	}
	requestHeaders := sourceRequestHeaders(headers, old, hasOld)
	ws, err := h.cfg.Cache.Workspace(key)
	if err != nil {
		return err
	}
	defer ws.Close()
	f, err := ws.Create()
	if err != nil {
		return err
	}
	defer f.Close()
	h.stats.sourceMisses.Add(1)
	status := http.StatusOK
	responseHeaders := http.Header{}
	if h.cfg.FetchConditional != nil {
		status, responseHeaders, err = h.cfg.FetchConditional(ctx, source, requestHeaders, &budgetWriter{dst: f, left: h.cfg.SourceMaxBytes})
	} else {
		err = h.fetchRaw(ctx, source, requestHeaders, f)
	}
	if err != nil {
		h.stats.fetchErrors.Add(1)
		if ctx.Err() != nil {
			return h.guardOrError(ctx, guard, guarded, source, headers, dst, ctx.Err())
		}
		if errors.Is(err, cache.ErrCapacity) || errors.Is(err, cache.ErrUnavailable) {
			return err
		}
		if errors.Is(err, errSourceDataLimit) {
			return h.guardOrError(ctx, guard, guarded, source, headers, dst, errors.New("remote source failed or exceeded size limit"))
		}
		return errors.New("remote source failed or exceeded size limit")
	}
	metadata := map[string]string{"Validated-At": time.Now().UTC().Format(time.RFC3339Nano)}
	var rd types.ResponseData
	guardNodes := 0
	switch status {
	case http.StatusNotModified:
		if !hasOld {
			return h.guardOrError(ctx, guard, guarded, source, headers, dst, errors.New("source returned 304 without cached content"))
		}
		handled, nodes, err := h.checkGuardedUpdate(ctx, guard, guarded, source, headers, dst, old, "")
		if handled || err != nil {
			return err
		}
		guardNodes = nodes
		h.stats.notModified.Add(1)
		rd = old
		for _, k := range []string{"ETag", "Last-Modified", "Subscription-Userinfo"} {
			metadata[k] = old.Headers[k]
		}
	case http.StatusOK:
		rd = types.ResponseData{Status: 200, File: types.NewFileBody(f.File, 0, f.Size(), nil)}
		handled, nodes, err := h.checkGuardedUpdate(ctx, guard, guarded, source, headers, dst, rd, responseHeaders.Get("Content-Type"))
		if handled || err != nil {
			return err
		}
		guardNodes = nodes
	default:
		h.stats.fetchErrors.Add(1)
		return h.guardOrError(ctx, guard, guarded, source, headers, dst, errors.New("source HTTP failure: "+strconv.Itoa(status)))
	}
	for _, k := range []string{"ETag", "Last-Modified", "Subscription-Userinfo"} {
		if v := responseHeaders.Get(k); len(v) <= 4096 && v != "" {
			metadata[k] = v
		}
	}
	rd.Headers = metadata
	if err := h.cfg.Cache.SetLifetime(key, rd, h.cfg.CacheTTL, h.cfg.StaleTTL); err != nil {
		return err
	}
	if guarded {
		if err := h.saveGuard(guard, source, headers, rd, guardNodes); err != nil {
			return err
		}
	}
	recordSourceValidation(ctx, rd.Headers)
	fresh, ok := h.cfg.Cache.Get(key)
	if !ok {
		return cache.ErrUnavailable
	}
	defer closeBody(fresh)
	return copyBody(&budgetWriter{dst: dst, left: h.cfg.SourceMaxBytes}, fresh)
}

// finishSourceFlight 在共享源请求完成后优先复用新缓存或该资源的最后有效数据。
func (h *Handler) finishSourceFlight(ctx context.Context, key, source string, headers map[string]string, force time.Time, guard sourceGuardConfig, guarded bool, dst io.Writer) error {
	if hit, err := h.fetchCached(ctx, key, source, headers, force, guard, guarded, dst); hit {
		return err
	}
	return h.guardOrError(ctx, guard, guarded, source, headers, dst, errors.New("source refresh failed"))
}

var errSourceCoolingDown = errors.New("remote source is cooling down after a failure")
var errSourceDataLimit = errors.New("source data limit exceeded")

// Caller holds sourceMu. Only upstream failures cool down; local disk and cancellation do not.
func (h *Handler) recordSourceResult(key string, err error) {
	if err == nil {
		delete(h.sourceFailures, key)
		return
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, cache.ErrCapacity) || errors.Is(err, cache.ErrUnavailable) {
		return
	}
	now := time.Now()
	for k, until := range h.sourceFailures {
		if !now.Before(until) {
			delete(h.sourceFailures, k)
		}
	}
	if len(h.sourceFailures) >= 4096 {
		var oldest string
		var at time.Time
		for k, t := range h.sourceFailures {
			if oldest == "" || t.Before(at) {
				oldest = k
				at = t
			}
		}
		delete(h.sourceFailures, oldest)
	}
	h.sourceFailures[key] = now.Add(h.cfg.SourceRetryCooldown)
}
