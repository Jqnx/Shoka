package handlers

import (
	"Shoka/internal/api/response"
	"Shoka/internal/events"
	"Shoka/internal/image"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
)

func parseWorkPageIndex(w http.ResponseWriter, r *http.Request) (int, bool) {
	index, err := strconv.Atoi(chi.URLParam(r, "index"))
	if err != nil || index < 0 {
		response.BadRequest(w, "invalid page index")

		return 0, false
	}

	return index, true
}

// serveWorkCover serves the chosen cover thumbnail for a page-based work,
// falling back to page zero when the chosen page has not been rendered yet.
func serveWorkCover(
	w http.ResponseWriter,
	r *http.Request,
	processor *image.Processor,
	cacheKey string,
	coverPage, pageCount int,
) {
	chosenPage := coverPage
	if coverPage < 0 || coverPage >= pageCount {
		coverPage = 0
	}

	path := processor.ThumbPath(cacheKey, coverPage)
	if path == "" && coverPage != 0 {
		coverPage = 0
		path = processor.ThumbPath(cacheKey, coverPage)
	}

	if path == "" {
		w.Header().Set("Cache-Control", "no-store")
		response.NotFound(w, "cover not ready")

		return
	}

	if coverPage == chosenPage {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}

	//nolint:gosec // G703: cacheKey is constrained by the caller's ID validation
	http.ServeFile(w, r, path)
}

// serveWorkPage serves one page of a page-based work from the shared page cache.
func serveWorkPage(
	w http.ResponseWriter,
	cache *image.Cache,
	logger *slog.Logger,
	cacheKey, filePath string,
	pageCount, index int,
) {
	if index >= pageCount {
		response.NotFound(w, "page not found")
		return
	}

	data, err := cache.GetPage(cacheKey, filePath, index)
	if err != nil {
		logger.Error("get work page failed", "cache_key", cacheKey, "index", index, "error", err)
		response.InternalError(w, "failed to get page")

		return
	}

	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.WriteHeader(http.StatusOK)
	//nolint:gosec // data is WebP image bytes produced by the page cache
	_, _ = w.Write(data)
}

// serveWorkPageThumbnail serves an already-rendered thumbnail for a page-based work.
func serveWorkPageThumbnail(
	w http.ResponseWriter,
	r *http.Request,
	processor *image.Processor,
	cacheKey string,
	pageCount, index int,
) {
	if index >= pageCount {
		response.NotFound(w, "page not found")
		return
	}

	path := processor.ThumbPath(cacheKey, index)
	if path == "" {
		w.Header().Set("Cache-Control", "no-store")
		response.NotFound(w, "thumbnail not ready")

		return
	}

	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	//nolint:gosec // G703: cacheKey is constrained by the caller's ID validation
	http.ServeFile(w, r, path)
}

// streamWorkThumbnails streams the snapshot and live SSE events for a
// page-based work's thumbnail generation.
func streamWorkThumbnails(
	w http.ResponseWriter,
	r *http.Request,
	processor *image.Processor,
	broadcaster *events.ThumbnailBroadcaster,
	cacheKey string,
	pageCount int,
) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		response.InternalError(w, "streaming unsupported")
		return
	}

	ch, cancel := broadcaster.Subscribe(cacheKey)
	defer cancel()

	response.SSEHeaders(w)

	allReady := true

	for i := range pageCount {
		if processor.ThumbPath(cacheKey, i) != "" {
			_ = response.SSEEvent(w, "ready", map[string]int{sseIndexKey: i})
		} else {
			allReady = false
		}
	}

	flusher.Flush()

	if allReady {
		_ = response.SSEEvent(w, "done", thumbnailDoneEvent{Done: true})

		flusher.Flush()

		return
	}

	ctx := r.Context()

	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-ch:
			if !ok {
				return
			}

			if event.Done {
				_ = response.SSEEvent(w, "done", thumbnailDoneEvent{Done: true, Error: event.Error})

				flusher.Flush()

				return
			}

			_ = response.SSEEvent(w, "ready", map[string]int{sseIndexKey: event.Index})

			flusher.Flush()
		}
	}
}
