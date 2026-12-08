package main

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// recordedFiles returns every file under dir as relative path -> content.
func recordedFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	// WalkDir calls the function once for every file and folder below dir.
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// One file per forwarded request, byte-for-byte the inbound body (so "model" is
// still Pi's), and no trace of the Authorization header.
func TestRecordRequestBodies(t *testing.T) {
	const secret = "sk-or-TEST-SECRET-123"
	p, _, up := newTestProxy(t, modeAdaptive, ansFollow)
	dir := t.TempDir()
	p.recorder = &requestRecorder{dir: dir}

	post := func(session, body string) {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("X-Session-Id", session)
		req.Header.Set("Authorization", "Bearer "+secret)
		p.handle(httptest.NewRecorder(), req)
	}
	// odd spacing and key order must survive: a re-encoded body would differ
	first := `{ "stream":true,  "model":"whatever-pi-picked","messages":` + msgsFirst + ` }`
	post("s1", first)
	post("s1", bodyWith(msgsToolTurn))
	post("s2", bodyWith(msgsFollowUp))
	post("s1", `not json`) // rejected before forwarding: no file

	want := map[string]string{
		"s1/1.json": first,
		"s1/2.json": bodyWith(msgsToolTurn),
		"s2/1.json": bodyWith(msgsFollowUp),
	}
	got := recordedFiles(t, dir)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("recorded files = %q, want %q", got, want)
	}
	for name, content := range got {
		if strings.Contains(name+content, secret) || strings.Contains(content, "Bearer") {
			t.Errorf("authorization value found in %s", name)
		}
	}
	if n := len(up.models()); n != len(want) {
		t.Errorf("forwarded %d requests, recorded %d", n, len(want))
	}
}

// A request that was forwarded but got no answer is logged, so it is recorded too.
func TestRecordUpstreamUnreachable(t *testing.T) {
	p, _, _ := newTestProxy(t, modeAdaptive, ansFollow)
	p.upstream = "http://127.0.0.1:1"
	dir := t.TempDir()
	p.recorder = &requestRecorder{dir: dir}
	send(t, p, "s1", bodyWith(msgsFirst))
	if got := recordedFiles(t, dir); got["s1/1.json"] != bodyWith(msgsFirst) {
		t.Errorf("recorded files = %q", got)
	}
}

// The session id is client input and must not escape the record folder, and an
// existing recording is never overwritten.
func TestRecorderRefusesUnsafeWrites(t *testing.T) {
	root := t.TempDir()
	r := &requestRecorder{dir: filepath.Join(root, "rec")}
	for _, id := range []string{"", ".", "..", "../out", "a/b", "/abs"} {
		r.save(id, 1, []byte("x"))
	}
	r.save("ok", 1, []byte("first"))
	r.save("ok", 1, []byte("second"))

	var names []string
	got := recordedFiles(t, root)
	for name := range got {
		names = append(names, name)
	}
	sort.Strings(names)
	if !reflect.DeepEqual(names, []string{"rec/ok/1.json"}) || got["rec/ok/1.json"] != "first" {
		t.Errorf("files = %q", got)
	}
}
