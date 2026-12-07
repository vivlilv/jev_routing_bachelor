//go:build ignore

// Capture what the proxy sees when a tool call fails.
//
// Run alongside the real proxy (which listens on :9999):
//
//   go run capture.go
//
// Then point Pi at this capture layer instead of :9999:
//
//   models.json: "baseUrl": "http://127.0.0.1:9998/v1"
//
// Trigger a bash failure (e.g. ask Pi to run a command that fails) and an edit
// failure (e.g. ask Pi to edit a file that doesn't exist). The capture layer
// prints the request body it forwards to the proxy, with auth headers removed.
//
// Use Ctrl+C to stop.
//
// Does NOT change routing — every byte (except Authorization) passes through.

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	listenAddr  = "127.0.0.1:9998"
	upstreamURL = "http://127.0.0.1:9999/v1/chat/completions"
)

func main() {
	handler := &captureHandler{upstream: upstreamURL}
	log.Printf("capture proxy listening on %s, forwarding to %s", listenAddr, upstreamURL)
	log.Printf("Point Pi's models.json baseUrl to http://127.0.0.1:9998/v1")
	log.Printf("Then trigger a bash failure and an edit failure — bodies will print below.")
	log.Println()

	if err := http.ListenAndServe(listenAddr, handler); err != nil {
		log.Fatal(err)
		os.Exit(1)
	}
}

type captureHandler struct {
	upstream string
}

// messageBlock is a single content part in the messages array.
type messageBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

// capturedMessage is a simplified view of a chat message.
type capturedMessage struct {
	Role       string           `json:"role"`
	ToolName   string           `json:"tool_name,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	IsError    *bool            `json:"is_error,omitempty"`
	Text       string           `json:"text,omitempty"`
	ToolCalls  []map[string]any `json:"tool_calls,omitempty"`
}

func (h *captureHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// 1. Read the full request body
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "could not read request body", http.StatusBadRequest)
		return
	}

	// 2. Parse it to inspect tool results
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	// 3. Check if any tool result in this request has isError=true
	hasFailedTool := false
	if raw, ok := payload["messages"]; ok {
		var msgs []map[string]any
		if err := json.Unmarshal(raw, &msgs); err == nil {
			for _, msg := range msgs {
				role, _ := msg["role"].(string)
				if role == "tool" {
					if isErr, ok := msg["isError"]; ok {
						if b, isBool := isErr.(bool); isBool && b {
							hasFailedTool = true
							break
						}
					}
				}
			}
		}
	}

	// 4. If this request has a failed tool, dump a sanitised view
	if hasFailedTool {
		h.dumpRequest(body, r)
	}

	// 5. Forward to the real proxy (unchanged body, auth header preserved)
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, h.upstream, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	req.Header.Set("Authorization", r.Header.Get("Authorization"))
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		http.Error(w, "upstream unreachable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

func (h *captureHandler) dumpRequest(body []byte, r *http.Request) {
	ts := time.Now().Format("15:04:05.000")
	fmt.Println(strings.Repeat("─", 72))
	fmt.Printf("📦 CAPTURE at %s — request body with auth REMOVED\n", ts)
	fmt.Println(strings.Repeat("─", 72))

	// Parse the full body
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		fmt.Printf("  (parse error: %v)\n", err)
		return
	}

	// Show model (will be rewritten by the proxy, but shows what Pi sent)
	if raw, ok := payload["model"]; ok {
		var model string
		if json.Unmarshal(raw, &model) == nil {
			fmt.Printf("  model (as sent by Pi): %s\n", model)
		} else {
			fmt.Printf("  model (raw): %s\n", string(raw))
		}
	}

	// Show session ID from header
	if sid := r.Header.Get("X-Session-Id"); sid != "" {
		fmt.Printf("  X-Session-Id: %s\n", sid)
	}

	fmt.Println()
	fmt.Println("  messages:")

	if raw, ok := payload["messages"]; ok {
		var msgs []map[string]any
		if err := json.Unmarshal(raw, &msgs); err != nil {
			fmt.Printf("    (parse error: %v)\n", err)
			return
		}
		for i, msg := range msgs {
			role, _ := msg["role"].(string)
			content := msg["content"]

			// Check for tool result fields
			toolName, _ := msg["tool_name"].(string)
			toolCallID, _ := msg["tool_call_id"].(string)
			isError, _ := msg["isError"].(bool)

			// Check for tool_calls
			toolCalls, hasTC := msg["tool_calls"].([]any)

			fmt.Printf("    [%d] role: %s\n", i, role)

			if toolName != "" {
				fmt.Printf("        tool_name: %s\n", toolName)
			}
			if toolCallID != "" {
				fmt.Printf("        tool_call_id: %s\n", toolCallID)
			}
			if hasTC {
				fmt.Printf("        tool_calls: %d call(s)\n", len(toolCalls))
				for j, tc := range toolCalls {
					if tcMap, ok := tc.(map[string]any); ok {
						if fn, ok := tcMap["function"].(map[string]any); ok {
							name, _ := fn["name"].(string)
							args, _ := fn["arguments"].(string)
							fmt.Printf("          [%d] function: %s\n", j, name)
							// Truncate long arguments
							if len(args) > 200 {
								args = args[:200] + "..."
							}
							fmt.Printf("              arguments: %s\n", args)
						}
					}
				}
			}

			// Show isError prominently for tool failures
			if isError {
				fmt.Printf("    ⛔ isError: TRUE\n")
			}

			// Show content (truncated for readability)
			if content != nil {
				switch v := content.(type) {
				case string:
					h.printContent("content", v)
				case []any:
					fmt.Printf("        content: [array of %d block(s)]\n", len(v))
					for _, block := range v {
						if b, ok := block.(map[string]any); ok {
							bType, _ := b["type"].(string)
							bText, _ := b["text"].(string)
							fmt.Printf("          type: %s\n", bType)
							if bText != "" {
								h.printContent("text", bText)
							}
						}
					}
				default:
					if content != nil {
						raw, _ := json.Marshal(content)
						s := string(raw)
						if len(s) > 100 {
							s = s[:100] + "..."
						}
						fmt.Printf("        content: %s\n", s)
					}
				}
			}
			fmt.Println()
		}
	}
	fmt.Println(strings.Repeat("─", 72))
	fmt.Println()
}

func (h *captureHandler) printContent(label string, s string) {
	// Truncate long content for display
	maxLen := 300
	if len(s) > maxLen {
		fmt.Printf("        %s (%d chars, showing first %d):\n", label, len(s), maxLen)
		fmt.Printf("          %s\n", s[:maxLen])
		fmt.Printf("          ... (%d more chars)\n", len(s)-maxLen)
	} else if len(s) > 60 || strings.Contains(s, "\n") {
		fmt.Printf("        %s (%d chars):\n", label, len(s))
		for _, line := range strings.Split(s, "\n") {
			if len(line) > 200 {
				line = line[:200] + "..."
			}
			fmt.Printf("          %s\n", line)
		}
	} else {
		fmt.Printf("        %s: %s\n", label, s)
	}
}