package svc

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSourcesJSONStates(t *testing.T) {
	rows := []SourceRow{
		{VMID: 1, Name: "a", Target: "qga/linux", Enabled: true, HasFile: true, Age: 5 * time.Second, Running: true},
		{VMID: 2, Name: "b", Target: "http://10.0.0.1:1027/meminfo", Enabled: true, Running: true,
			HasFile: true, Age: 20 * time.Minute},
		{VMID: 3, Target: "qga/windows", Enabled: true, Running: false, HasFile: true, Age: 20 * time.Minute},
		{VMID: 4, Target: "ssh/linux 10.0.0.9", Enabled: false},
		{VMID: 5, Target: "qga/linux", Enabled: true, Running: false},
		{VMID: 6, Auto: true, Target: "qga/freebsd", Enabled: true, Running: true},
	}
	got := SourcesJSON(rows)
	want := []string{"fresh", "stale-running", "expired-stopped", "disabled", "no-override-stopped", "stale-running"}
	if len(got) != len(want) {
		t.Fatalf("rows lost: %d vs %d", len(got), len(want))
	}
	for i, w := range want {
		if got[i].State != w {
			t.Errorf("row %d: state %q want %q", got[i].VMID, got[i].State, w)
		}
	}
	// verdict text stays identical to the table's
	tbl := SourcesText(rows)
	for _, r := range got {
		if r.Verdict != "" && !strings.Contains(tbl, r.Verdict) {
			t.Errorf("row %d verdict drifted from table: %q", r.VMID, r.Verdict)
		}
	}
	if got[1].OverrideAgeSec != 1200 {
		t.Errorf("age seconds: %v", got[1].OverrideAgeSec)
	}
}

func TestSourcesJSONMarshalsAndKeepsEndpoints(t *testing.T) {
	out, err := json.Marshal(SourcesJSON([]SourceRow{
		{VMID: 781, Name: "helios", Target: "http://10.0.5.23:1127/meminfo", Enabled: true, HasFile: true, Age: time.Second},
	}))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{`"vmid":781`, `"name":"helios"`, `"state":"fresh"`, `"source":"http://10.0.5.23:1127/meminfo"`, `"hasOverride":true`} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in %s", want, s)
		}
	}
}
