package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/Wu-Wu/pve-real-memory/internal/config"
	"github.com/Wu-Wu/pve-real-memory/internal/paths"
	"github.com/Wu-Wu/pve-real-memory/internal/svc"
)

// explainOutputRe matches userinfo inside a URL. explain is the one
// command whose stdout gets pasted into bug reports and screenshots,
// so a credential someone embedded as http://user:pass@host must not
// travel through it. (Query strings cannot be scrubbed generically —
// endpoints should carry tokens via token:/headers:, not the URL.)
var explainOutputRe = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^\s/@:]+:[^\s/@]+@`)

func redactCred(s string) string {
	return explainOutputRe.ReplaceAllString(s, "${1}***@")
}

// Explain prints, for one VMID, exactly how the used-memory figure is
// produced: which source answers for it (explicit config vs
// auto-discovery), the concrete transport target, the raw payload, the
// arithmetic trail behind the number, and the current override file
// with its verdict against the hook TTL. It fetches once for real —
// the same code path the collector runs — so what it prints is what
// the next cycle will write.
func (a *Agent) Explain(vmid int) error {
	a.reloadIfChanged()
	a.discover(time.Now())

	var (
		src    config.Source
		origin string
	)
	for _, s := range a.cfg.Sources {
		if int(s.VMID) == vmid {
			if !s.EnabledOrTrue() {
				return fmt.Errorf("vmid %d: a source exists but is disabled (enabled: false)", vmid)
			}
			src, origin = s, "explicit config"
			break
		}
	}
	if origin == "" {
		for _, s := range a.Targets() {
			if int(s.VMID) == vmid {
				src, origin = s, "auto-discovery"
				break
			}
		}
	}
	if origin == "" {
		if excluded(a.cfg.Auto.Exclude, vmid) {
			return fmt.Errorf("vmid %d: not monitored (listed in autoDiscovery.exclude)", vmid)
		}
		if _, socket := os.Stat(filepath.Join(a.cfg.QGA.SocketDir, fmt.Sprintf("%d.qga", vmid))); socket != nil {
			return fmt.Errorf("vmid %d: not monitored (no source in config, no qga socket %s, autoDiscovery %v)",
				vmid, filepath.Join(a.cfg.QGA.SocketDir, fmt.Sprintf("%d.qga", vmid)), a.cfg.Auto.Enabled)
		}
		return fmt.Errorf("vmid %d: not monitored (no source in config, no qga socket, autoDiscovery %v)",
			vmid, a.cfg.Auto.Enabled)
	}

	name := svc.GuestName(config.VMID(vmid), paths.PVEQemuConfDir)
	if name != "" {
		fmt.Printf("vmid %d (%s)\n", vmid, name)
	} else {
		fmt.Printf("vmid %d\n", vmid)
	}
	detail := ""
	switch {
	case src.URL != "":
		detail = " url=" + redactCred(src.URL)
	case src.Host != "":
		detail = " host=" + src.Host
	}
	fmt.Printf("  source:   %s (method=%s os=%s%s)\n", origin, src.Method, src.OS, detail)

	v, tr, err := a.fetchDetail(src)
	if err != nil {
		// httpc wraps the URL into error text; scrub before printing
		// and before the message reaches the CLI exit path.
		msg := redactCred(err.Error())
		fmt.Printf("  fetch:    FAILED: %s\n", msg)
		printOverride(a, vmid)
		return fmt.Errorf("%s", msg)
	}
	fmt.Printf("  target:   %s\n", redactCred(tr.Target))
	fmt.Printf("  raw:      %s\n", clipOneLine(tr.Raw, 720))
	for i, c := range tr.Comps {
		if i == 0 {
			fmt.Printf("  math:     %s\n", c)
		} else {
			fmt.Printf("            %s\n", c)
		}
	}
	fmt.Printf("  value:    %d bytes (%.1f MiB)\n", v, float64(v)/1048576)
	printOverride(a, vmid)
	return nil
}

// printOverride reports the on-disk override and whether the hook
// currently honors it.
func printOverride(a *Agent, vmid int) {
	path := a.store.Path(vmid)
	v, err := a.store.Read(vmid)
	if err != nil {
		fmt.Printf("  override: none at %s — PVE shows its own value\n", path)
		return
	}
	st, serr := os.Stat(path)
	age := "unknown age"
	fresh := false
	if serr == nil {
		d := time.Since(st.ModTime())
		age = fmtAge(d)
		fresh = d <= config.PatchTTLSeconds*time.Second
	}
	verdict := fmt.Sprintf("older than %ds TTL — hook ignores it, PVE value shown", config.PatchTTLSeconds)
	if fresh {
		verdict = fmt.Sprintf("fresh (TTL %ds) — hook overrides mem", config.PatchTTLSeconds)
	}
	fmt.Printf("  override: %s = %d, written %s ago — %s\n", path, v, age, verdict)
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
