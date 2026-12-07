package agent

import (
	"bytes"
	"log/slog"
	"os"
	"testing"

	"github.com/Wu-Wu/pve-real-memory/internal/httpc"
)

// explain's report is the output: daemon chatter (auto-discovery INFO
// lines and friends) must stay out of both stderr and stdout.
func TestExplainSilencesDaemonLogs(t *testing.T) {
	a, _ := testAgent(t, `
logLevel: info
overrideDir: "@OVR@"
sources:
  - vmid: 7
    method: http
    host: 10.0.5.23:1127
`)
	a.lv = &slog.LevelVar{}
	a.lv.Set(slog.LevelInfo)
	a.Log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: a.lv}))
	a.HTTPFetch = func(httpc.Options) (string, error) {
		return `{"total":100,"avail":40}`, nil
	}

	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() { buf.ReadFrom(r); close(done) }()
	jerr := a.ExplainJSON(&bytes.Buffer{}, 7)
	var terr error
	out := captureStdout(t, func() { terr = a.Explain(7) })
	if len(out) == 0 {
		t.Error("text explain printed nothing to stdout")
	}
	os.Stderr = old
	w.Close()
	<-done
	if jerr != nil || terr != nil {
		t.Fatalf("explain failed: %v / %v", jerr, terr)
	}
	if out := buf.String(); out != "" {
		t.Errorf("explain leaked daemon logs to stderr:\n%s", out)
	}
	if a.lv.Level() != slog.LevelError {
		t.Errorf("level after explain: %v, want Error", a.lv.Level())
	}
}
