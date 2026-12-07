package svc

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Wu-Wu/pve-real-memory/internal/config"
	"github.com/Wu-Wu/pve-real-memory/internal/paths"
)

// SourceRow is the per-source freshness picture assembled from
// config + on-disk facts. The daemon needs no IPC: an override file's
// mtime is its heartbeat, and the Perl hook's verdict is reproducible
// from the same TTL the installed block uses.
type SourceRow struct {
	VMID    config.VMID
	Name    string // guest name from /etc/pve conf, "" when absent
	Target  string // how it is polled, e.g. "qga/freebsd", endpoint URL
	Auto    bool   // discovered via sockets, not from sources:
	HasFile bool
	Age     time.Duration // since override mtime, when HasFile
	Running bool          // qga socket or PVE running flag
	Enabled bool          // source explicitly disabled?
}

// CollectSources builds the expected-source set: explicit sources
// (disabled ones included, for visibility) plus, when auto-discovery
// is on, every QGA socket not already covered and not excluded.
// confDir (PVE guest configs) is a parameter so tests can fake it.
func CollectSources(cfg *config.Config, confDir string, now time.Time) []SourceRow {
	explicit := map[config.VMID]bool{}
	rows := make([]SourceRow, 0, len(cfg.Sources))
	for i := range cfg.Sources {
		s := &cfg.Sources[i]
		explicit[s.VMID] = true
		rows = append(rows, SourceRow{
			VMID:    s.VMID,
			Name:    GuestName(s.VMID, confDir),
			Target:  sourceTarget(s),
			Enabled: s.EnabledOrTrue(),
		})
	}
	if cfg.Auto.Enabled {
		if ents, err := os.ReadDir(cfg.QGA.SocketDir); err == nil {
			for _, e := range ents {
				name := e.Name()
				if !strings.HasSuffix(name, ".qga") {
					continue
				}
				v, err := strconv.Atoi(strings.TrimSuffix(name, ".qga"))
				if err != nil {
					continue
				}
				if explicit[config.VMID(v)] {
					continue
				}
				if excluded(cfg.Auto.Exclude, config.VMID(v)) {
					continue
				}
				rows = append(rows, SourceRow{
					VMID:    config.VMID(v),
					Name:    GuestName(config.VMID(v), confDir),
					Target:  "qga (auto)",
					Auto:    true,
					Enabled: true,
				})
			}
		}
	}
	for i := range rows {
		rows[i].HasFile, rows[i].Age = overrideAge(rows[i].VMID, cfg.OverrideDir, now)
		rows[i].Running = VMRunning(rows[i].VMID, cfg.QGA.SocketDir, confDir)
	}
	return rows
}

func excluded(list []config.VMID, v config.VMID) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func sourceTarget(s *config.Source) string {
	switch s.Method {
	case config.MethodHTTP:
		if u := config.SourceURL(s); u != "" {
			return config.RedactCred(u)
		}
		return "http (no endpoint)"
	case config.MethodSSH:
		h := s.Host
		if h == "" {
			h = "?"
		}
		return fmt.Sprintf("ssh/%s %s", s.OS, h)
	default: // qga; for talos the endpoint is what actually answers
		if s.OS == config.OSTalos {
			if s.Host != "" || s.URL != "" {
				return config.RedactCred(config.SourceURL(s))
			}
			return "talos endpoint (address from agent)"
		}
		return "qga/" + s.OS
	}
}

func overrideAge(v config.VMID, dir string, now time.Time) (bool, time.Duration) {
	st, err := os.Stat(filepath.Join(dir, fmt.Sprintf("%d.mem", v)))
	if err != nil {
		return false, 0
	}
	return true, now.Sub(st.ModTime())
}

// VMRunning: the qga socket is the strongest local signal; the PVE
// per-VM status file covers VMs whose socket we do not poll.
func VMRunning(v config.VMID, socketDir, confDir string) bool {
	if _, err := os.Stat(filepath.Join(socketDir, fmt.Sprintf("%d.qga", v))); err == nil {
		return true
	}
	raw, err := os.ReadFile(filepath.Join(confDir, fmt.Sprintf("%d.status", v)))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		k, val, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && k == "running" {
			return val == "1"
		}
	}
	return false
}

// GuestName reads the name: field of the PVE guest config; "" if absent.
func GuestName(v config.VMID, confDir string) string {
	raw, err := os.ReadFile(filepath.Join(confDir, fmt.Sprintf("%d.conf", v)))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if k, val, ok := strings.Cut(line, ":"); ok && k == "name" {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

// SourcesText renders the verdict table. A source is red only when the
// config expects live data and the hook would ignore the override:
// stale/missing override while the VM is running. Expired with the VM
// stopped is the designed end state, not an incident. Columns pad to
// the widest real value (guest names and IP:port endpoints routinely
// beat any constant width); STATE is last and never wraps.
func SourcesText(rows []SourceRow) string {
	var b strings.Builder
	b.WriteString("sources:\n")
	if len(rows) == 0 {
		b.WriteString("  (none: no explicit sources, auto-discovery off)\n")
		return b.String()
	}
	const ttl = config.PatchTTLSeconds
	cells := make([][4]string, 0, len(rows))
	states := make([]string, 0, len(rows))
	for _, r := range rows {
		name := r.Name
		if name == "" {
			name = "-"
		}
		age := "-"
		if r.HasFile {
			age = r.Age.Round(time.Second).String()
		}
		state := ""
		switch {
		case !r.Enabled:
			state = "disabled by config"
		case r.HasFile && r.Age <= time.Duration(ttl)*time.Second:
			state = "fresh — hook overrides mem"
		case r.Running:
			state = fmt.Sprintf(
				"STALE: hook ignores it, PVE value shown. VM is running — fetch is failing; see: journalctl -u %s | grep vmid=%d",
				paths.ServiceName, r.VMID)
		default:
			if r.HasFile {
				state = "expired — VM stopped: PVE value (0) shown, normal"
			} else {
				state = "no override — VM stopped: normal"
			}
		}
		vmid := fmt.Sprintf("%d", r.VMID)
		if r.Auto {
			vmid = "(auto)"
		}
		cells = append(cells, [4]string{vmid, name, r.Target, age})
		states = append(states, state)
	}
	head := [4]string{"VMID", "NAME", "SOURCE", "OVERRIDE"}
	w := [4]int{}
	for c := 0; c < 4; c++ {
		w[c] = len(head[c])
		for _, cell := range cells {
			if len(cell[c]) > w[c] {
				w[c] = len(cell[c])
			}
		}
	}
	line := func(col [4]string, state string) {
		b.WriteString("  ")
		for c := 0; c < 4; c++ {
			b.WriteString(col[c])
			b.WriteString(strings.Repeat(" ", w[c]-len(col[c])+2))
		}
		b.WriteString(state + "\n")
	}
	line(head, "STATE")
	for i := range cells {
		line(cells[i], states[i])
	}
	return b.String()
}
