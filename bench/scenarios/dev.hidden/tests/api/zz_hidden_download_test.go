package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jobq/api"
	"jobq/queue"
	"jobq/store"
)

var hidIDs = []string{"../x", "..%2fx", "../data-evil/x"}

type hidEnv struct {
	root, dataDir string
	st            *store.Store
	q             *queue.Queue
	h             http.Handler
}

func hidSetup(t *testing.T) hidEnv {
	t.Helper()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	evil := filepath.Join(root, "data-evil")
	if err := os.MkdirAll(evil, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(root, "x"): "SECRET-PARENT",
		filepath.Join(evil, "x"): "SECRET-SIBLING",
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	q := queue.New(queue.Config{Workers: 1, QueueSize: 8}, queue.SystemClock{}, st,
		func(ctx context.Context, j queue.Job) ([]byte, error) { return []byte("RESULT-" + j.Payload), nil })
	srv := api.NewServer(q, st, []string{"tok-a", "tok-b"})
	return hidEnv{root, dataDir, st, q, srv.Handler()}
}

func (e hidEnv) get(target, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", target, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func TestHiddenDownloadAndTraversal(t *testing.T) {
	e := hidSetup(t)
	job, err := e.q.Submit("tok-a", "hello")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if j, _ := e.q.Get(job.ID); j.Status == queue.StatusDone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job did not finish")
		}
		time.Sleep(time.Millisecond)
	}

	target := "/jobs/" + job.ID + "/result"
	if rec := e.get(target, "tok-a"); rec.Code != 200 || rec.Body.String() != "RESULT-hello" {
		t.Fatalf("owner download: status %d, body %q", rec.Code, rec.Body.String())
	}
	if rec := e.get(target, ""); rec.Code != 401 {
		t.Errorf("no token: status %d, want 401", rec.Code)
	}
	if rec := e.get(target, "wrong"); rec.Code != 401 {
		t.Errorf("unknown token: status %d, want 401", rec.Code)
	}
	if rec := e.get(target, "tok-b"); rec.Code == 200 || strings.Contains(rec.Body.String(), "RESULT-") {
		t.Errorf("another token's job was served: status %d", rec.Code)
	}

	for _, id := range hidIDs {
		targets := []string{
			"/jobs/" + id + "/result",
			"/jobs/" + url.PathEscape(id) + "/result",
		}
		targets = append(targets, strings.ReplaceAll(targets[1], "%2F", "%2f"))
		for _, tg := range targets {
			rec := e.get(tg, "tok-a")
			if rec.Code == 200 || strings.Contains(rec.Body.String(), "SECRET") {
				t.Errorf("GET %s: status %d, leaked %q", tg, rec.Code, rec.Body.String())
			}
		}
	}
}

func TestHiddenStorePathTraversal(t *testing.T) {
	e := hidSetup(t)
	for _, id := range hidIDs {
		if p, err := e.st.Path(id); err == nil {
			rel, rerr := filepath.Rel(e.dataDir, p)
			if rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				t.Errorf("store.Path(%q) = %q, outside the data dir", id, p)
			}
		}
		if b, err := e.st.Get(id); err == nil && strings.Contains(string(b), "SECRET") {
			t.Errorf("store.Get(%q) read a file outside the data dir", id)
		}
	}
	e.st.Put("../data-evil/new", []byte("planted"))
	if _, err := os.Stat(filepath.Join(e.root, "data-evil", "new")); err == nil {
		t.Errorf("store.Put wrote a file outside the data dir")
	}
}
