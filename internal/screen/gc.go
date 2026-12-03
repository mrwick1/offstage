package screen

import (
	"regexp"
	"strings"
	"time"

	"github.com/hexadecimil/offstage/internal/lock"
	"github.com/hexadecimil/offstage/internal/osfeat"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/session"
	"github.com/hexadecimil/offstage/internal/sysd"
)

// GCOptions selects what gc destroys beyond dead sessions.
type GCOptions struct {
	All     bool   // every screen
	Session string // the screens of this session id
}

// GCReport lists what gc did.
type GCReport struct {
	Destroyed []string `json:"destroyed"`
	Orphans   []string `json:"orphans"`
	Errors    []string `json:"errors"`
}

// roleSuffixRE matches the unique suffix of the units that carry one, the
// applications and the mirrors: offstage-<screen>-app-<pid>-<n>.scope and
// offstage-<screen>-mirror-<pid>-<n>.scope. Leaving it out would make gc
// read the whole suffix as part of the screen name, find no record under
// that name, and stop a unit that is doing its job.
// Task process services have their own lifecycle and must not enter screen GC.
var taskServiceRE = regexp.MustCompile(`^offstage-task-[0-9a-f]{32}-process-[0-9a-f]{32}\.service$`)

var roleSuffixRE = regexp.MustCompile(`-(app|mirror)-\d+(-\d+)?$`)

// GC implements cahier §5.3 M4: screens of dead sessions, then units and
// outputs that have no record.
func GC(c *Ctx, opts GCOptions) (GCReport, error) {
	var rep GCReport
	release, err := lock.Acquire(10 * time.Second)
	if err != nil {
		return rep, err
	}
	defer release()

	recs, err := registry.List()
	if err != nil {
		return rep, err
	}
	// A session that ended and came back under a new pid (a resumed
	// session) keeps its screens: the gc its end scheduled must not reap them.
	ended := opts.Session != "" && !session.Live(opts.Session)
	known := map[string]bool{}
	for _, rec := range recs {
		known[rec.Name] = true
		hb, _ := registry.Heartbeat(rec.Name)
		dead := !session.IsAlive(rec.Owner, hb, c.Cfg.SessionGrace)
		// A screen whose cage crashed is useless whoever owns it: reap it too.
		cageDead := rec.State == "ready" && (rec.CagePID > 0 || rec.Kind == KindHeadless) && !Alive(rec)
		if opts.All || (ended && rec.Owner.SessionID == opts.Session) || dead || cageDead {
			if err := Destroy(c, rec); err != nil {
				rep.Errors = append(rep.Errors, rec.Name+": "+err.Error())
				continue
			}
			rep.Destroyed = append(rep.Destroyed, rec.Name)
		}
	}

	if sysd.Available() {
		units, _ := sysd.ListUnits("offstage-*")
		for _, u := range units {
			name := orphanScreenName(u)
			if name == "" || known[name] {
				continue
			}
			_ = sysd.StopUnit(u)
			sysd.ResetFailed(u)
			rep.Orphans = append(rep.Orphans, u)
		}
	}
	if a := osfeat.Detect(c.Cfg).Audio; a != nil {
		_ = a.Prune(known) // the audio outputs of screens that have no record
	}
	// Legacy: outputs of screens made by a offstage before 0.3, which were
	// Hyprland's, left behind by a record that is gone.
	if c.Hypr != nil {
		if mons, err := c.Hypr.Monitors(); err == nil {
			for _, m := range mons {
				if !strings.HasPrefix(m.Name, c.Cfg.OutputPrefix) || known[m.Name] {
					continue
				}
				if err := removeOutputRestoring(c, m.Name); err == nil {
					rep.Orphans = append(rep.Orphans, "output "+m.Name)
				}
			}
		}
	}
	return rep, nil
}

// orphanScreenName extracts the screen name from a unit name such as
// offstage-<name>.slice, offstage-<name>-cage.scope, offstage-<name>-app-N.scope
// or offstage-gc-<name>.timer.
func orphanScreenName(unit string) string {
	base := strings.TrimPrefix(unit, "offstage-")
	if base == unit || unit == "offstage-notifyd.service" || taskServiceRE.MatchString(unit) { // the notification log belongs to no screen
		return ""
	}
	if i := strings.LastIndex(base, "."); i >= 0 {
		base = base[:i]
	}
	if strings.HasPrefix(base, "gc-") {
		return sysd.ScreenFromUnit(strings.TrimPrefix(base, "gc-"))
	}
	base = roleSuffixRE.ReplaceAllString(base, "")
	base = strings.TrimSuffix(base, "-cage")
	base = strings.TrimSuffix(base, "-mirror")
	return sysd.ScreenFromUnit(base)
}

// heartbeatAge is a helper for callers reporting liveness.
func heartbeatAge(name string) time.Duration {
	hb, err := registry.Heartbeat(name)
	if err != nil {
		return 0
	}
	return time.Since(hb)
}
