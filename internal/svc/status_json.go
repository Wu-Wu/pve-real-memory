package svc

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Wu-Wu/pve-real-memory/internal/config"
	"github.com/Wu-Wu/pve-real-memory/internal/paths"
)

// classify decides one row's verdict. It returns a machine-stable
// state enum (for --json consumers: alerting, dashboards) and the
// human verdict rendered in the table. The classification is a pure
// function of the row so that SourcesText and SourcesJSON can never
// disagree.
func classify(r SourceRow) (state string, verdict string) {
	ttl := config.PatchTTLSeconds
	switch {
	case !r.Enabled:
		return "disabled", "disabled by config"
	case r.HasFile && r.Age <= time.Duration(ttl)*time.Second:
		return "fresh", "fresh — hook overrides mem"
	case r.Running:
		return "stale-running", fmt.Sprintf(
			"STALE: hook ignores it, PVE value shown. VM is running — fetch is failing; see: journalctl -u %s | grep vmid=%d",
			paths.ServiceName, r.VMID)
	default:
		if r.HasFile {
			return "expired-stopped", "expired — VM stopped: PVE value (0) shown, normal"
		}
		return "no-override-stopped", "no override — VM stopped: normal"
	}
}

// SourceJSON is the wire shape of one verdict row.
type SourceJSON struct {
	VMID           int     `json:"vmid"`
	Name           string  `json:"name"`
	Auto           bool    `json:"auto"`
	Source         string  `json:"source"`
	Enabled        bool    `json:"enabled"`
	HasOverride    bool    `json:"hasOverride"`
	OverrideAgeSec float64 `json:"overrideAgeSeconds"`
	Running        bool    `json:"running"`
	State          string  `json:"state"`
	Verdict        string  `json:"verdict"`
}

func SourcesJSON(rows []SourceRow) []SourceJSON {
	out := make([]SourceJSON, 0, len(rows))
	for _, r := range rows {
		state, verdict := classify(r)
		j := SourceJSON{
			VMID:    int(r.VMID),
			Name:    r.Name,
			Auto:    r.Auto,
			Source:  r.Target,
			Enabled: r.Enabled,
			Running: r.Running,
			State:   state, Verdict: verdict,
		}
		if r.HasFile {
			j.HasOverride = true
			j.OverrideAgeSec = r.Age.Round(time.Second).Seconds()
		}
		out = append(out, j)
	}
	return out
}

// StatusReport is everything `status` prints, assembled once so the
// text and JSON renderings cannot drift apart.
type StatusReport struct {
	Version          string       `json:"version"`
	Patch            string       `json:"patch"`
	ServiceInstalled bool         `json:"serviceInstalled"`
	ServiceActive    string       `json:"serviceActive,omitempty"`
	AptHookInstalled bool         `json:"aptHookInstalled"`
	OverrideCount    int          `json:"overrideCount"`
	OverrideDir      string       `json:"overrideDir"`
	Sources          []SourceJSON `json:"sources"`
	SourcesError     string       `json:"sourcesError,omitempty"`
}

// BuildStatusReport probes patch/service/hook/overrides; the caller
// supplies the source rows (it owns config loading and can report a
// config failure in SourcesError).
func BuildStatusReport(o *Ops, version string) StatusReport {
	rep := StatusReport{
		Version: version,
		Patch:   o.engine().Status().String(),
	}
	if _, err := os.Stat(o.Layout.UnitFile); err == nil {
		rep.ServiceInstalled = true
		if out, err := exec.Command("systemctl", "is-active", paths.ServiceName).Output(); err == nil {
			rep.ServiceActive = strings.TrimSpace(string(out))
		}
	}
	if _, err := os.Stat(o.Layout.AptHookFile); err == nil {
		rep.AptHookInstalled = true
	}
	rep.OverrideDir = o.Layout.OverrideDir
	if ents, err := os.ReadDir(o.Layout.OverrideDir); err == nil {
		for _, e := range ents {
			if strings.HasSuffix(e.Name(), ".mem") {
				rep.OverrideCount++
			}
		}
	}
	return rep
}

// StatusText renders `status` output from the report.
func statusTextFrom(rep StatusReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "vmstatus patch: %s\n", rep.Patch)
	if rep.ServiceInstalled {
		unit := rep.ServiceActive
		if unit == "" {
			unit = "disabled"
		}
		fmt.Fprintf(&b, "service: unit installed, %s\n", unit)
	} else {
		fmt.Fprintf(&b, "service: not installed\n")
	}
	fmt.Fprintf(&b, "overrides: %d in %s\n", rep.OverrideCount, rep.OverrideDir)
	if rep.AptHookInstalled {
		fmt.Fprintf(&b, "apt hook: installed\n")
	} else {
		fmt.Fprintf(&b, "apt hook: not installed\n")
	}
	return b.String()
}
