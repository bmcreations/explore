package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// reply tells the library what to do next.
type reply struct {
	Op    string `json:"op"`              // press, reset, observe or stop
	On    string `json:"on,omitempty"`    // observe: first close what covers this controller
	Index int    `json:"index,omitempty"` // press: which of the observation's controls
	Ms    int64  `json:"ms,omitempty"`    // observe: wait up to this long for the app to be active

	// press: the app file may forbid a control by its number among those with
	// the same name, so the number must not have changed either.
	Numbers bool `json:"numbers,omitempty"`
}

type move struct {
	action  string
	control *control
	fresh   bool
}

type hold struct {
	n       int
	release chan struct{}
	same    chan bool
}

// walker drives one device. Its loop owns every field but the ones marked.
type walker struct {
	run    *run
	target string
	policy *policy
	conns  chan *agentConn
	conn   *agentConn

	last       move
	at         string // state key and controller the last move started from
	atCtl      string
	atSig      string
	joined     bool // counted towards the start
	prompted   bool // a system prompt was already given its chance to go away
	relaunches int
	barren     int

	// Read as a tree, a screen still lists the buttons under a view that covers
	// them, and pressing those does nothing.
	changed bool            // a press changed this screen without leaving it
	came    map[string]bool // controls first seen with that change: the cover's own
	dead    []move          // what did nothing since
	covered bool            // so much that the screen must be covered

	list    []press   // what is left of a replay
	missing time.Time // since when the list's next control hasn't been there
	looking bool      // asked for another look because of that
	entry   *press    // the list's entry that was pressed last
	gone    int       // how often its control changed before the press

	appName string // a simulator's name for the app, see outside.active; only that goroutine uses it

	claimed time.Time // when the claim the run started with was made; set before the loop

	// Guarded by run.mu.
	checked   time.Time // when the claim was last known to be held
	token     string    // names the current launch; "" when none is wanted
	expecting bool      // a launch we asked for has not reached /launch-spec yet
	wiping    bool
	pressing  bool // what it pressed first, or the new screen it is on, is not on the map yet
	hold      *hold
}

var (
	errStopped = errors.New("run stopped")
	errLost    = errors.New("the app went away")
)

func (w *walker) loop() {
	walkBegins()
	defer walkEnds()
	defer func() {
		w.run.mu.Lock()
		w.token, w.expecting = "", false
		w.run.mu.Unlock()
		if w.conn != nil {
			w.conn.send(reply{Op: "stop"})
			w.conn.close()
		}
	}()
	w.last = move{action: "launch"}
	if !w.launch(w.run.req.Wipe) {
		return
	}
	wait := w.firstWait()
	for {
		o, err := w.next(wait)
		wait = w.silence()
		if err == nil {
			var out *reply
			if out, err = w.handle(o); err == nil && out != nil {
				if out.Op == "stop" {
					return
				}
				err = w.send(*out)
			}
			if err == nil && out == nil { // relaunched
				wait = w.firstWait()
			}
		}
		switch {
		case errors.Is(err, errStopped):
			return
		case err != nil:
			w.lost()
			if !w.relaunch() {
				return
			}
			wait = w.firstWait()
		}
	}
}

// send passes a reply on to the app. The process can stall after a press was
// chosen, so a press also waits here until the claim was checked recently.
func (w *walker) send(m reply) error {
	r := w.run
	for m.Op == "press" {
		r.mu.Lock()
		recent, stopped := time.Since(w.checked) < r.t.Stale, r.stopped()
		r.mu.Unlock()
		if stopped {
			return errStopped
		}
		if recent {
			break
		}
		select {
		case <-time.After(5 * time.Millisecond):
		case <-r.done:
		}
	}
	if w.conn.send(m) != nil {
		return errLost
	}
	return nil
}

func (w *walker) firstWait() time.Duration {
	return w.run.t.Connect + time.Duration(*w.run.req.WarmupMs)*time.Millisecond
}

// silence is how long the app may take over one step. From outside, a reset is
// a launch with its warm-up, and a look gives up by itself first.
func (w *walker) silence() time.Duration {
	if w.run.req.Hook {
		return w.run.t.Silent
	}
	return 4*w.run.t.Silent + time.Duration(*w.run.req.WarmupMs)*time.Millisecond
}

// open starts the app through loupe, along with these extensions. Loupe takes
// null for every extension there is.
func (w *walker) open(ctx context.Context, with []string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return w.run.loupe.launch(ctx, w.run.who, w.target, w.run.req.Package, append([]string{}, with...))
}

// launch starts the app. With the hook, loupe is told to load this extension
// too, and the library in the app calls back. false means the run is over.
func (w *walker) launch(wipe bool) bool {
	r := w.run
	if w.conn != nil {
		w.conn.close()
		w.conn = nil
	}
	with := r.req.With
	if r.req.Hook {
		r.mu.Lock()
		w.token, w.expecting, w.wiping = randomHex(16), true, wipe
		r.mu.Unlock()
		with = append([]string{r.name}, with...)
	}
	if err := w.open(r.ctx, with); err != nil {
		r.stop(fmt.Sprintf("launching on %s: %v", w.target, err))
		return false
	}
	if !r.req.Hook {
		w.conn = w.connectOutside()
		return true
	}
	for {
		select {
		case c := <-w.conns:
			r.mu.Lock()
			current := c.token == w.token
			r.mu.Unlock()
			if !current {
				c.close()
				continue
			}
			w.conn = c
			return true
		case <-r.done:
			return false
		case <-time.After(r.t.Connect):
			r.stop("the library never called back from " + w.target)
			return false
		}
	}
}

func (w *walker) relaunch() bool {
	r := w.run
	w.relaunches++
	w.barren++
	switch {
	case r.stopped():
		return false
	case w.barren > maxBarren:
		r.stop(fmt.Sprintf("%s stopped getting anywhere after a launch", w.target))
		return false
	case w.relaunches > maxRelaunches:
		r.stop(fmt.Sprintf("relaunched %s %d times", w.target, maxRelaunches))
		return false
	}
	w.last, w.prompted = move{action: "relaunch"}, false
	return w.launch(false)
}

func (w *walker) next(wait time.Duration) (*observation, error) {
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-w.run.done:
		return nil, errStopped
	default:
	}
	select {
	case o, ok := <-w.conn.in:
		if !ok {
			return nil, errLost
		}
		hurry()
		return o, nil
	case <-w.run.done:
		return nil, errStopped
	case <-t.C:
		return nil, errLost
	}
}

// lost records the control that was pressed when the app crashed or hung.
func (w *walker) lost() {
	r := w.run
	r.mu.Lock()
	defer r.mu.Unlock()
	w.pressing = false
	w.boundaryLocked("lost")
}

func (w *walker) boundaryLocked(why string) {
	if w.run.stopped() {
		return
	}
	if w.last.control != nil {
		b, k := w.run.brain, controlKey(w.atCtl, w.last.control.Name)
		// A prompt can come up late and swallow the press after the one that
		// caused it. iOS asks for a permission once, so after the first prompt
		// the control gets another try.
		if b.prompts[k]++; why == "prompt" && b.prompts[k] == 1 {
			delete(b.tried, k)
		} else {
			b.avoid[k] = true
		}
	}
	w.run.addLocked(step{Target: w.target, Action: w.last.action, Control: w.last.control,
		From: w.at, FromController: w.atCtl, Boundary: why})
	w.last = move{action: "change"}
}

// handle takes a settled observation and answers with the next action. A nil
// reply means the app was relaunched instead.
func (w *walker) handle(o *observation) (*reply, error) {
	r := w.run
	if len(o.Problems) > 0 {
		r.stop("the library can't run here: missing " + strings.Join(o.Problems, ", "))
		return nil, errStopped
	}
	gone := w.entry != nil && o.Result == "gone"
	missed := w.retry(gone)
	if !o.Active {
		if gone { // the control changed before the prompt came up, so it isn't what raised it
			r.mu.Lock()
			r.addLocked(step{Target: w.target, Action: w.last.action, Control: w.last.control,
				From: w.at, FromController: w.atCtl, Gone: true, Missed: missed})
			r.mu.Unlock()
			w.last = move{action: "change"}
		}
		return w.prompt()
	}
	w.prompted = false
	if !w.joined {
		w.joined = true
		r.mu.Lock()
		if r.ready++; r.ready == len(r.walkers) {
			r.started = time.Now()
			r.last = r.started
			close(r.begin)
			r.notifyLocked()
		}
		r.mu.Unlock()
		select {
		case <-r.begin:
		case <-r.done:
			return nil, errStopped
		}
	}

	key := o.stateKey()
	blocked := r.app.blockedController(o)
	looked := w.looking
	w.looking = false
	if looked && o.Result != "uncovered" && key == w.at && o.Sig == w.atSig && blocked == "" {
		return w.decide(o, "change")
	}
	s := step{Target: w.target, Action: w.last.action, Control: w.last.control, From: w.at, FromController: w.atCtl,
		To: key, Controller: o.Controller, Sig: o.Sig, Alert: o.IsAlert, Sheet: o.Sheet, Timeout: o.Timeout,
		Gone: o.Result == "gone", Missed: missed, SettleMs: o.SettleMs}
	if o.Result == "uncovered" {
		s.Action = "dismiss"
	}

	r.mu.Lock()
	if r.stopped() {
		r.mu.Unlock()
		return nil, errStopped
	}
	if c := w.last.control; c != nil {
		k := controlKey(w.atCtl, c.Name)
		switch {
		case blocked != "":
			r.brain.avoid[k] = true
		case !s.Gone:
			r.brain.led(w.atCtl, c.Name, o.Controller)
		}
		// UIKit keeps an app's alert hidden while iOS brings up a prompt of its
		// own, so what the control opens has yet to be seen.
		hidden := o.IsAlert && len(o.Controls) == 0 && !o.Remote
		if (s.Gone || hidden) && w.last.fresh && blocked == "" {
			if r.brain.gone[k]++; r.brain.gone[k] < 3 {
				delete(r.brain.tried, k)
			}
		}
	}
	if (!r.req.Hook || w.android()) && r.req.Replay == nil {
		w.cover(o, s.Gone)
	}
	s.New = !r.brain.keys[key]
	r.brain.keys[key], r.brain.sigs[o.Sig] = true, true
	w.pressing = blocked == "" && (w.pressing || s.New)
	if blocked != "" {
		s.Boundary = "blocked"
	}
	var h *hold
	if s.New && blocked == "" && r.req.Hold {
		s.Held = true
		h = &hold{n: len(r.steps) + 1, release: make(chan struct{}), same: make(chan bool, 1)}
		w.hold = h
	}
	r.addLocked(s)
	r.mu.Unlock()
	was := w.last.action
	cause := ""
	if w.last.control != nil {
		cause = controlKey(w.atCtl, w.last.control.Name)
	}
	w.at, w.atCtl, w.atSig = key, o.Controller, o.Sig

	if blocked != "" {
		return w.leave(o, blocked, was)
	}
	w.barren = 0
	if h != nil {
		now, err := w.await(h)
		if err != nil {
			return nil, err
		}
		// The app ran on while the step was held, so what is on screen now is
		// judged from the start unless it is still the same allowed state.
		covered := now.Active && r.app.blockedController(now) != ""
		same := now.Active && now.stateKey() == key && !covered
		h.same <- same
		if !same {
			if covered && cause != "" {
				r.mu.Lock()
				r.brain.avoid[cause] = true
				r.mu.Unlock()
			}
			w.last = move{action: "change"}
			return w.handle(now)
		}
		o = now
	}
	return w.decide(o, was)
}

const maxDead = 3

// cover looks for a screen that something was put on top of. The controls that
// did nothing there get another try, from the start.
func (w *walker) cover(o *observation, gone bool) {
	c, b := w.last.control, w.run.brain
	switch {
	case c == nil || o.Controller != w.atCtl:
		w.changed, w.dead = false, nil
	case gone:
	case o.Sig != w.atSig:
		w.changed, w.dead, w.came = c.Kind != "scroll", nil, map[string]bool{}
		for i := range o.Controls {
			if name := o.Controls[i].Name; !b.known[o.Controller][name] {
				w.came[name] = true
			}
		}
	case w.changed:
		w.dead = append(w.dead, w.last)
	}
	if len(w.dead) == maxDead {
		w.uncover()
	}
}

// uncover gives what did nothing on this screen another try, and says whether
// there was any. A control gets only one: when it does nothing again, it is the
// control and not a cover.
func (w *walker) uncover() bool {
	b := w.run.brain
	var back []string
	for _, m := range w.dead {
		k := controlKey(w.atCtl, m.control.Name)
		if b.again[k] {
			w.changed, w.dead = false, nil
			return false
		}
		if m.fresh && !w.came[m.control.Name] {
			back = append(back, k)
		}
	}
	for _, k := range back {
		b.again[k] = true
		delete(b.tried, k)
	}
	w.covered = len(back) > 0
	w.changed, w.dead = false, nil
	return w.covered
}

// await holds the walk until the caller releases it, then looks again.
func (w *walker) await(h *hold) (*observation, error) {
	select {
	case <-h.release:
	case <-w.run.done:
		return nil, errStopped
	case <-w.conn.gone:
		w.run.mu.Lock()
		w.hold = nil
		w.run.mu.Unlock()
		h.same <- false
		return nil, errLost
	case <-time.After(w.run.t.Hold):
		w.run.stop(fmt.Sprintf("step %d was held and nobody released it", h.n))
		return nil, errStopped
	}
	if err := w.conn.send(reply{Op: "observe"}); err != nil {
		h.same <- false
		return nil, errLost
	}
	o, err := w.next(w.silence())
	if err != nil {
		h.same <- false
	}
	return o, err
}

// leave gets off a screen the app file names without pressing anything on it.
func (w *walker) leave(o *observation, blocked, was string) (*reply, error) {
	switch was {
	case "launch", "relaunch":
		w.run.stop(fmt.Sprintf("the app opens on %s, which its app file blocks", blocked))
		return nil, errStopped
	case "reset":
		if !w.relaunch() {
			return nil, errStopped
		}
		return nil, nil
	}
	w.last = move{action: "reset"}
	return &reply{Op: "reset"}, nil
}

func (w *walker) decide(o *observation, was string) (*reply, error) {
	r := w.run
	r.mu.Lock()
	var usable []*control
	index := map[*control]int{}
	for i := range o.Controls {
		c := &o.Controls[i]
		if why := r.app.skip(o, c, r.req.Switches); why != "" {
			r.skips[skipped{o.Controller, c.Name, why}] = true
			continue
		}
		index[c] = i
		usable = append(usable, c)
	}
	r.brain.see(o, usable)
	w.pressing = false
	for {
		// With nothing left to try, what another simulator is on may still add
		// something. This one keeps walking meanwhile, but not while a step is
		// held: that can take long, and would use up the steps.
		held := false
		if r.req.Replay == nil && len(r.brain.frontier()) == 0 && (o.Remote || !r.brain.offers(o, usable)) && !w.covered && r.issued < r.req.Steps {
			busy := false
			for _, other := range r.walkers {
				busy = busy || other.pressing
				held = held || other.hold != nil
			}
			if !busy && !held && !w.uncover() {
				r.stopLocked("nothing left to press")
			}
		}
		if r.stopped() {
			r.mu.Unlock()
			return nil, errStopped
		}
		if !held && time.Since(w.checked) < r.t.Stale {
			break
		}
		r.mu.Unlock()
		select {
		case <-time.After(5 * time.Millisecond): // held, or loupe is slow to confirm the claim
		case <-r.done:
		}
		r.mu.Lock()
	}
	var pick *control
	fresh, over, why := false, r.issued >= r.req.Steps, "step budget"
	if r.req.Replay != nil {
		p, c, look, ok := w.followLocked(o, usable)
		if look {
			w.last, w.looking = move{action: "change"}, true
			r.mu.Unlock()
			out := &reply{Op: "observe"}
			if p.On != o.Controller {
				out.On = p.On
			}
			return out, nil
		}
		if c != nil {
			w.entry = &p
		}
		pick, over, why = c, !ok, "end of the replay"
		if p.Action == "reset" {
			was = "" // the list asks for it, so it is no sign of a dead end
		}
	}
	if over {
		// The others may still have a step settling.
		if r.finished++; r.finished == len(r.walkers) {
			r.stopLocked(why)
		}
		r.mu.Unlock()
		return &reply{Op: "stop"}, nil
	}
	covered := w.covered
	w.covered = false
	if r.req.Replay == nil && !o.Remote && !covered { // another process's view covers the app
		pick, fresh = w.policy.choose(r.brain, o, usable, was == "reset")
	}
	if pick == nil && was == "reset" {
		r.mu.Unlock()
		if !w.relaunch() {
			return nil, errStopped
		}
		return nil, nil
	}
	r.issued++
	w.pressing = fresh
	r.mu.Unlock()
	if pick == nil {
		w.last = move{action: "reset"}
		return &reply{Op: "reset"}, nil
	}
	w.last = move{action: "press", control: pick, fresh: fresh}
	if pick.Kind == "scroll" {
		w.last.action = "scroll"
	}
	return &reply{Op: "press", Index: index[pick], Numbers: r.app.numbers()}, nil
}

// dismissals are buttons that decline an iOS prompt, tried in this order. OK
// is last: it is the only button on an alert that asks nothing.
var dismissals = []string{"Don’t Allow", "Don't Allow", "Not Now", "Cancel", "Close", "OK"}

// prompt deals with the system covering the app: a permission alert, a passcode
// sheet, another app. Nothing is pressed in the app until it is active again.
func (w *walker) prompt() (*reply, error) {
	r := w.run
	r.mu.Lock()
	w.pressing = false
	if !w.prompted {
		w.boundaryLocked("prompt")
	}
	r.mu.Unlock()
	again := w.prompted
	w.prompted = true
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	declined, err := r.loupe.decline(ctx, r.who, w.target)
	if errors.Is(err, errPerson) {
		r.stop(fmt.Sprintf("%s shows a prompt that loupe leaves to a person", w.target))
		return nil, errStopped
	}
	// Android brings a prompt that is still up to the front instead of launching
	// the app under it, so even one too many is declined first. Without the hook
	// it can be another app, which won't go away by itself.
	if again || !declined && !r.req.Hook {
		if !w.relaunch() {
			return nil, errStopped
		}
		return nil, nil
	}
	return &reply{Op: "observe", Ms: r.t.Dismiss.Milliseconds()}, nil
}

// agentConn is one launch of the app: the open connection from the library
// inside it, or outside, which speaks the same way.
type agentConn struct {
	token string
	in    chan *observation // closed when the app goes away
	gone  chan struct{}
	write func([]byte) error
	close func()
}

func (c *agentConn) send(m reply) error {
	b, _ := json.Marshal(m)
	return c.write(append(b, '\n'))
}
