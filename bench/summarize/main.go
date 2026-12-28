// summarize turns proxy request logs (bench/data/runs/<run>.jsonl) into a results
// table: one row per run, one row per scenario × arm. It works on any list of
// logs, so a batch can be summarized again later.
//
// Usage:
//
//	summarize [-out DIR] [-title TEXT] LOG.jsonl...
//	    writes DIR/summary.md and DIR/summary.json (without -out: Markdown to stdout)
//	summarize -cost LOG.jsonl...
//	    the summed cost of the logs (missing logs count as 0), for --max-cost
//	summarize -estimate -runs DIR SCENARIO:ARM...
//	    rough cost per run from earlier logs in DIR, for bench/run.sh's plan
//
// Scenario, arm and pass/fail come from <run>.meta.json next to the log
// (written by bench/run.sh). Without it they are read from the run id; such a
// run's status is "unknown".
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// logLine holds the fields of one proxy log line that the summary reads.
// Pointers stay nil when the log has null (the proxy writes null, never 0, for
// a value it did not get).
type logLine struct {
	SessionID        string   `json:"session_id"`
	Turn             int      `json:"turn"`
	LastRole         string   `json:"last_role"`
	Model            string   `json:"model"`
	Status           *int     `json:"status"`
	PromptTokens     *int     `json:"prompt_tokens"`
	CachedTokens     *int     `json:"cached_tokens"`
	CompletionTokens *int     `json:"completion_tokens"`
	Cost             *float64 `json:"cost"`
	UpstreamRetries  int      `json:"upstream_retries"`
	Switched         bool     `json:"switched"`
	Trigger          *string  `json:"trigger"`
	JevLatencyMs     *int64   `json:"jev_latency_ms"`
	JevMessageWords  *int     `json:"jev_message_words"` // set when two judges were asked
}

// meta is what bench/run.sh writes next to each log.
type meta struct {
	Run      string `json:"run"`
	Scenario string `json:"scenario"`
	Arm      string `json:"arm"`
	Repeat   int    `json:"repeat"`
	Status   string `json:"status"` // pass | fail | aborted
	Reason   string `json:"reason"` // why aborted or failed, may be empty
	Prompts  int    `json:"prompts"`
}

type runSummary struct {
	Run             string   `json:"run"`
	Scenario        string   `json:"scenario"`
	Arm             string   `json:"arm"`
	Status          string   `json:"status"`
	Reason          string   `json:"reason,omitempty"`
	Requests        int      `json:"requests"`
	UpstreamRetries int      `json:"upstream_retries"`
	Cost            float64  `json:"cost"`
	CostMissing     int      `json:"cost_missing"` // lines whose cost was null
	PromptTokens    int      `json:"prompt_tokens"`
	CachedTokens    int      `json:"cached_tokens"`
	CacheHitRate    *float64 `json:"cache_hit_rate"` // cached / prompt; null without prompt tokens
	Switches        int      `json:"switches"`
	Tiers           string   `json:"tiers"` // per user message, e.g. "L→S→LS"
	UserMessages    int      `json:"user_messages"`
	JevCalls        int      `json:"jev_calls"`
	JevLatencyMs    int64    `json:"jev_latency_ms"`
	Flags           []string `json:"flags"`

	completionTokens int // for the estimate
}

type groupSummary struct {
	Scenario       string   `json:"scenario"`
	Arm            string   `json:"arm"`
	Runs           int      `json:"runs"`
	Passed         int      `json:"passed"`
	Aborted        int      `json:"aborted"`
	PassRate       string   `json:"pass_rate"`       // "2/3": passes out of all runs
	MedianCost     *float64 `json:"median_cost"`     // over runs that were not aborted
	MedianSwitches *float64 `json:"median_switches"` // same runs
}

var arms = []string{"jev", "luna", "terra", "sol"}

// tierLetter maps a model to L / T / S.
var tierLetter = map[string]string{
	"openai/gpt-6-luna-pro":  "L",
	"openai/gpt-6.1-terra":   "T",
	"openai/gpt-6.2-sol-pro": "S",
}

// List prices, USD per 1M tokens (input, cached input, output), checked on
// OpenRouter 2026-12-08 (see PROJECT.md "Tiers"). Only for the rough estimate.
var priceByArm = map[string][3]float64{
	"luna":  {0.10, 0.01, 0.50},
	"terra": {1.00, 0.05, 5.00},
	"sol":   {2.00, 0.10, 10.00},
}

// parseRunID splits "<scenario>-<arm>-YYYYMMDD-HHMMSS". An id without an arm
// ("<scenario>-YYYYMMDD-HHMMSS") is from bench/setup.sh, which only ran the
// adaptive mode, so its arm is jev.
func parseRunID(id string) (scenario, arm string) {
	parts := strings.Split(id, "-")
	if len(parts) < 3 {
		return id, "?"
	}
	rest := parts[:len(parts)-2] // drop date and time
	if len(rest) > 1 && slices.Contains(arms, rest[len(rest)-1]) {
		return strings.Join(rest[:len(rest)-1], "-"), rest[len(rest)-1]
	}
	return strings.Join(rest, "-"), "jev"
}

func readLines(r io.Reader) ([]logLine, error) {
	var lines []logLine
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 16<<20), 16<<20) // a line holds the whole dossier
	n := 0
	for sc.Scan() {
		n++
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var l logLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		lines = append(lines, l)
	}
	return lines, sc.Err()
}

// summarizeRun computes one row from a run's log lines. m may be nil.
func summarizeRun(run string, lines []logLine, m *meta) runSummary {
	s := runSummary{Run: run, Status: "unknown", Requests: len(lines), Flags: []string{}}
	s.Scenario, s.Arm = parseRunID(run)
	if m != nil {
		s.Scenario, s.Arm, s.Status, s.Reason = m.Scenario, m.Arm, m.Status, m.Reason
	}

	var steps []string // distinct tiers in order, one entry per user message
	sessions := []string{}
	lastTurn := map[string]int{}
	gap := false
	bad := 0
	for _, l := range lines {
		s.UpstreamRetries += l.UpstreamRetries
		if l.Cost != nil {
			s.Cost += *l.Cost
		} else {
			s.CostMissing++
		}
		// cache hit rate only counts lines that report both numbers
		if l.PromptTokens != nil && l.CachedTokens != nil {
			s.PromptTokens += *l.PromptTokens
			s.CachedTokens += *l.CachedTokens
		}
		if l.CompletionTokens != nil {
			s.completionTokens += *l.CompletionTokens
		}
		if l.Switched {
			s.Switches++
		}
		if l.Trigger != nil {
			s.JevCalls++
			if l.JevMessageWords != nil {
				s.JevCalls++ // two judges: two calls
			}
		}
		if l.JevLatencyMs != nil {
			s.JevLatencyMs += *l.JevLatencyMs
		}
		if l.Status == nil || *l.Status != 200 {
			bad++
		}

		if !slices.Contains(sessions, l.SessionID) {
			sessions = append(sessions, l.SessionID)
		}
		if l.Turn != lastTurn[l.SessionID]+1 {
			gap = true
		}
		lastTurn[l.SessionID] = l.Turn

		letter := tierLetter[l.Model]
		if letter == "" {
			letter = "?"
		}
		if l.LastRole == "user" || len(steps) == 0 {
			if l.LastRole == "user" {
				s.UserMessages++
			}
			steps = append(steps, letter)
		} else if cur := steps[len(steps)-1]; !strings.HasSuffix(cur, letter) {
			steps[len(steps)-1] = cur + letter
		}
	}
	s.Tiers = strings.Join(steps, "→")
	if s.PromptTokens > 0 {
		r := float64(s.CachedTokens) / float64(s.PromptTokens)
		s.CacheHitRate = &r
	}

	// flags: anything that makes the run's numbers doubtful
	if len(lines) == 0 {
		s.Flags = append(s.Flags, "empty log")
	}
	if len(sessions) > 1 {
		s.Flags = append(s.Flags, fmt.Sprintf("%d session ids", len(sessions)))
	}
	if gap {
		s.Flags = append(s.Flags, "turn gap")
	}
	if m != nil && m.Prompts > 0 && s.UserMessages != m.Prompts && s.Status != "aborted" {
		s.Flags = append(s.Flags, fmt.Sprintf("%d of %d user messages", s.UserMessages, m.Prompts))
	}
	if bad > 0 {
		s.Flags = append(s.Flags, fmt.Sprintf("%d not 200", bad))
	}
	if s.CostMissing > 0 {
		s.Flags = append(s.Flags, fmt.Sprintf("%d without cost", s.CostMissing))
	}
	return s
}

// median of xs; nil when empty. With an even count, the mean of the middle two.
func median(xs []float64) *float64 {
	if len(xs) == 0 {
		return nil
	}
	ys := slices.Clone(xs)
	sort.Float64s(ys)
	m := ys[len(ys)/2]
	if len(ys)%2 == 0 {
		m = (ys[len(ys)/2-1] + ys[len(ys)/2]) / 2
	}
	return &m
}

// groupRuns makes one row per scenario × arm, in the order they first appear.
func groupRuns(runs []runSummary) []groupSummary {
	var out []groupSummary
	index := map[string]int{}
	costs := map[string][]float64{}
	switches := map[string][]float64{}
	for _, r := range runs {
		key := r.Scenario + "\x00" + r.Arm
		i, ok := index[key]
		if !ok {
			i = len(out)
			index[key] = i
			out = append(out, groupSummary{Scenario: r.Scenario, Arm: r.Arm})
		}
		g := &out[i]
		g.Runs++
		switch r.Status {
		case "pass":
			g.Passed++
		case "aborted":
			g.Aborted++
		}
		if r.Status != "aborted" {
			costs[key] = append(costs[key], r.Cost)
			switches[key] = append(switches[key], float64(r.Switches))
		}
	}
	for i := range out {
		key := out[i].Scenario + "\x00" + out[i].Arm
		out[i].PassRate = fmt.Sprintf("%d/%d", out[i].Passed, out[i].Runs)
		out[i].MedianCost = median(costs[key])
		out[i].MedianSwitches = median(switches[key])
	}
	return out
}

// loadRun reads a log and the meta file next to it (<run>.meta.json), if any.
func loadRun(path string) (runSummary, error) {
	run := strings.TrimSuffix(filepath.Base(path), ".jsonl")
	f, err := os.Open(path)
	if err != nil {
		return runSummary{}, err
	}
	defer f.Close()
	lines, err := readLines(f)
	if err != nil {
		return runSummary{}, fmt.Errorf("%s: %w", path, err)
	}
	var m *meta
	if b, err := os.ReadFile(strings.TrimSuffix(path, ".jsonl") + ".meta.json"); err == nil {
		m = &meta{}
		if err := json.Unmarshal(b, m); err != nil {
			return runSummary{}, fmt.Errorf("%s meta: %w", path, err)
		}
	}
	return summarizeRun(run, lines, m), nil
}

func money(x float64) string { return fmt.Sprintf("$%.4f", x) }

func optMoney(x *float64) string {
	if x == nil {
		return "–"
	}
	return money(*x)
}

func optNum(x *float64) string {
	if x == nil {
		return "–"
	}
	return strings.TrimSuffix(strings.TrimSuffix(fmt.Sprintf("%.1f", *x), "0"), ".")
}

func optPercent(x *float64) string {
	if x == nil {
		return "–"
	}
	return fmt.Sprintf("%.0f%%", *x*100)
}

func markdown(title string, runs []runSummary, groups []groupSummary) string {
	var b strings.Builder
	total := 0.0
	for _, r := range runs {
		total += r.Cost
	}
	fmt.Fprintf(&b, "# %s\n\n%d runs, total cost %s.\n\n", title, len(runs), money(total))

	b.WriteString("## By scenario × arm\n\n")
	b.WriteString("| Scenario | Arm | Pass rate | Aborted | Median cost | Median switches |\n|---|---|---|---|---|---|\n")
	for _, g := range groups {
		fmt.Fprintf(&b, "| %s | %s | %s | %d | %s | %s |\n", g.Scenario, g.Arm, g.PassRate, g.Aborted,
			optMoney(g.MedianCost), optNum(g.MedianSwitches))
	}

	b.WriteString("\n## Runs\n\n")
	b.WriteString("| Run | Scenario | Arm | Result | Requests | Upstream retries | Cost | Cache hit | Switches | Tiers per user message | JEV calls | JEV time | Flags |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, r := range runs {
		result := r.Status
		if r.Reason != "" {
			result += " (" + r.Reason + ")"
		}
		flags := strings.Join(r.Flags, ", ")
		if flags != "" {
			flags = "⚠ " + flags
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %d | %d | %s | %s | %d | %s | %d | %.1f s | %s |\n",
			r.Run, r.Scenario, r.Arm, result, r.Requests, r.UpstreamRetries, money(r.Cost), optPercent(r.CacheHitRate),
			r.Switches, r.Tiers, r.JevCalls, float64(r.JevLatencyMs)/1000, flags)
	}

	b.WriteString(`
## How to read this

- **Pass rate:** passes out of all runs, aborted ones included. Median cost and
  median switches leave aborted runs out (their cost stops early).
- **Cache hit:** cached prompt tokens / prompt tokens, over the whole run.
- **Tiers per user message:** L = Luna, T = Terra, S = Sol. One group per user
  message, joined by →; a group with several letters changed model inside its
  tool loop (e.g. ` + "`LS`" + `: started on Luna, moved to Sol).
- **JEV calls:** one per trigger, two on a user message (two judges).
  **JEV time** adds up the logged JEV latency.
- **Flags:** more than one session id or a turn gap means Pi did not continue the
  session, so the run is not comparable; also user messages missing, responses
  that were not 200, or lines without a cost.
`)
	return b.String()
}

// estimate prints a rough cost per run for each SCENARIO:ARM, from earlier logs.
// Measured: mean cost of earlier finished runs of the same scenario and arm.
// From tokens: for a fixed arm with no such run, the token counts of earlier runs
// of the scenario priced at that arm's list price. Otherwise unknown.
func estimate(w io.Writer, runsDir string, pairs []string, repeats int) error {
	logs, _ := filepath.Glob(filepath.Join(runsDir, "*.jsonl"))
	var done []runSummary
	for _, p := range logs {
		r, err := loadRun(p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "estimate: skipping %v\n", err)
			continue
		}
		if r.Status != "aborted" && r.Requests > 0 {
			done = append(done, r)
		}
	}
	total, unknown := 0.0, 0
	for _, pair := range pairs {
		scenario, arm, ok := strings.Cut(pair, ":")
		if !ok {
			return fmt.Errorf("want SCENARIO:ARM, got %q", pair)
		}
		var same, tokens []float64
		for _, r := range done {
			if r.Scenario != scenario {
				continue
			}
			if r.Arm == arm {
				same = append(same, r.Cost)
			}
			if p, fixed := priceByArm[arm]; fixed {
				uncached := float64(r.PromptTokens - r.CachedTokens)
				tokens = append(tokens, (uncached*p[0]+float64(r.CachedTokens)*p[1]+float64(r.completionTokens)*p[2])/1e6)
			}
		}
		switch {
		case len(same) > 0:
			c := mean(same)
			total += c * float64(repeats)
			fmt.Fprintf(w, "  %-20s %-6s %s per run (measured, mean of %d earlier runs)\n", scenario, arm, money(c), len(same))
		case len(tokens) > 0:
			c := mean(tokens)
			total += c * float64(repeats)
			fmt.Fprintf(w, "  %-20s %-6s %s per run (tokens of %d earlier runs at %s list price)\n", scenario, arm, money(c), len(tokens), arm)
		default:
			unknown += repeats
			fmt.Fprintf(w, "  %-20s %-6s unknown (no earlier run of this scenario)\n", scenario, arm)
		}
	}
	fmt.Fprintf(w, "  rough total: %s", money(total))
	if unknown > 0 {
		fmt.Fprintf(w, " + %d runs of unknown cost", unknown)
	}
	fmt.Fprintln(w)
	return nil
}

// totalCost sums the cost of every line of the logs. A log that does not exist
// yet (no request so far) counts as 0.
func totalCost(paths []string) (float64, error) {
	total := 0.0
	for _, p := range paths {
		f, err := os.Open(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return 0, err
		}
		lines, err := readLines(f)
		f.Close()
		if err != nil {
			return 0, fmt.Errorf("%s: %w", p, err)
		}
		for _, l := range lines {
			if l.Cost != nil {
				total += *l.Cost
			}
		}
	}
	return total, nil
}

func mean(xs []float64) float64 {
	sum := 0.0
	for _, x := range xs {
		sum += x
	}
	return sum / float64(len(xs))
}

func main() {
	out := flag.String("out", "", "write summary.md and summary.json to this folder (default: Markdown to stdout)")
	title := flag.String("title", "Benchmark results", "heading of summary.md")
	est := flag.Bool("estimate", false, "print a rough cost estimate for SCENARIO:ARM pairs instead")
	runsDir := flag.String("runs", "", "with -estimate: folder of earlier run logs")
	repeats := flag.Int("repeats", 1, "with -estimate: runs per pair")
	costOnly := flag.Bool("cost", false, "print only the summed cost of the logs")
	flag.Parse()

	if *costOnly {
		total, err := totalCost(flag.Args())
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("%.6f\n", total)
		return
	}

	if *est {
		if err := estimate(os.Stdout, *runsDir, flag.Args(), *repeats); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return
	}
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: summarize [-out DIR] LOG.jsonl...  |  summarize -estimate -runs DIR SCENARIO:ARM...")
		os.Exit(2)
	}
	var runs []runSummary
	for _, p := range flag.Args() {
		r, err := loadRun(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		runs = append(runs, r)
	}
	groups := groupRuns(runs)
	md := markdown(*title, runs, groups)
	if *out == "" {
		fmt.Print(md)
		return
	}
	js, _ := json.MarshalIndent(map[string]any{"runs": runs, "groups": groups}, "", "  ")
	if err := os.MkdirAll(*out, 0o700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for name, data := range map[string][]byte{"summary.md": []byte(md), "summary.json": append(js, '\n')} {
		if err := os.WriteFile(filepath.Join(*out, name), data, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	fmt.Println(filepath.Join(*out, "summary.md"))
}
