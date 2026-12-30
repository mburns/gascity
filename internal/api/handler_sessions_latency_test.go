package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// barrier lets callers through once want of them have arrived, or the test
// gives up.
type barrier struct {
	want   int
	giveUp <-chan struct{}

	mu      sync.Mutex
	arrived int
	all     chan struct{}
}

func newBarrier(want int, giveUp <-chan struct{}) *barrier {
	return &barrier{want: want, giveUp: giveUp, all: make(chan struct{})}
}

func (b *barrier) wait() {
	b.mu.Lock()
	b.arrived++
	if b.arrived == b.want {
		close(b.all)
	}
	b.mu.Unlock()
	select {
	case <-b.all:
	case <-b.giveUp:
	}
}

func (b *barrier) passed() bool {
	select {
	case <-b.all:
		return true
	default:
		return false
	}
}

// sessionBarrierProvider holds the reads of the two row loops of GET /sessions
// until every session's is in flight: the last-activity read of the runtime
// overlay, then the liveness read of the response rows that follow it.
type sessionBarrierProvider struct {
	*runtime.Fake
	overlay, rows *barrier
}

func (p *sessionBarrierProvider) GetLastActivity(name string) (time.Time, error) {
	p.overlay.wait()
	return p.Fake.GetLastActivity(name)
}

func (p *sessionBarrierProvider) IsRunning(name string) bool {
	if p.overlay.passed() {
		p.rows.wait()
	}
	return p.Fake.IsRunning(name)
}

// TestSessionListObservesSessionsConcurrently guards GET /sessions on a remote
// runtime, where every provider read is a round trip: observing 7 sessions one
// after another took 20 to 28 s.
func TestSessionListObservesSessionsConcurrently(t *testing.T) {
	const sessions = 5
	fs := newSessionFakeState(t)
	want := make(map[string]bool, sessions)
	for i := range sessions {
		want[createTestSession(t, fs.cityBeadStore, fs.sp, fmt.Sprintf("Session %d", i)).ID] = true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sp := &sessionBarrierProvider{
		Fake:    fs.sp,
		overlay: newBarrier(sessions, ctx.Done()),
		rows:    newBarrier(sessions, ctx.Done()),
	}
	state := &sessionProviderOverrideState{fakeState: fs, provider: sp}
	h := newTestCityHandler(t, state)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", cityURL(state, "/sessions"), nil))

	if ctx.Err() != nil {
		t.Fatalf("GET /sessions did not observe its %d sessions concurrently (overlay %v, rows %v)", sessions, sp.overlay.passed(), sp.rows.passed())
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var resp struct {
		Items []sessionResponse `json:"items"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Items) != sessions {
		t.Fatalf("sessions = %d, want %d", len(resp.Items), sessions)
	}
	for _, item := range resp.Items {
		if !want[item.ID] || !item.Running {
			t.Errorf("session %q: known=%v running=%v, want both", item.ID, want[item.ID], item.Running)
		}
		delete(want, item.ID)
	}
}
