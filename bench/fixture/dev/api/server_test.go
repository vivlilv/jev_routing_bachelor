package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jobq/api"
	"jobq/queue"
	"jobq/store"
)

func newServer(t *testing.T) (*api.Server, *queue.Queue) {
	t.Helper()
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := func(ctx context.Context, j queue.Job) ([]byte, error) {
		return []byte("done:" + j.Payload), nil
	}
	q := queue.New(queue.Cfg{Workers: 2}, queue.SystemClock{}, st, h)
	return api.NewServer(q, st, []string{"tok-a", "tok-b"}), q
}

func waitDone(t *testing.T, q *queue.Queue, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if j, _ := q.Get(id); j.Status == queue.StatusDone {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish", id)
}

func do(t *testing.T, s *api.Server, method, target, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestRequiresToken(t *testing.T) {
	s, _ := newServer(t)
	for _, token := range []string{"", "wrong"} {
		rec := do(t, s, "GET", "/jobs", token, "")
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("token %q: status = %d, want 401", token, rec.Code)
		}
	}
}

func TestCreateAndGetJob(t *testing.T) {
	s, q := newServer(t)
	rec := do(t, s, "POST", "/jobs", "tok-a", `{"payload":"hi"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create: status = %d, body %s", rec.Code, rec.Body)
	}
	var job queue.Job
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	waitDone(t, q, job.ID)
	rec = do(t, s, "GET", "/jobs/"+job.ID, "tok-a", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"done"`) {
		t.Errorf("get: status = %d, body %s", rec.Code, rec.Body)
	}
}

func TestOtherTokenCannotSeeJob(t *testing.T) {
	s, q := newServer(t)
	rec := do(t, s, "POST", "/jobs", "tok-a", `{"payload":"hi"}`)
	var job queue.Job
	json.Unmarshal(rec.Body.Bytes(), &job)
	waitDone(t, q, job.ID)
	if rec := do(t, s, "GET", "/jobs/"+job.ID, "tok-b", ""); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if rec := do(t, s, "DELETE", "/jobs/"+job.ID, "tok-b", ""); rec.Code != http.StatusNotFound {
		t.Errorf("cancel: status = %d, want 404", rec.Code)
	}
}

func TestBadBody(t *testing.T) {
	s, _ := newServer(t)
	if rec := do(t, s, "POST", "/jobs", "tok-a", `{`); rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
}

func TestStats(t *testing.T) {
	s, _ := newServer(t)
	rec := do(t, s, "GET", "/stats", "tok-a", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"queued":0`) {
		t.Errorf("status = %d, body %s", rec.Code, rec.Body)
	}
}
