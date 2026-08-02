package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCleanSpeedtestErrorJSON(t *testing.T) {
	raw := `{"type":"log","timestamp":"2026-08-02T13:40:23Z","message":"Error: [0] Timeout occurred in connect.","level":"error"}`
	got := cleanSpeedtestError(raw)
	want := "Không thể kết nối máy chủ (timeout)"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if strings.Contains(got, "{") {
		t.Fatalf("JSON leaked into user-facing error: %q", got)
	}
}

func TestSimplifySponsor(t *testing.T) {
	cases := map[string]string{
		"CMHK Mobile Service":        "CMHK Mobile",
		"Rakuten Mobile, Inc":        "Rakuten Mobile",
		"WebNX Inc.":                 "WebNX",
		"PT. Indonesia Comnets Plus": "Indonesia Comnets Plus",
		"FPT Telecom":                "FPT Telecom",
	}
	for input, want := range cases {
		if got := simplifySponsor(input); got != want {
			t.Errorf("simplifySponsor(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestFormatDurationVI(t *testing.T) {
	if got, want := formatDurationVI(3*time.Minute+49*time.Second), "3 phút 49 giây"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestPrintTableUsesTreeAndFriendlyError(t *testing.T) {
	original := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer

	results := []Result{
		{
			Target:        Target{Name: "Hong Kong"},
			Candidate:     Candidate{ID: 32155, Name: "Hong Kong", Sponsor: "CMHK Mobile Service"},
			ActualName:    "Hong Kong",
			ActualSponsor: "CMHK Mobile Service",
			RawError:      `{"type":"log","message":"Error: [0] Timeout occurred in connect."}`,
			Err:           errors.New("Không thể kết nối máy chủ (timeout)"),
		},
	}
	printTable(results, false, false)
	_ = writer.Close()
	os.Stdout = original

	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	text := string(output)
	if !strings.Contains(text, "└─ CMHK Mobile") {
		t.Fatalf("tree sponsor missing: %s", text)
	}
	if strings.Contains(text, `{"type":"log"`) {
		t.Fatalf("raw JSON leaked: %s", text)
	}
	if !strings.Contains(text, "Không thể kết nối máy chủ (timeout)") {
		t.Fatalf("friendly error missing: %s", text)
	}
}

func TestCleanSpeedtestErrorRateLimit(t *testing.T) {
	for _, raw := range []string{
		"[error] Limit reached:",
		"Speedtest CLI. Too many requests received.",
	} {
		if got := cleanSpeedtestError(raw); got != rateLimitMessage {
			t.Fatalf("cleanSpeedtestError(%q) = %q, want %q", raw, got, rateLimitMessage)
		}
	}
}

func TestProbeServerWithoutHostDoesNotRunSpeedtest(t *testing.T) {
	if err := probeServer(Candidate{ID: 123}, time.Second); err != nil {
		t.Fatalf("hostless fallback probe should defer to real test: %v", err)
	}
}

func TestRunSelfUpdateFromOverrideURL(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root because production update requires root")
	}
	marker := filepath.Join(t.TempDir(), "updated")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "#!/usr/bin/env bash\nprintf 'ok' > %q\n", marker)
	}))
	defer server.Close()

	t.Setenv("H2_INSTALLER_URL", server.URL)
	if err := runSelfUpdate(); err != nil {
		t.Fatalf("runSelfUpdate() error: %v", err)
	}
	content, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("update script did not run: %v", err)
	}
	if string(content) != "ok" {
		t.Fatalf("unexpected marker content: %q", content)
	}
}

func TestRunSequentialUsesCacheBeforeDiscovery(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "speedtest")
	script := `#!/usr/bin/env bash
for arg in "$@"; do
  if [[ "$arg" == "--selection-details" ]]; then
    echo 'Idle Latency: 1.00 ms'
    sleep 1
    exit 0
  fi
  if [[ "$arg" == "--format=json" ]]; then
    cat <<'JSON'
{"ping":{"jitter":0.1,"latency":1.2},"download":{"bandwidth":125000000},"upload":{"bandwidth":62500000},"packetLoss":0,"server":{"id":123,"name":"Ha Noi","country":"Vietnam","sponsor":"Viettel IDC"},"result":{"url":"https://example.invalid/result"}}
JSON
    exit 0
  fi
done
exit 1
`
	if err := os.WriteFile(binary, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}

	targets := []Target{{Name: "Viettel Việt Nam"}}
	cache := ServerCache{Version: 1, Servers: map[string]CacheEntry{
		"Viettel Việt Nam": {ID: 123, Name: "Ha Noi", Sponsor: "Viettel IDC"},
	}}
	// discovery=nil is intentional: a successful cache probe must not touch discovery.
	results := runSequential(binary, targets, nil, cache, filepath.Join(dir, "cache.json"), true, false, false, 3*time.Second, 3*time.Second, 0, io.Discard)
	if len(results) != 1 || results[0].Err != nil {
		t.Fatalf("unexpected results: %+v", results)
	}
	if results[0].Candidate.Source != "cache" {
		t.Fatalf("expected cached candidate, got %q", results[0].Candidate.Source)
	}
}

func TestPrintTableCollapsesRateLimitErrors(t *testing.T) {
	original := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer

	results := []Result{
		{
			Target:    Target{Name: "Viettel Việt Nam"},
			Candidate: Candidate{Name: "Hue", Sponsor: "Viettel IDC"},
			Err:       errors.New(rateLimitMessage),
		},
		{
			Target:    Target{Name: "FPT Việt Nam"},
			Candidate: Candidate{Name: "Da Nang", Sponsor: "FPT Telecom"},
			Skipped:   true,
			Err:       errors.New(rateLimitMessage),
		},
		{
			Target:    Target{Name: "Singapore"},
			Candidate: Candidate{Name: "Singapore", Sponsor: "Indonesia Comnets Plus"},
			Skipped:   true,
			Err:       errors.New(rateLimitMessage),
		},
	}
	printTable(results, false, false)
	_ = writer.Close()
	os.Stdout = original

	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	text := string(output)
	if got := strings.Count(text, "Ookla đang giới hạn tạm thời"); got != 1 {
		t.Fatalf("rate-limit message count = %d, want 1:\n%s", got, text)
	}
	if !strings.Contains(text, "2 bài còn lại đã được bỏ qua") {
		t.Fatalf("collapsed rate-limit summary missing: %s", text)
	}
	if strings.Contains(text, "└─ Viettel Việt Nam:") || strings.Contains(text, "└─ FPT Việt Nam:") {
		t.Fatalf("per-target rate-limit details were not suppressed: %s", text)
	}
}
