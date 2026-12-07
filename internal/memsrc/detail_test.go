package memsrc

import (
	"strings"
	"testing"
)

func TestMeminfoJSONDetailBranches(t *testing.T) {
	v, comps, err := ParseMeminfoJSONDetail(`{"total":100,"avail":40}`)
	if err != nil || v != 60 || len(comps) != 3 || !strings.Contains(comps[2], "used = total - avail = 60") {
		t.Fatalf("total-avail branch: %d %v %v", v, comps, err)
	}
	v, comps, err = ParseMeminfoJSONDetail(`{"total":100,"avail":40,"used":7}`)
	if err != nil || v != 7 || len(comps) != 1 || !strings.Contains(comps[0], "endpoint-provided") {
		t.Fatalf("used-preferred branch: %d %v %v", v, comps, err)
	}
	v, comps, err = ParseMeminfoJSONDetail(`{"used":0}`)
	if err != nil || v != 0 || !strings.Contains(comps[0], "idle node") {
		t.Fatalf("idle branch: %d %v %v", v, comps, err)
	}
}

func TestLinuxDetailReportsInputs(t *testing.T) {
	v, comps, err := ParseLinuxMeminfoDetail("MemTotal:  1000 kB\nMemAvailable: 400 kB\n")
	if err != nil || v != 614400 {
		t.Fatalf("value: %d %v", v, err)
	}
	joined := strings.Join(comps, "\n")
	for _, want := range []string{"MemTotal 1000 kB", "MemAvailable 400 kB", "= 614400 bytes"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %q", want, joined)
		}
	}
}

func TestFreeBSDAndWindowsDetail(t *testing.T) {
	v, comps, err := ParseFreeBSDSysctlDetail("10 5 4096")
	if err != nil || v != 61440 || !strings.Contains(strings.Join(comps, " "), "(active + wired) * page_size = 61440") {
		t.Fatalf("freebsd: %d %v %v", v, comps, err)
	}
	v, comps, err = ParseWindowsCIMDetail(`{"TotalVisibleMemorySize":"2000","FreePhysicalMemory":"500"}`)
	if err != nil || v != 1536000 || !strings.Contains(strings.Join(comps, " "), "(total - free) * 1024 = 1536000") {
		t.Fatalf("windows: %d %v %v", v, comps, err)
	}
}
