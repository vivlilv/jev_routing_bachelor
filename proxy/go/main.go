package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"

	"github.com/joho/godotenv"
)

func main() {
	if err := godotenv.Load("../../.env"); err != nil {
		log.Fatal(err)
	}
	apiKey := os.Getenv("jev_api_key")
	http.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		handleOpenRouter(w, r, apiKey)
	})

	if err := http.ListenAndServe("127.0.0.1:9999", nil); err != nil {
		log.Fatal(err)
		os.Exit(1)
	}
}

func handleOpenRouter(w http.ResponseWriter, r *http.Request, jevApiKey string) {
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

	// 1. rewrite only "model" with JEV classification
	// here goes our JEV
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil || payload == nil {
		http.Error(w, "request body must be a JSON object", http.StatusBadRequest)
		return
	}

	var messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(payload["messages"], &messages); err != nil {
		log.Printf("decode messages: %v", err)
		http.Error(w, "invalid messages", http.StatusBadRequest)
		return
	}
	task := ""
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			task, _ = contentToText(messages[i].Content)
			break
		}
	}
	if task == "" {
		http.Error(w, "no user message found", http.StatusBadRequest)
		return
	}

	answer, err := classifyTask(r.Context(), jevApiKey, task)
	if err != nil {
		log.Printf("Jev classification failed: %v", err)
		http.Error(w, "classification failed", http.StatusBadGateway)
		return
	}
	log.Printf("Jev tier=%q confidence=%.2f", answer.Choice, answer.Confidence)
	// 2.1 - select the model
	model := selectModel(answer)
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
		"https://openrouter.ai/api/v1/chat/completions",
		bytes.NewReader(body),
	)
	if err != nil {
		log.Printf("create upstream request: %v", err)
		http.Error(w, "could not create upstream request", http.StatusInternalServerError)
		return
	}

	// 3. copy auth, set content type
	authorization := r.Header.Get("Authorization")
	if authorization == "" {
		http.Error(w, "authorization required", http.StatusUnauthorized)
		return
	}
	req.Header.Set("Authorization", authorization)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-OpenRouter-Metadata", "enabled") // optional for metadata

	// 4. send
	resp, err := http.DefaultClient.Do(req)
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
