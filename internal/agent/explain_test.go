package agent

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Wu-Wu/pve-real-memory/internal/config"
	"github.com/Wu-Wu/pve-real-memory/internal/httpc"
)

// captureStdout runs fn with os.Stdout redirected, returning what it
// printed (Explain writes to stdout like Once).
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()
	fn()
	w.Close()
	os.Stdout = old
	return <-done
}

func TestExplainHTTPEndpoint(t *testing.T) {
	a, _ := testAgent(t, `
overrideDir: "@OVR@"
sources:
  - vmid: 7
    method: http
    host: 10.0.5.23:1127
`)
	if err := a.store.Write(7, 3717472256); err != nil {
		t.Fatal(err)
	}
	a.HTTPFetch = func(o httpc.Options) (string, error) {
		if !strings.HasSuffix(o.URL, ":1127/meminfo") {
			t.Errorf("fetch url = %s", o.URL)
		}
		return `{"total":33552644096,"avail":29835171840}`, nil
	}
	var gotErr error
	out := captureStdout(t, func() { gotErr = a.Explain(7) })
	if gotErr != nil {
		t.Fatalf("Explain: %v\n%s", gotErr, out)
	}
	for _, want := range []string{
		"source:   explicit config (method=http os=",
		"target:   GET http://10.0.5.23:1127/meminfo",
		`raw:      {"total":33552644096,"avail":29835171840}`,
		"math:     total 33552644096 bytes",
		"used = total - avail = 3717472256 bytes",
		"value:    3717472256 bytes",
		"= 3717472256, written",
		"fresh (TTL 120s) — hook overrides mem",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestExplainQGALinuxTrace(t *testing.T) {
	a, _ := testAgent(t, `
overrideDir: "@OVR@"
sources:
  - vmid: 101
    method: qga
    os: linux
`)
	a.QGAExec = func(vmid int, path string, args []string) (string, error) {
		return "MemTotal:       16340224 kB\nMemFree:  100 kB\nMemAvailable:   8170112 kB\n", nil
	}
	var gotErr error
	out := captureStdout(t, func() { gotErr = a.Explain(101) })
	if gotErr != nil {
		t.Fatalf("Explain: %v\n%s", gotErr, out)
	}
	for _, want := range []string{
		"qga guest-exec cat /proc/meminfo",
		"MemTotal 16340224 kB",
		"MemAvailable 8170112 kB",
		"value:    8366194688 bytes",
		"override: none at",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestExplainFetchFailureShowsOverrideState(t *testing.T) {
	a, _ := testAgent(t, `
overrideDir: "@OVR@"
sources:
  - vmid: 202
    method: http
    host: h
`)
	if err := a.store.Write(202, 4242); err != nil {
		t.Fatal(err)
	}
	a.HTTPFetch = func(httpc.Options) (string, error) { return "", os.ErrDeadlineExceeded }
	var gotErr error
	out := captureStdout(t, func() { gotErr = a.Explain(202) })
	if gotErr == nil {
		t.Fatal("expected fetch error to surface")
	}
	for _, want := range []string{
		"fetch:    FAILED:",
		"= 4242, written",
		"fresh (TTL 120s) — hook overrides mem",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestExplainUnmonitoredVMID(t *testing.T) {
	a, _ := testAgent(t, `
overrideDir: "@OVR@"
sources:
  - vmid: 1
    method: http
    host: h
`)
	err := a.Explain(999)
	if err == nil || !strings.Contains(err.Error(), "not monitored") {
		t.Fatalf("expected 'not monitored', got %v", err)
	}
}

func TestExplainDisabledSource(t *testing.T) {
	a, _ := testAgent(t, `
overrideDir: "@OVR@"
sources:
  - vmid: 5
    method: http
    host: h
    enabled: false
`)
	err := a.Explain(5)
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("expected 'disabled', got %v", err)
	}
}

func TestRedactCred(t *testing.T) {
	for in, want := range map[string]string{
		"GET http://user:pass@10.0.5.1:1027/meminfo":    "GET http://***@10.0.5.1:1027/meminfo",
		"http fetch http://u:p@h/x: connection refused": "http fetch http://***@h/x: connection refused",
		// host:port without userinfo and ssh user@host (no scheme) must survive
		"http://10.0.5.1:1027/meminfo":             "http://10.0.5.1:1027/meminfo",
		"ssh root@10.0.5.1:22 — cat /proc/meminfo": "ssh root@10.0.5.1:22 — cat /proc/meminfo",
	} {
		if got := config.RedactCred(in); got != want {
			t.Errorf("RedactCred(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExplainRedactsCredentialURL(t *testing.T) {
	a, _ := testAgent(t, `
overrideDir: "@OVR@"
sources:
  - vmid: 9
    method: http
    url: http://collector:Sup3rS3cret@127.0.0.1:9/meminfo
`)
	a.HTTPFetch = func(httpc.Options) (string, error) {
		return "", os.ErrDeadlineExceeded
	}
	var gotErr error
	out := captureStdout(t, func() { gotErr = a.Explain(9) })
	if gotErr == nil {
		t.Fatal("expected fetch error")
	}
	joined := out + gotErr.Error()
	for _, leak := range []string{"Sup3rS3cret", "collector:"} {
		if strings.Contains(joined, leak) {
			t.Errorf("credential %q leaked into explain output:\n%s", leak, joined)
		}
	}
	if !strings.Contains(out, "http://***@127.0.0.1:9/meminfo") {
		t.Errorf("redacted url missing:\n%s", out)
	}
}
