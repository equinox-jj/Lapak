package order

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/equinox-jj/Lapak/backend/internal/gen/openapi"
	"github.com/equinox-jj/Lapak/backend/internal/httpx"
)

const (
	// Each open stream runs one small query this often. Reading the history needs
	// no message broker and cannot miss a change.
	streamPoll = 2 * time.Second

	streamPing    = 15 * time.Second // keeps proxies from closing a quiet stream
	streamMaxAge  = 15 * time.Minute // as an access token, which is checked only at the start
	streamTimeout = 10 * time.Second // of one write

	maxStreams = 5 // of one user, on this process
)

// streamCounter counts the open streams of each user. The zero value is ready.
type streamCounter struct {
	mu   sync.Mutex
	open map[uuid.UUID]int
}

// add reports false when the user has too many. Otherwise remove must follow.
func (s *streamCounter) add(userID uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.open[userID] >= maxStreams {
		return false
	}

	if s.open == nil {
		s.open = map[uuid.UUID]int{}
	}

	s.open[userID]++
	return true
}

func (s *streamCounter) remove(userID uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.open[userID]--; s.open[userID] == 0 {
		delete(s.open, userID)
	}
}

func (h *Handler) StreamOrderEvents(c *gin.Context, id string, params openapi.StreamOrderEventsParams) {
	orderID, err := uuid.Parse(id)
	if err != nil {
		httpx.Fail(c, ErrOrderNotFound)
		return
	}

	ctx, userID := c.Request.Context(), httpx.CurrentIdentity(c).UserID
	if _, err := h.service.Order(ctx, Buyer(userID), orderID); err != nil {
		httpx.Fail(c, err)
		return
	}

	if !h.streams.add(userID) {
		httpx.Fail(c, errTooManyStreams)
		return
	}

	defer h.streams.remove(userID)

	var last int64
	if params.LastEventID != nil {
		last, _ = strconv.ParseInt(*params.LastEventID, 10, 64) // zero sends everything
	}

	// The server's read timeout would end the stream after 30 seconds.
	conn := http.NewResponseController(c.Writer)
	_ = conn.SetReadDeadline(time.Time{})

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Accel-Buffering", "no") // nginx would hold events back
	c.Status(http.StatusOK)

	send := func(text string) bool {
		_ = conn.SetWriteDeadline(time.Now().Add(streamTimeout))
		_, err := c.Writer.WriteString(text)
		return err == nil && conn.Flush() == nil
	}

	poll, ping, end := time.NewTicker(streamPoll), time.NewTicker(streamPing), time.NewTimer(streamMaxAge)
	defer poll.Stop()
	defer ping.Stop()
	defer end.Stop()

	if !send(": connected\n\n") {
		return
	}

	for {
		changes, err := h.service.ChangesAfter(ctx, userID, orderID, last)
		if err != nil {
			if ctx.Err() == nil {
				slog.ErrorContext(ctx, "order stream", "error", err, "traceId", httpx.TraceID(c))
			}

			return // the client connects again
		}

		for _, change := range changes {
			data, err := json.Marshal(changeBody(change))
			if err != nil || !send(fmt.Sprintf("id: %d\nevent: status\ndata: %s\n\n", change.ID, data)) {
				return
			}

			last = change.ID
		}

		select {
		case <-ctx.Done():
			return
		case <-h.stopping:
			return
		case <-end.C:
			return
		case <-ping.C:
			if !send(": ping\n\n") {
				return
			}
		case <-poll.C:
		}
	}
}
