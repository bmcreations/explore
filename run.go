package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
)

// Timings a test shortens.
type timings struct {
	Claim      time.Duration // how often the caller's claim is checked and renewed
	Stale      time.Duration // nothing is pressed when the last check is older
	Release    time.Duration // for dropping a claim a check made by accident
	HumanQuiet time.Duration // a person's touch within this stops the run
	Hold       time.Duration // a held step nobody releases ends the run
	Silent     time.Duration // an app that says nothing for this long is lost
	Connect    time.Duration // from the launch to the first observation, warm-up aside
	Dismiss    time.Duration // how long a system prompt gets to go away
	Turnup     time.Duration // how long a replay waits for a control that isn't there

	// Without the hook. The tree says nothing about an animation that hasn't
	// moved anything yet, so a look after a press waits at least React.
	Poll   time.Duration // between looks at the tree
	Steady time.Duration // a screen that hasn't changed for this long has settled
	React  time.Duration // from a press to the first look that counts
	Settle time.Duration // a screen that still changes after this is taken as it is
	Away   time.Duration // something else in front for less than this is a transition
	Fresh  time.Duration // a look older than this is checked before a press
}

var defaultTimings = timings{Claim: 250 * time.Millisecond, Stale: time.Second, Release: 3 * time.Second, HumanQuiet: 2 * time.Second, Hold: 10 * time.Second,
	Silent: 15 * time.Second, Connect: 60 * time.Second, Dismiss: 3 * time.Second, Turnup: 500 * time.Millisecond,
	Poll: 30 * time.Millisecond, Steady: 150 * time.Millisecond, React: 600 * time.Millisecond, Settle: 5 * time.Second, Away: time.Second, Fresh: 250 * time.Millisecond}

const (
	maxRelaunches = 10 // per device
	maxBarren     = 3  // relaunches in a row with no step between them
)

type runRequest struct {
	Target   string   `json:"target"`
	Targets  []string `json:"targets"` // several devices sharing one map
	Package  string   `json:"package"`
	Project  string   `json:"project"`   // the app's repo, for its app file; default the caller's directory
	With     []string `json:"with"`      // other extensions to load in the same launch
	Steps    int      `json:"steps"`     // default 400
	Seconds  int      `json:"seconds"`   // default 300
	Seed     uint64   `json:"seed"`      // default 1
	WarmupMs *int     `json:"warmupMs"`  // from launch to the first look; default 3000
	Switches bool     `json:"switches"`  // press switches; they can change saved settings
	Hold     bool     `json:"holdOnNew"` // pause on each state seen for the first time
	Hook     bool     `json:"hook"`      // load the library into the app instead of reading its accessibility tree
	Fast     bool     `json:"fast"`      // with hook: no animations, keyboard or web pages; can hide bugs
	Headless bool     `json:"headless"`  // with fast, don't draw the app at all; its screen stays black
	Wipe     bool     `json:"wipe"`      // with hook: empty the app's data before the first launch

	Digest json.RawMessage `json:"digest,omitempty"`
	Replay presses         `json:"replay"` // press exactly these, one list per device
}

// step is one thing explore did, or a change it saw, and where that led.
type step struct {
	N              int      `json:"n"`
	Target         string   `json:"target"`
	AtMs           int64    `json:"atMs"`
	Action         string   `json:"action"` // launch, press, scroll, reset, relaunch or change
	Control        *control `json:"control,omitempty"`
	From           string   `json:"from,omitempty"`
	FromController string   `json:"fromController,omitempty"`
	To             string   `json:"to,omitempty"`
	Controller     string   `json:"controller,omitempty"`
	Sig            string   `json:"sig,omitempty"`
	New            bool     `json:"new"`
	Held           bool     `json:"held,omitempty"`
	Alert          bool     `json:"alert,omitempty"`
	Sheet          bool     `json:"sheet,omitempty"`
	Timeout        bool     `json:"timeout,omitempty"`
	Gone           bool     `json:"gone,omitempty"`     // the control had changed; nothing was pressed
	Missed         bool     `json:"missed,omitempty"`   // a replay's control wasn't there
	Boundary       string   `json:"boundary,omitempty"` // prompt, blocked or lost
	SettleMs       float64  `json:"settleMs"`
}

type skipped struct {
	Controller string `json:"controller"`
	Control    string `json:"control"`
	Why        string `json:"why"`
}

type runStatus struct {
	ID          string    `json:"id"`
	Status      string    `json:"status"` // starting, running or stopped
	Reason      string    `json:"reason,omitempty"`
	Package     string    `json:"package"`
	Targets     []string  `json:"targets"`
	AppFiles    []string  `json:"appFiles"` // the files that say what to leave alone
	Steps       int       `json:"steps"`
	States      int       `json:"states"` // distinct state keys
	Looks       int       `json:"looks"`  // distinct screens counting text and switch positions
	Controllers int       `json:"controllers"`
	Timeouts    int       `json:"timeouts"`
	Missed      int       `json:"missed"` // replay entries whose control wasn't there
	ElapsedMs   int64     `json:"elapsedMs"`
	Skipped     []skipped `json:"skipped"`
	Boundaries  []step    `json:"boundaries"`
}

type run struct {
	id    string
	req   runRequest
	who   caller
	app   *appFile
	loupe *loupeClient
	name  string // explore's own name in "with"
	t     timings
	log   io.WriteCloser
	ctx   context.Context // ends with the run
	end   context.CancelFunc
	done  <-chan struct{} // ctx's
	begin chan struct{}   // closed when every device is ready

	mu       sync.Mutex
	changed  chan struct{} // closed and replaced whenever steps or status change
	brain    *brain
	steps    []step
	issued   int
	reason   string
	started  time.Time
	last     time.Time
	skips    map[skipped]bool
	walkers  []*walker
	ready    int
	finished int
}

func newRun(id string, req runRequest, who caller, app *appFile, loupe *loupeClient, name string, t timings, log io.WriteCloser) *run {
	ctx, end := context.WithCancel(context.Background())
	r := &run{id: id, req: req, who: who, app: app, loupe: loupe, name: name, t: t, log: log,
		ctx: ctx, end: end, done: ctx.Done(), begin: make(chan struct{}), changed: make(chan struct{}),
		brain: newBrain(), skips: map[skipped]bool{}}
	for i, target := range req.Targets {
		w := &walker{run: r, target: target, conns: make(chan *agentConn, 1), policy: newPolicy(req.Seed, i)}
		w.policy.down = !req.Hook || !strings.HasPrefix(target, "sim:")
		if req.Replay != nil {
			w.list = req.Replay[i]
		}
		r.walkers = append(r.walkers, w)
	}
	return r
}

func (q *runRequest) byController() bool {
	return q.Hook && strings.HasPrefix(q.Targets[0], "sim:")
}

// normalize fills defaults and refuses what a run can't do.
func (q *runRequest) normalize() error {
	if q.Target != "" {
		q.Targets = append(q.Targets, q.Target)
		q.Target = ""
	}
	if len(q.Targets) == 0 || len(q.Targets) > 8 {
		return errors.New("name 1 to 8 devices in target or targets")
	}
	seen := map[string]bool{}
	for _, t := range q.Targets {
		if !targetRe.MatchString(t) {
			return fmt.Errorf("target %q is not a simulator (sim:<udid>) or an Android emulator (avd:<name>) on this Mac", t)
		}
		if (q.Fast || q.Headless || q.Wipe) && !strings.HasPrefix(t, "sim:") {
			return fmt.Errorf("target %q: fast, headless and wipe are for simulators", t)
		}
		if strings.HasPrefix(t, "sim:") != strings.HasPrefix(q.Targets[0], "sim:") {
			return errors.New("a run takes simulators or emulators, not both: they would share one map of the app")
		}
		if seen[t] {
			return fmt.Errorf("target %q is named twice", t)
		}
		seen[t] = true
	}
	if q.Replay != nil {
		if err := q.checkReplay(); err != nil {
			return err
		}
	}
	if q.Steps == 0 {
		q.Steps = 400
	}
	if q.Seconds == 0 {
		q.Seconds = 300
	}
	if q.Seed == 0 {
		q.Seed = 1
	}
	if q.WarmupMs == nil {
		ms := 3000
		q.WarmupMs = &ms
	}
	if q.Steps < 0 || q.Steps > 20000 || q.Seconds < 0 || q.Seconds > 3600 || *q.WarmupMs < 0 || *q.WarmupMs > 60000 {
		return errors.New("steps is at most 20000, seconds 3600 and warmupMs 60000")
	}
	if !q.Hook && (q.Fast || q.Headless || q.Wipe) {
		return errors.New("fast, headless and wipe are done inside the app: they need hook")
	}
	if q.Headless && !q.Fast {
		return errors.New("headless needs fast")
	}
	return nil
}

// takeClaim takes or renews the caller's claim on the walker's device and
// says why the run can't have it, or "". A press by the library never passes
// loupe's claim check, so this and keepClaim are the only things that stop one
// on a simulator someone else took.
func (w *walker) takeClaim(ctx context.Context) string {
	r, now := w.run, time.Now()
	got, err := r.loupe.claim(ctx, r.who, w.target)
	if err != nil {
		return fmt.Sprintf("lost %s: %v", w.target, err)
	}
	if w.claimed.IsZero() {
		w.claimed = got.Since
	}
	if !w.claimed.Equal(got.Since) {
		if !got.Since.Before(now) { // this call made a claim nobody asked for
			undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.t.Release)
			defer cancel()
			r.loupe.release(undo, r.who, w.target)
		}
		return "the claim on " + w.target + " was released"
	}
	if ms := got.RecentHumanInputMs; ms != nil && time.Duration(*ms)*time.Millisecond < r.t.HumanQuiet {
		return "a person touched " + w.target
	}
	r.mu.Lock()
	w.checked = now
	r.mu.Unlock()
	return ""
}

// keepClaim renews the claim the run started with, and only that one: once the
// caller lets go, renewing would take the device again.
func (w *walker) keepClaim() string {
	r := w.run
	ctx, cancel := context.WithTimeout(r.ctx, 3*time.Second)
	defer cancel()
	held, err := r.loupe.holder(ctx, r.who, w.target)
	switch {
	case err != nil:
		return fmt.Sprintf("lost %s: %v", w.target, err)
	case held != nil && (caller{held.Agent, held.Session}) != r.who:
		return "someone else claimed " + w.target
	case held == nil || !held.Since.Equal(w.claimed):
		return "the claim on " + w.target + " was released"
	}
	return w.takeClaim(ctx)
}

func (r *run) start() {
	for _, w := range r.walkers {
		go func() {
			for {
				select {
				case <-r.done:
					return
				case <-time.After(r.t.Claim):
				}
				if why := w.keepClaim(); why != "" {
					r.stop(why)
				}
			}
		}()
		go w.loop()
	}
	go func() {
		select {
		case <-r.begin:
		case <-r.done:
			return
		}
		select {
		case <-r.done:
		case <-time.After(time.Duration(r.req.Seconds) * time.Second):
			r.stop("time limit")
		}
	}()
}

func (r *run) stopped() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

func (r *run) stop(reason string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopLocked(reason)
}

func (r *run) stopLocked(reason string) {
	if r.stopped() {
		return
	}
	r.reason = reason
	r.end()
	r.log.Close()
	r.notifyLocked()
}

func (r *run) notifyLocked() {
	close(r.changed)
	r.changed = make(chan struct{})
}

func (r *run) addLocked(s step) step {
	s.N = len(r.steps) + 1
	r.last = time.Now()
	if !r.started.IsZero() {
		s.AtMs = r.last.Sub(r.started).Milliseconds()
	}
	r.steps = append(r.steps, s)
	if b, err := json.Marshal(s); err == nil && !r.stopped() {
		r.log.Write(append(b, '\n'))
	}
	r.notifyLocked()
	return s
}

func (r *run) status() runStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := runStatus{ID: r.id, Status: "starting", Reason: r.reason, Package: r.req.Package, Targets: r.req.Targets, AppFiles: r.app.from,
		Steps: len(r.steps), States: len(r.brain.keys), Looks: len(r.brain.sigs), Controllers: len(r.brain.known),
		Skipped: []skipped{}, Boundaries: []step{}}
	if !r.started.IsZero() {
		st.Status = "running"
		st.ElapsedMs = r.last.Sub(r.started).Milliseconds()
	}
	if r.stopped() {
		st.Status = "stopped"
	}
	for s := range r.skips {
		// Most rows that were cut off had their turn once they were whole.
		if s.Why == cutOff && (r.brain.tried[controlKey(s.Controller, s.Control)] || strings.Contains(s.Control, "|#")) {
			continue
		}
		st.Skipped = append(st.Skipped, s)
	}
	st.Skipped = append(st.Skipped, r.brain.lost()...)
	slices.SortFunc(st.Skipped, func(a, b skipped) int {
		return strings.Compare(a.Controller+"\x00"+a.Control, b.Controller+"\x00"+b.Control)
	})
	for _, s := range r.steps {
		if s.Boundary != "" {
			st.Boundaries = append(st.Boundaries, s)
		}
		if s.Timeout {
			st.Timeouts++
		}
		if s.Missed {
			st.Missed++
		}
	}
	return st
}

// stepsAfter waits until there is a step past n, the run stops or ctx ends.
func (r *run) stepsAfter(ctx context.Context, n int) []step {
	for {
		r.mu.Lock()
		out, changed := []step{}, r.changed
		if n < len(r.steps) {
			out = append(out, r.steps[max(n, 0):]...)
		}
		r.mu.Unlock()
		if len(out) > 0 || r.stopped() {
			return out
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return out
		}
	}
}

// release lets a held step go. same is whether the app still shows the state
// the step reported, so a caller knows if what it captured is that state.
func (r *run) release(n int) (same, held bool) {
	r.mu.Lock()
	var h *hold
	for _, w := range r.walkers {
		if w.hold != nil && w.hold.n == n {
			h, w.hold = w.hold, nil
		}
	}
	r.mu.Unlock()
	if h == nil {
		return false, false
	}
	close(h.release)
	select {
	case same = <-h.same:
		return same, true
	case <-r.done:
		return false, true
	}
}
