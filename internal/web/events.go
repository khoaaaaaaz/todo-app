package web

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

const sseHeartbeatInterval = 25 * time.Second

// eventBroker phát thông báo trong bộ nhớ tới các trình duyệt đang mở trang /tasks qua SSE.
// Không tạo thêm truy vấn DB khi rảnh; chỉ phát tín hiệu khi có việc được thêm/sửa/xóa.
type eventBroker struct {
	mu      sync.Mutex
	clients map[chan struct{}]struct{}
	closed  bool
	done    chan struct{}
}

func newEventBroker() *eventBroker {
	return &eventBroker{
		clients: make(map[chan struct{}]struct{}),
		done:    make(chan struct{}),
	}
}

func (b *eventBroker) Subscribe() (ch chan struct{}, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, false
	}
	ch = make(chan struct{}, 1)
	b.clients[ch] = struct{}{}
	return ch, true
}

func (b *eventBroker) Unsubscribe(ch chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.clients, ch)
}

// Publish thông báo không chặn (non-blocking) tới mọi tab đang lắng nghe.
func (b *eventBroker) Publish() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	for ch := range b.clients {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Close đóng toàn bộ kết nối SSE đang mở để máy chủ tắt êm (Graceful Shutdown) ngay lập tức.
func (b *eventBroker) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	close(b.done)
	clear(b.clients)
}

func (s *Server) handleTaskEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Trình duyệt không hỗ trợ streaming.", http.StatusInternalServerError)
		return
	}

	// Gỡ WriteTimeout của http.Server riêng cho luồng SSE dài hạn (chuẩn Go 1.20+).
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	ch, ok := s.events.Subscribe()
	if !ok {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer s.events.Unsubscribe(ch)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// Gửi tín hiệu kết nối ban đầu để trình duyệt/proxy mở luồng ngay.
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	heartbeat := time.NewTicker(sseHeartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.events.done:
			return
		case <-ch:
			if _, err := fmt.Fprint(w, "event: tasks\ndata: updated\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
