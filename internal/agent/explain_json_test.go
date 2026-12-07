package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/Wu-Wu/pve-real-memory/internal/httpc"
)

func TestExplainJSONSuccess(t *testing.T) {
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
	a.HTTPFetch = func(httpc.Options) (string, error) {
		return `{"total":33552644096,"avail":29835171840}`, nil
	}
	var buf bytes.Buffer
	gotErr := a.ExplainJSON(&buf, 7)
	if gotErr != nil {
		t.Fatalf("ExplainJSON: %v", gotErr)
	}
	var rep ExplainReport
	if err := json.Unmarshal(buf.Bytes(), &rep); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, buf.String())
	}
	if rep.VMID != 7 || rep.Origin != "explicit" || rep.Method != "http" {
		t.Errorf("header: %+v", rep)
	}
	if rep.EndpointKind != "host" || rep.Endpoint != "10.0.5.23:1127" {
		t.Errorf("endpoint: %+v", rep)
	}
	if rep.Value != 3717472256 || rep.FetchError != "" || rep.Error != "" {
		t.Errorf("value/errors: %+v", rep)
	}
	if len(rep.Math) != 3 || !strings.Contains(rep.Math[2], "used = total - avail = 3717472256") {
		t.Errorf("math: %v", rep.Math)
	}
	if !rep.Override.Present || !rep.Override.Fresh || rep.Override.TTL != 120 {
		t.Errorf("override: %+v", rep.Override)
	}
}

func TestExplainJSONFetchFailureKeepsOverride(t *testing.T) {
	a, _ := testAgent(t, `
overrideDir: "@OVR@"
sources:
  - vmid: 9
    method: http
    url: http://collector:hunter2@127.0.0.1:9/meminfo
`)
	if err := a.store.Write(9, 4242); err != nil {
		t.Fatal(err)
	}
	a.HTTPFetch = func(httpc.Options) (string, error) { return "", os.ErrDeadlineExceeded }
	var buf bytes.Buffer
	err := a.ExplainJSON(&buf, 9)
	if err == nil {
		t.Fatal("expected error return for exit code")
	}
	var rep ExplainReport
	if uerr := json.Unmarshal(buf.Bytes(), &rep); uerr != nil {
		t.Fatalf("not valid JSON: %v\n%s", uerr, buf.String())
	}
	if rep.FetchError == "" {
		t.Errorf("fetchError missing: %s", buf.String())
	}
	if rep.Error != "" {
		t.Errorf("error must stay empty when a source exists (fetchError carries it): %q", rep.Error)
	}
	if !rep.Override.Present || rep.Override.Value != 4242 {
		t.Errorf("override state lost: %+v", rep.Override)
	}
	joined := strings.ToLower(buf.String() + err.Error())
	for _, leak := range []string{"hunter2", "collector:"} {
		if strings.Contains(joined, leak) {
			t.Errorf("credential %q leaked into JSON payload:\n%s", leak, buf.String())
		}
	}
}

func TestExplainJSONNotMonitored(t *testing.T) {
	a, _ := testAgent(t, `
overrideDir: "@OVR@"
sources:
  - vmid: 1
    method: http
    host: h
`)
	var buf bytes.Buffer
	err := a.ExplainJSON(&buf, 999)
	if err == nil {
		t.Fatal("expected error")
	}
	var rep ExplainReport
	if uerr := json.Unmarshal(buf.Bytes(), &rep); uerr != nil {
		t.Fatalf("not valid JSON: %v", uerr)
	}
	if rep.VMID != 999 || !strings.Contains(rep.Error, "not monitored") {
		t.Errorf("payload: %+v", rep)
	}
}
