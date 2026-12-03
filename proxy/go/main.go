package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"log"
	"net/http"
	"os"

	"github.com/joho/godotenv"
)

// proxy holds everything the handler needs. The three fields that touch the
// outside world (classify, upstream, client) are injected so tests can swap in fakes.
type proxy struct {
	mode     routingMode
	store    *sessionStore
	classify func(ctx context.Context, task string) (jevAnswer, error)
	upstream string // OpenRouter chat completions URL
	client   *http.Client
}

func main() {
	mode := flag.String("mode", "adaptive", "routing mode: sticky | adaptive")
	flag.Parse()
	if *mode != string(modeSticky) && *mode != string(modeAdaptive) {
		log.Fatalf("unknown -mode %q", *mode)
	}
	if err := godotenv.Load("../../.env"); err != nil {
		log.Fatal(err)
	}

	jevKey := os.Getenv("jev_api_key")
	p := &proxy{
		mode:  routingMode(*mode),
		store: newSessionStore(),
		// closure captures jevKey, so the handler never sees the key
		classify: func(ctx context.Context, task string) (jevAnswer, error) {
			return classifyTask(ctx, jevKey, task)
		},
		upstream: "https://openrouter.ai/api/v1/chat/completions",
		client:   http.DefaultClient,
	}
	http.HandleFunc("/v1/chat/completions", p.handle)
	log.Printf("routing mode: %s", p.mode)
	if err := http.ListenAndServe("127.0.0.1:9999", nil); err != nil {
		log.Fatal(err)
		os.Exit(1)
	}
}

func (p *proxy) handle(w http.ResponseWriter, r *http.Request) {
	// Accepting Pi's request
	// 0. accept only POST req
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "could not read request body", http.StatusBadRequest)
		return
	}
	// 1. parse just enough of the body: we need "messages" to decide, and payload to rewrite "model"
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil || payload == nil {
		http.Error(w, "request body must be a JSON object", http.StatusBadRequest)
		return
	}
	var messages []chatMessage
	if err := json.Unmarshal(payload["messages"], &messages); err != nil {
		log.Printf("decode messages: %v", err)
		http.Error(w, "invalid messages", http.StatusBadRequest)
		return
	}

	// 2. decide: classify with JEV, or reuse this session's model
	sessionID := r.Header.Get("X-Session-Id")
	if sessionID == "" {
		// fail loudly: a silently unrouted request would corrupt thesis data
		http.Error(w, "missing X-Session-Id (enable sendSessionAffinityHeaders in Pi)", http.StatusBadRequest)
		return
	}
	// check auth before classifying, so a bad request never costs a JEV call
	authorization := r.Header.Get("Authorization")
	if authorization == "" {
		http.Error(w, "authorization required", http.StatusUnauthorized)
		return
	}
	if len(messages) == 0 {
		http.Error(w, "no messages", http.StatusBadRequest)
		return
	}

	lastRole := messages[len(messages)-1].Role
	model, known := p.store.get(sessionID)

	if !known || (p.mode == modeAdaptive && lastRole == "user") {
		task := lastUserTask(messages)
		if task == "" {
			http.Error(w, "no user message found", http.StatusBadRequest)
			return
		}
		answer, err := p.classify(r.Context(), task)
		if err != nil {
			log.Printf("Jev classification failed: %v", err)
			http.Error(w, "classification failed", http.StatusBadGateway)
			return
		}
		model = selectModel(answer)
		p.store.set(sessionID, model)
		log.Printf("session=%s mode=%s CLASSIFY tier=%q conf=%.2f -> %s",
			sessionID, p.mode, answer.Choice, answer.Confidence, model)
	} else {
		log.Printf("session=%s mode=%s REUSE role=%s -> %s", sessionID, p.mode, lastRole, model)
	}

	// rewrite "model" in the body
	modelJSON, err := json.Marshal(model)
	if err != nil {
		http.Error(w, "could not encode model", http.StatusInternalServerError)
		return
	}
	payload["model"] = json.RawMessage(modelJSON)
	body, err = json.Marshal(payload)
	if err != nil {
		log.Printf("marshal request: %v", err)
		http.Error(w, "could not prepare request", http.StatusInternalServerError)
		return
	}

	// 2. build the outbound request
	req, err := http.NewRequestWithContext(
		r.Context(),
		http.MethodPost,
		p.upstream,
		bytes.NewReader(body),
	)
	if err != nil {
		log.Printf("create upstream request: %v", err)
		http.Error(w, "could not create upstream request", http.StatusInternalServerError)
		return
	}

	// 3. copy auth, set content type
	req.Header.Set("Authorization", authorization)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-OpenRouter-Metadata", "enabled") // optional for metadata

	// 4. send
	resp, err := p.client.Do(req)
	if err != nil {
		log.Printf("upstream request: %v", err)
		http.Error(w, "upstream request failed", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	// generationID := resp.Header.Get("X-Generation-Id")
	// should be saved in sesh

	// 5. relay status + body
	if contentType := resp.Header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("X-Routed-Model", model) // for Pi to display chosen model
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		log.Printf("copy upstream response: %v", err)
	}
}
