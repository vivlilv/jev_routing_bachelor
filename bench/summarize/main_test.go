package main

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// The hand-made 3-line log: every number checked.
func TestSummarizeFixtureLog(t *testing.T) {
	r, err := loadRun("testdata/demo-jev-20261208-120000.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if r.Run != "demo-jev-20261208-120000" || r.Scenario != "demo" || r.Arm != "jev" || r.Status != "pass" {
		t.Errorf("identity: %+v", r)
	}
	if r.Requests != 3 {
		t.Errorf("requests = %d, want 3", r.Requests)
	}
	if !near(r.Cost, 0.005) || r.CostMissing != 1 { // 0.001 + 0.004, third line null
		t.Errorf("cost = %v (missing %d), want 0.005 (missing 1)", r.Cost, r.CostMissing)
	}
	if r.PromptTokens != 4100 || r.CachedTokens != 2400 {
		t.Errorf("tokens = %d/%d, want 2400/4100", r.CachedTokens, r.PromptTokens)
	}
	if r.CacheHitRate == nil || !near(*r.CacheHitRate, 2400.0/4100.0) {
		t.Errorf("cache hit rate = %v, want %v", r.CacheHitRate, 2400.0/4100.0)
	}
	if r.Switches != 1 {
		t.Errorf("switches = %d, want 1", r.Switches)
	}
	if r.Tiers != "LS→S" { // message 1 started on Luna, moved to Sol; message 2 on Sol
		t.Errorf("tiers = %q, want LS→S", r.Tiers)
	}
	if r.UserMessages != 2 {
		t.Errorf("user messages = %d, want 2", r.UserMessages)
	}
	if r.JevCalls != 4 { // first_request 1 + lease 1 + user_message 2 (two judges)
		t.Errorf("JEV calls = %d, want 4", r.JevCalls)
	}
	if r.JevLatencyMs != 750 {
		t.Errorf("JEV latency = %d, want 750", r.JevLatencyMs)
	}
	if !reflect.DeepEqual(r.Flags, []string{"1 without cost"}) {
		t.Errorf("flags = %q, want only the missing cost", r.Flags)
	}
}

// A second session id or a turn gap means Pi did not continue the session.
func TestSummarizeFlagsBrokenSession(t *testing.T) {
	ok := func(s string, turn int) logLine {
		st, c := 200, 0.1
		return logLine{SessionID: s, Turn: turn, LastRole: "user", Model: "openai/gpt-6.1-terra", Status: &st, Cost: &c}
	}
	two := summarizeRun("x-terra-20261208-120000", []logLine{ok("a", 1), ok("b", 1)}, nil)
	if !reflect.DeepEqual(two.Flags, []string{"2 session ids"}) {
		t.Errorf("two sessions: flags = %q", two.Flags)
	}
	gap := summarizeRun("x-terra-20261208-120000", []logLine{ok("a", 1), ok("a", 3)}, nil)
	if !reflect.DeepEqual(gap.Flags, []string{"turn gap"}) {
		t.Errorf("turn gap: flags = %q", gap.Flags)
	}
	restart := summarizeRun("x-terra-20261208-120000", []logLine{ok("a", 1), ok("a", 2), ok("a", 1)}, nil)
	if !reflect.DeepEqual(restart.Flags, []string{"turn gap"}) {
		t.Errorf("turns restart: flags = %q", restart.Flags)
	}
	missing := summarizeRun("x", []logLine{ok("a", 1)}, &meta{Status: "pass", Prompts: 3})
	if !reflect.DeepEqual(missing.Flags, []string{"1 of 3 user messages"}) {
		t.Errorf("missing messages: flags = %q", missing.Flags)
	}
	if two.Status != "unknown" || two.Scenario != "x" || two.Arm != "terra" || two.Tiers != "T→T" {
		t.Errorf("without meta: %+v", two)
	}
}

func TestGroupRuns(t *testing.T) {
	runs := []runSummary{
		{Scenario: "mixed", Arm: "jev", Status: "pass", Cost: 0.30, Switches: 4},
		{Scenario: "mixed", Arm: "jev", Status: "fail", Cost: 0.10, Switches: 2},
		{Scenario: "mixed", Arm: "jev", Status: "aborted", Cost: 0.90, Switches: 9},
		{Scenario: "mixed", Arm: "luna", Status: "pass", Cost: 0.02},
	}
	g := groupRuns(runs)
	if len(g) != 2 {
		t.Fatalf("%d groups, want 2", len(g))
	}
	jev := g[0]
	// aborted runs count in the pass rate but not in the medians: median of 0.10, 0.30
	if jev.PassRate != "1/3" || jev.Aborted != 1 || !near(*jev.MedianCost, 0.20) || !near(*jev.MedianSwitches, 3) {
		t.Errorf("jev group: %+v cost %v switches %v", jev, *jev.MedianCost, *jev.MedianSwitches)
	}
	if g[1].PassRate != "1/1" || !near(*g[1].MedianCost, 0.02) {
		t.Errorf("luna group: %+v", g[1])
	}
}

func TestMedian(t *testing.T) {
	if median(nil) != nil {
		t.Error("median of nothing should be nil")
	}
	if m := median([]float64{3, 1, 2}); *m != 2 {
		t.Errorf("odd: %v", *m)
	}
	if m := median([]float64{4, 1, 2, 3}); *m != 2.5 {
		t.Errorf("even: %v", *m)
	}
}

func TestParseRunID(t *testing.T) {
	for id, want := range map[string][2]string{
		"mixed-sol-20261208-120000":               {"mixed", "sol"},
		"plan-tools-summary-luna-20261208-120000": {"plan-tools-summary", "luna"},
		"failing-loop-jev-20261208-120000":        {"failing-loop", "jev"},
		"mixed-20261208-161327":                   {"mixed", "jev"}, // setup.sh: adaptive
		"plan-tools-summary-20261208-161327":      {"plan-tools-summary", "jev"},
	} {
		s, a := parseRunID(id)
		if s != want[0] || a != want[1] {
			t.Errorf("%s: got %s/%s, want %s/%s", id, s, a, want[0], want[1])
		}
	}
}

func TestEstimate(t *testing.T) {
	dir := t.TempDir()
	b, _ := os.ReadFile("testdata/demo-jev-20261208-120000.jsonl")
	os.WriteFile(filepath.Join(dir, "demo-jev-20261208-120000.jsonl"), b, 0o600)
	var out bytes.Buffer
	if err := estimate(&out, dir, []string{"demo:jev", "demo:sol", "other:jev"}, 3); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	// sol from tokens: uncached 1700×2 + cached 2400×0.1 + completion 170×10, per 1M
	sol := (1700*2.0 + 2400*0.1 + 170*10.0) / 1e6
	for _, want := range []string{
		"$0.0050 per run (measured",
		money(sol) + " per run (tokens of 1",
		"other                jev    unknown",
		"rough total: " + money(3*0.005+3*sol) + " + 3 runs of unknown cost",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("estimate output lacks %q:\n%s", want, s)
		}
	}
}

func TestWritesBothFiles(t *testing.T) {
	r, _ := loadRun("testdata/demo-jev-20261208-120000.jsonl")
	md := markdown("T", []runSummary{r}, groupRuns([]runSummary{r}))
	for _, want := range []string{"| demo | jev | 1/1 | 0 | $0.0050 | 1 |", "| LS→S | 4 | 0.8 s | ⚠ 1 without cost |", "59%"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
}

func TestTotalCost(t *testing.T) {
	got, err := totalCost([]string{"testdata/demo-jev-20261208-120000.jsonl", "testdata/not-there.jsonl"})
	if err != nil || !near(got, 0.005) {
		t.Errorf("totalCost = %v, %v; want 0.005", got, err)
	}
}
