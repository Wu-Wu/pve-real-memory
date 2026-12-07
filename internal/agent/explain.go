package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/Wu-Wu/pve-real-memory/internal/config"
	"github.com/Wu-Wu/pve-real-memory/internal/paths"
	"github.com/Wu-Wu/pve-real-memory/internal/svc"
)

// ExplainReport is the full derivation of one VM's used-memory figure:
// the source that answers for it, the concrete transport target, the
// raw payload, the arithmetic trail and the override verdict. Text and
// JSON renderings both come from it, so they cannot drift. Endpoints
// are credential-redacted before they enter the report.
type ExplainReport struct {
	VMID         int           `json:"vmid"`
	Name         string        `json:"name"`
	Origin       string        `json:"origin,omitempty"` // explicit | auto
	Method       string        `json:"method,omitempty"`
	OS           string        `json:"os,omitempty"`
	Endpoint     string        `json:"endpoint,omitempty"`
	EndpointKind string        `json:"endpointKind,omitempty"` // url | host
	Target       string        `json:"target,omitempty"`
	Raw          string        `json:"raw,omitempty"`
	Math         []string      `json:"math,omitempty"`
	Value        int64         `json:"value"`
	FetchError   string        `json:"fetchError,omitempty"`
	Override     OverrideState `json:"override"`
	Error        string        `json:"error,omitempty"` // the VM is not monitored at all
}

// OverrideState is the override file's fact sheet.
type OverrideState struct {
	Path       string  `json:"path"`
	Present    bool    `json:"present"`
	Value      int64   `json:"value"`
	AgeSeconds float64 `json:"ageSeconds"`
	Fresh      bool    `json:"fresh"`
	TTL        int     `json:"ttl"`
}

// Explain prints the derivation for one VMID to stdout. It fetches
// once for real through the same code path the collector runs, so
// what it prints is what the next cycle will write.
func (a *Agent) Explain(vmid int) error {
	rep, err := a.buildExplain(vmid)
	if err != nil && rep == nil {
		return err
	}
	renderExplainText(os.Stdout, rep)
	return err
}

// ExplainJSON writes the same derivation as JSON. The error return
// drives the exit code; the failure mode is also inside the payload,
// so scripts never need to parse stderr.
func (a *Agent) ExplainJSON(w io.Writer, vmid int) error {
	rep, err := a.buildExplain(vmid)
	if rep == nil {
		rep = &ExplainReport{VMID: vmid}
		rep.Error = config.RedactCred(err.Error())
	}
	enc := json.NewEncoder(w)
	if encErr := enc.Encode(rep); encErr != nil {
		return encErr
	}
	return err
}

func (a *Agent) buildExplain(vmid int) (*ExplainReport, error) {
	// explain's own report IS the output — resolve the daemon chatter
	// (per-VM discovery lines etc.) to Error so stdout stays pure JSON
	// and stderr stays a single readable dump. (lv is nil for manually
	// assembled test agents.)
	if a.lv != nil {
		a.lv.Set(slog.LevelError)
	}
	a.reloadIfChanged()
	a.discover(time.Now())

	var (
		src    config.Source
		origin string
	)
	for _, s := range a.cfg.Sources {
		if int(s.VMID) == vmid {
			if !s.EnabledOrTrue() {
				return nil, fmt.Errorf("vmid %d: a source exists but is disabled (enabled: false)", vmid)
			}
			src, origin = s, "explicit"
			break
		}
	}
	if origin == "" {
		for _, s := range a.Targets() {
			if int(s.VMID) == vmid {
				src, origin = s, "auto"
				break
			}
		}
	}
	if origin == "" {
		if excluded(a.cfg.Auto.Exclude, vmid) {
			return nil, fmt.Errorf("vmid %d: not monitored (listed in autoDiscovery.exclude)", vmid)
		}
		sock := filepath.Join(a.cfg.QGA.SocketDir, fmt.Sprintf("%d.qga", vmid))
		if _, err := os.Stat(sock); err != nil {
			return nil, fmt.Errorf("vmid %d: not monitored (no source in config, no qga socket %s, autoDiscovery %v)",
				vmid, sock, a.cfg.Auto.Enabled)
		}
		return nil, fmt.Errorf("vmid %d: not monitored (no source in config, no qga socket, autoDiscovery %v)",
			vmid, a.cfg.Auto.Enabled)
	}

	rep := &ExplainReport{
		VMID:   vmid,
		Name:   svc.GuestName(config.VMID(vmid), paths.PVEQemuConfDir),
		Origin: origin,
		Method: string(src.Method),
		OS:     src.OS,
	}
	switch {
	case src.URL != "":
		rep.Endpoint, rep.EndpointKind = config.RedactCred(src.URL), "url"
	case src.Host != "":
		rep.Endpoint, rep.EndpointKind = src.Host, "host"
	}

	v, tr, err := a.fetchDetail(src)
	rep.Override = a.overrideState(vmid)
	if err != nil {
		// httpc wraps the URL into error text; the report carries the
		// scrubbed version, so stdout and the CLI exit path are safe.
		rep.FetchError = config.RedactCred(err.Error())
		return rep, fmt.Errorf("%s", rep.FetchError)
	}
	rep.Target = config.RedactCred(tr.Target)
	rep.Raw = tr.Raw
	rep.Math = tr.Comps
	rep.Value = v
	return rep, nil
}

func (a *Agent) overrideState(vmid int) OverrideState {
	st := OverrideState{Path: a.store.Path(vmid), TTL: config.PatchTTLSeconds}
	v, err := a.store.Read(vmid)
	if err != nil {
		return st
	}
	st.Present, st.Value = true, v
	if fi, serr := os.Stat(st.Path); serr == nil {
		st.AgeSeconds = time.Since(fi.ModTime()).Round(time.Second).Seconds()
		st.Fresh = time.Duration(st.AgeSeconds*float64(time.Second)) <= time.Duration(st.TTL)*time.Second
	}
	return st
}

func renderExplainText(w io.Writer, rep *ExplainReport) {
	if rep.Name != "" {
		fmt.Fprintf(w, "vmid %d (%s)\n", rep.VMID, rep.Name)
	} else {
		fmt.Fprintf(w, "vmid %d\n", rep.VMID)
	}
	origin := rep.Origin + " config"
	if rep.Origin == "auto" {
		origin = "auto-discovery"
	}
	detail := ""
	if rep.Endpoint != "" {
		if rep.EndpointKind == "url" {
			detail = " url=" + rep.Endpoint
		} else {
			detail = " host=" + rep.Endpoint
		}
	}
	fmt.Fprintf(w, "  source:   %s (method=%s os=%s%s)\n", origin, rep.Method, rep.OS, detail)
	if rep.FetchError != "" {
		fmt.Fprintf(w, "  fetch:    FAILED: %s\n", rep.FetchError)
		writeOverrideLine(w, rep.Override)
		return
	}
	fmt.Fprintf(w, "  target:   %s\n", rep.Target)
	fmt.Fprintf(w, "  raw:      %s\n", clipOneLine(rep.Raw, 720))
	for i, c := range rep.Math {
		if i == 0 {
			fmt.Fprintf(w, "  math:     %s\n", c)
		} else {
			fmt.Fprintf(w, "            %s\n", c)
		}
	}
	fmt.Fprintf(w, "  value:    %d bytes (%.1f MiB)\n", rep.Value, float64(rep.Value)/1048576)
	writeOverrideLine(w, rep.Override)
}

func writeOverrideLine(w io.Writer, o OverrideState) {
	if !o.Present {
		fmt.Fprintf(w, "  override: none at %s — PVE shows its own value\n", o.Path)
		return
	}
	verdict := fmt.Sprintf("older than %ds TTL — hook ignores it, PVE value shown", o.TTL)
	if o.Fresh {
		verdict = fmt.Sprintf("fresh (TTL %ds) — hook overrides mem", o.TTL)
	}
	fmt.Fprintf(w, "  override: %s = %d, written %s ago — %s\n",
		o.Path, o.Value, fmtAge(time.Duration(o.AgeSeconds*float64(time.Second))), verdict)
}

func fmtAge(d time.Duration) string {
	d = d.Round(time.Second)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	default:
		return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
	}
}

// clipOneLine renders a payload inline: control characters become
// spaces, long payloads are cut with a size note (the relevant fields
// of /proc/meminfo and the endpoint JSON sit at the front).
func clipOneLine(s string, max int) string {
	buf := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\n' || c == '\r' || c == '\t' {
			c = ' '
		}
		buf = append(buf, c)
	}
	out := string(buf)
	if len(out) > max {
		return fmt.Sprintf("%s… (+%d more bytes)", out[:max], len(out)-max)
	}
	return out
}
