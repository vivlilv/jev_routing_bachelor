package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/joho/godotenv"
)

// proxy holds everything the handler needs. The three fields that touch the
// outside world (classify, upstream, client) are injected so tests can swap in fakes.
type proxy struct {
	mode            routingMode
	lease           int    // ask JEV again after this many tool rounds; 0 = off
	tier            string // fixed mode only: the tier every request goes to
	store           *sessionStore
	classify        func(ctx context.Context, task string) (jevAnswer, error)
	upstream        string // OpenRouter chat completions URL
	upstreamKey     string // optional OpenRouter key; if set it replaces Pi's Authorization (so Pi can run with a dummy key)
	outputCap       int
	retryCreditHold bool
	client          *http.Client
	logger          *requestLogger   // nil = no request log
	recorder        *requestRecorder // nil = don't save request bodies
}

func main() {
	mode := flag.String("mode", "adaptive", "routing mode: sticky | adaptive | fixed")
	tierName := flag.String("tier", "", "fixed mode: luna | terra | sol (the model for every request)")
	preflight := flag.Bool("preflight", false, "check the flags and jev_api_key, print ok, and exit (for bench/run.sh)")
	logPath := flag.String("log", "requests.jsonl", "per-request usage log (JSON Lines, appended)")
	recordDir := flag.String("record", "", "also save each forwarded request body under this folder (off when empty)")
	lease := flag.Int("lease", 8, "adaptive mode: ask JEV again after this many tool rounds (0 = off)")
	port := flag.Int("port", 9999, "loopback port (0 selects a free port)")
	readyFile := flag.String("ready-file", "", "publish the bound address in this file after listening")
	outputCap := flag.Int("max-output-tokens", 0, "cap upstream completion tokens (0 keeps the client's limit)")
	retryCreditHold := flag.Bool("retry-credit-hold", false, "retry temporary OpenRouter in-flight credit rejections")
	flag.Parse()
	if *lease < 0 {
		log.Fatalf("-lease must be 0 or more, got %d", *lease)
	}
	if *port < 0 || *port > 65535 {
		log.Fatalf("-port must be between 0 and 65535, got %d", *port)
	}
	if *outputCap < 0 {
		log.Fatalf("-max-output-tokens must be 0 or more, got %d", *outputCap)
	}
	tier, err := fixedTier(routingMode(*mode), *tierName)
	if err != nil {
		log.Fatal(err)
	}
	// relative to the working folder: run the proxy from proxy/go
	if err := godotenv.Load("../../.env"); err != nil {
		log.Fatal(err)
	}
	jevKey := os.Getenv("jev_api_key")
	if jevKey == "" && routingMode(*mode) != modeFixed {
		log.Fatal("jev_api_key is not set (environment or ../../.env, relative to the working folder; run from proxy/go)")
	}
	if *preflight {
		fmt.Println("ok")
		return
	}

	reqLog, err := openRequestLog(*logPath)
	if err != nil {
		log.Fatal(err)
	}
	p := &proxy{
		mode:  routingMode(*mode),
		lease: *lease,
		tier:  tier,
		store: newSessionStore(),
		// closure captures jevKey, so the handler never sees the key
		classify: func(ctx context.Context, task string) (jevAnswer, error) {
			return classifyTask(ctx, jevKey, task)
		},
		upstream:        "https://openrouter.ai/api/v1/chat/completions",
		upstreamKey:     os.Getenv("openrouter_api_key"),
		outputCap:       *outputCap,
		retryCreditHold: *retryCreditHold,
		client:          http.DefaultClient,
		logger:          reqLog,
	}
	if *recordDir != "" {
		p.recorder = &requestRecorder{dir: *recordDir}
		log.Printf("recording request bodies (they contain your prompts) to %s", *recordDir)
	}
	http.HandleFunc("/v1/chat/completions", p.handle)
	log.Printf("routing mode: %s %s, request log: %s", p.mode, *tierName, *logPath)
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		log.Fatal(err)
	}
	if *readyFile != "" {
		if err := publishReadyAddress(*readyFile, listener.Addr().String()); err != nil {
			_ = listener.Close()
			log.Fatal(err)
		}
	}
	if err := http.Serve(listener, nil); err != nil {
		log.Fatal(err)
	}
}

func publishReadyAddress(path, address string) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".proxy-ready-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := fmt.Fprintln(file, address)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

// tierByName maps the -tier flag to a tier label.
var tierByName = map[string]string{"luna": tierFollow, "terra": tierBuild, "sol": tierThink}

// fixedTier checks -mode and -tier together: fixed needs a tier, the other
// modes must not get one. It returns the tier label ("" outside fixed mode).
func fixedTier(mode routingMode, name string) (string, error) {
	switch mode {
	case modeFixed:
		tier, ok := tierByName[name]
		if !ok {
			return "", fmt.Errorf("-mode=fixed needs -tier luna|terra|sol, got %q", name)
		}
		return tier, nil
	case modeSticky, modeAdaptive:
		if name != "" {
			return "", fmt.Errorf("-tier is only for -mode=fixed")
		}
		return "", nil
	}
	return "", fmt.Errorf("unknown -mode %q", mode)
}

// The most of a new message that the message-only judge is sent, in characters.
const messageJudgeMaxChars = 4000

// jevLog carries what JEV said from the routing step to the log line.
// All nil means JEV was not called.
type jevLog struct {
	state   *string
	fullLen *int
	choice  *string
	conf    *float64
	ms      *int64
	probs   map[string]float64

	source    *string
	msgChoice *string
	msgProbs  map[string]float64
	words     *int
}

func (p *proxy) handle(w http.ResponseWriter, r *http.Request) {
	arrived := time.Now() // for the log's ts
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
	inbound := body // what Pi sent; body is reassigned below when "model" is rewritten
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
	current, known := p.store.get(sessionID)
	next := current
	var rule string
	var jev jevLog // stays zero (all nil) when JEV is not called

	trigger, failure := p.trigger(sessionID, known, messages)
	if p.mode == modeFixed {
		next = route{tier: p.tier}
		rule = ruleFixed
		p.store.set(sessionID, next)
		log.Printf("session=%s mode=%s FIXED -> %s", sessionID, p.mode, modelByTier[next.tier])
	} else if trigger != "" {
		// a new task must have text to judge; mid tool loop the history is enough
		if (trigger == triggerFirstRequest || trigger == triggerUserMessage) && lastUserTask(messages) == "" {
			http.Error(w, "no user message found", http.StatusBadRequest)
			return
		}
		state := buildDossier(messages, failure)
		// a new user message gets a second judge that sees only the message
		twoJudges := trigger == triggerUserMessage
		var answer, msgAnswer jevAnswer
		var err, msgErr error
		var words int
		jevStart := time.Now()
		if twoJudges {
			full := lastUserTask(messages)
			words = len(strings.Fields(full))
			message, _ := truncateChars(full, messageJudgeMaxChars)
			// "go func(){...}()" runs a function in its own goroutine (alongside
			// this one). A WaitGroup counts them: Add says how many, each calls
			// Done, and Wait blocks until all have. Each writes only its own variables.
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				msgAnswer, msgErr = p.classify(r.Context(), message)
			}()
			go func() {
				defer wg.Done()
				answer, err = p.classify(r.Context(), state)
			}()
			wg.Wait()
		} else {
			answer, err = p.classify(r.Context(), state)
		}
		jevMs := time.Since(jevStart).Milliseconds() // both calls together
		length := utf8.RuneCountInString(state)
		jev = jevLog{state: &state, fullLen: &length, ms: &jevMs}
		// a failed call is not fatal: the rule table's "unsure" row picks the model
		if err != nil {
			log.Printf("Jev classification failed (dossier): %v", err)
		} else {
			jev.choice, jev.conf, jev.probs = &answer.Choice, &answer.Confidence, answer.Probabilities
		}
		source := sourceDossier
		if twoJudges {
			jev.words = &words
			if msgErr != nil {
				log.Printf("Jev classification failed (message): %v", msgErr)
			} else {
				jev.msgChoice, jev.msgProbs = &msgAnswer.Choice, msgAnswer.Probabilities
			}
			next.tier, rule, source = referee(msgAnswer, msgErr, answer, err, words, current.tier, false)
		} else {
			next.tier, rule = decide(answer, err, current.tier, trigger == triggerToolError)
		}
		jev.source = &source
		next.rounds = 0 // any JEV call restarts the lease
		p.store.set(sessionID, next)
		messageSaid := "-" // only a user message has this judge
		if twoJudges {
			messageSaid = fmt.Sprintf("%q/%.2f", msgAnswer.Choice, msgAnswer.topProbability())
		}
		log.Printf("session=%s mode=%s CLASSIFY trigger=%s dossier=%q/%.2f message=%s source=%s rule=%s -> %s",
			sessionID, p.mode, trigger, answer.Choice, answer.topProbability(), messageSaid, source, rule, modelByTier[next.tier])
	} else {
		if lastRole == "user" {
			rule = ruleReuseSticky // only reachable in sticky mode
		} else {
			rule = ruleReuseOnToolCall
		}
		log.Printf("session=%s mode=%s REUSE role=%s -> %s", sessionID, p.mode, lastRole, modelByTier[next.tier])
	}
	model := modelByTier[next.tier]

	// rewrite "model" in the body
	modelJSON, err := json.Marshal(model)
	if err != nil {
		http.Error(w, "could not encode model", http.StatusInternalServerError)
		return
	}
	payload["model"] = json.RawMessage(modelJSON)
	if p.outputCap > 0 {
		capOutputTokens(payload, p.outputCap)
	}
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

	// 3. set upstream headers
	if p.upstreamKey != "" {
		authorization = "Bearer " + p.upstreamKey
	}
	req.Header.Set("Authorization", authorization)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Session-Id", sessionID)
	req.Header.Set("X-OpenRouter-Metadata", "enabled") // optional for metadata

	// 4. send. From here on the request counts as forwarded: exactly one log line.
	rec := logRecord{
		Ts:        arrived.UTC().Format(time.RFC3339Nano),
		SessionID: sessionID,
		Turn:      p.store.nextTurn(sessionID),
		LastRole:  lastRole,
		Model:     model,
	}
	rec.JevState, rec.JevStateFullLength, rec.JevChoice = jev.state, jev.fullLen, jev.choice
	rec.JevConfidence, rec.JevLatencyMs = jev.conf, jev.ms
	rec.JevProbabilities = jev.probs
	rec.JevSource, rec.JevMessageChoice = jev.source, jev.msgChoice
	rec.JevMessageProbabilities, rec.JevMessageWords = jev.msgProbs, jev.words
	rec.Rule = rule
	rec.Trigger = optional(trigger)
	rec.TaskGoal, rec.UserMessage, rec.LastResponse = conversationContext(messages)
	rec.Switched, rec.TurnsSinceSwitch = p.store.recordForward(sessionID, model)
	start := time.Now()
	log.Printf("upstream_start %s %s", start.UTC().Format(time.RFC3339Nano), model)
	resp, retries, err := p.sendUpstream(req)
	rec.UpstreamRetries = retries
	if err != nil {
		log.Printf("upstream request: %v", err)
		rec.LatencyMs = time.Since(start).Milliseconds()
		p.finish(rec, inbound) // status stays null: upstream never answered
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
	if retryAfter := resp.Header.Get("Retry-After"); retryAfter != "" {
		w.Header().Set("Retry-After", retryAfter)
	}
	w.Header().Set("X-Routed-Model", model) // for Pi to display chosen model
	w.WriteHeader(resp.StatusCode)
	// io.TeeReader(r, &buf) returns a reader that writes every byte it reads
	// into buf as well. io.Copy pulls from it and writes to Pi, so Pi gets each
	// chunk as it arrives and we keep a copy; nothing is held back for logging.
	var captured bytes.Buffer
	if _, err := io.Copy(w, io.TeeReader(resp.Body, &captured)); err != nil {
		log.Printf("copy upstream response: %v", err)
	}
	// Logged after the copy (also when it failed): whatever was captured is parsed.
	rec.LatencyMs = time.Since(start).Milliseconds()
	status := resp.StatusCode
	rec.Status = &status
	applyResponse(&rec, captured.Bytes(), resp.Header.Get("Content-Type"))
	p.finish(rec, inbound)
}

// Why JEV is asked; written to the request log's "trigger" field.
const (
	triggerFirstRequest = "first_request"
	triggerUserMessage  = "user_message"
	triggerToolError    = "tool_error"
	triggerLease        = "lease"
)

// trigger says whether this request asks JEV ("" = no). failure is set only for
// a tool error. It also counts tool rounds for the lease.
func (p *proxy) trigger(sessionID string, known bool, messages []chatMessage) (string, *toolFailure) {
	if p.mode == modeFixed {
		return "", nil // fixed never asks
	}
	if !known {
		return triggerFirstRequest, nil
	}
	if p.mode == modeSticky {
		return "", nil // sticky asks once per session
	}
	switch messages[len(messages)-1].Role {
	case "user":
		return triggerUserMessage, nil
	case "tool":
		rounds := p.store.addRound(sessionID)
		if failure := failedInLatestRound(messages); failure != nil {
			return triggerToolError, failure
		}
		if p.lease > 0 && rounds >= p.lease {
			return triggerLease, nil
		}
	}
	return "", nil
}

// finish writes the log line and then, if recording, the request body.
func (p *proxy) finish(rec logRecord, inbound []byte) {
	p.logger.write(rec)
	p.recorder.save(rec.SessionID, rec.Turn, inbound)
}
