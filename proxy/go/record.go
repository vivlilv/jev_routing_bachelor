package main

import (
	"log"
	"os"
	"path/filepath"
	"strconv"
)

// requestRecorder saves the request bodies Pi sent, so a benchmark can replay
// them later. Bodies hold the user's prompts; headers are never given to it.
type requestRecorder struct {
	dir string
}

// save writes body to <dir>/<sessionID>/<turn>.json. Failures are only logged:
// recording must never break a request. Safe on a nil recorder (recording off).
func (r *requestRecorder) save(sessionID string, turn int, body []byte) {
	if r == nil {
		return
	}
	// sessionID comes from a request header. IsLocal rejects "../x" and absolute
	// paths, Base rejects "a/b": together it can only name a folder inside dir.
	if !filepath.IsLocal(sessionID) || sessionID != filepath.Base(sessionID) || sessionID == "." {
		log.Printf("record: session id %q is not a safe folder name, not recorded", sessionID)
		return
	}
	folder := filepath.Join(r.dir, sessionID)
	if err := os.MkdirAll(folder, 0o700); err != nil { // 0700: owner only
		log.Printf("record: %v", err)
		return
	}
	// O_EXCL fails if the file exists. The turn counter restarts with the proxy,
	// and overwriting would silently mix two runs into one recording.
	f, err := os.OpenFile(filepath.Join(folder, strconv.Itoa(turn)+".json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		log.Printf("record: %v", err)
		return
	}
	defer f.Close()
	if _, err := f.Write(body); err != nil {
		log.Printf("record: %v", err)
	}
}
