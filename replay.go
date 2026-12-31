package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// press is one entry of a replay: a fixed list of what to press, in order.
// Explore finds the control by On and Name. Label and At are for other tools.
type press struct {
	Action string      `json:"action"`          // press, scroll or reset
	On     string      `json:"on,omitempty"`    // the controller it is pressed on
	Name   string      `json:"name,omitempty"`  // the control's name
	Label  string      `json:"label,omitempty"` // its accessibility label
	At     *[2]float64 `json:"at,omitempty"`    // its centre, in the units of its frame
}

// presses is one list of presses per simulator.
type presses [][]press

// UnmarshalJSON makes null an empty replay, which checkReplay refuses. Read as
// no replay at all, it would start a walk that chooses its own presses.
func (l *presses) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields() // the outer decoder's setting doesn't reach here
	var lists [][]press
	if err := dec.Decode(&lists); err != nil {
		return err
	}
	if lists == nil {
		lists = [][]press{}
	}
	*l = lists
	return nil
}

// replayRequest is a run request that repeats a finished run, for the caller
// to add targets to.
type replayRequest struct {
	Package  string   `json:"package"`
	With     []string `json:"with,omitempty"`
	Seconds  int      `json:"seconds"`
	WarmupMs *int     `json:"warmupMs"`
	Switches bool     `json:"switches"`
	Hook     bool     `json:"hook"`
	Fast     bool     `json:"fast"`
	Headless bool     `json:"headless"`
	Wipe     bool     `json:"wipe"`
	Replay   presses  `json:"replay"` // one list per device
}

func (q *runRequest) checkReplay() error {
	switch {
	case q.Steps != 0 || q.Seed != 0:
		return errors.New("a replay has its own steps: leave out steps and seed")
	case len(q.Replay) != len(q.Targets):
		return fmt.Errorf("the replay has a list for %d devices, and targets names %d", len(q.Replay), len(q.Targets))
	}
	for i, list := range q.Replay {
		if len(list) == 0 {
			return fmt.Errorf("replay list %d is empty", i+1)
		}
		q.Steps += len(list)
		for n, p := range list {
			if p.Action != "reset" && (p.Action != "press" && p.Action != "scroll" || p.Name == "") {
				return fmt.Errorf("replay list %d, entry %d: want a press or scroll with a name, or a reset", i+1, n+1)
			}
		}
	}
	return nil
}

// replay lists what a finished run pressed.
func (r *run) replay() (*replayRequest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.stopped() {
		return nil, errors.New("the run is still going")
	}
	q := &replayRequest{Package: r.req.Package, With: r.req.With, Seconds: r.req.Seconds, WarmupMs: r.req.WarmupMs, Switches: r.req.Switches,
		Hook: r.req.Hook, Fast: r.req.Fast, Headless: r.req.Headless, Wipe: r.req.Wipe, Replay: make(presses, len(r.walkers))}
	at := map[string]int{}
	for i, w := range r.walkers {
		at[w.target] = i
	}
	for _, s := range r.steps {
		if s.Boundary != "" || s.Action == "relaunch" {
			return nil, fmt.Errorf("step %d relaunched the app or met a prompt, a crash or a blocked screen, which a replay can't repeat", s.N)
		}
		p := press{Action: s.Action, On: s.FromController}
		switch {
		case s.Gone || s.Missed || s.Action == "launch" || s.Action == "change" || s.Action == "dismiss":
			continue // nothing was pressed
		case s.Control != nil:
			f := s.Control.Frame
			p.Name, p.Label, p.At = s.Control.Name, s.Control.Label, &[2]float64{f[0] + f[2]/2, f[1] + f[3]/2}
		}
		i := at[s.Target]
		q.Replay[i] = append(q.Replay[i], p)
	}
	for i, list := range q.Replay {
		if len(list) == 0 {
			return nil, fmt.Errorf("%s pressed nothing", r.walkers[i].target)
		}
	}
	return q, nil
}

func (s *server) getReplay(w http.ResponseWriter, _ *http.Request, x *run) {
	q, err := x.replay()
	if err != nil {
		fail(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, q)
}

// retry looks at how the press of the list's last entry went. One whose control
// had changed goes back on the list, and after the third time it is missed.
func (w *walker) retry(gone bool) (missed bool) {
	p := w.entry
	w.entry = nil
	switch {
	case p == nil: // nothing was pressed since, so the count stands
	case !gone:
		w.gone = 0
	case w.gone == 2:
		w.gone, missed = 0, true
	default:
		w.gone++
		w.list = append([]press{*p}, w.list...)
	}
	return missed
}

// followLocked takes the next entry off the walker's list. A control that isn't
// there gets a moment to turn up, and look asks for that. After it the entry is
// recorded as missed, and so is each one after it that isn't there either,
// without another wait: one miss can take a whole screen's presses with it. A
// control the run has learned to avoid counts as not there. ok is false at the
// end of the list.
func (w *walker) followLocked(o *observation, usable []*control) (p press, c *control, look, ok bool) {
	for len(w.list) > 0 {
		p = w.list[0]
		if p.Action != "reset" {
			if p.On == o.Controller && !o.Remote && !w.run.brain.avoid[controlKey(p.On, p.Name)] {
				for _, u := range usable {
					if u.Name == p.Name && (u.Kind == "scroll") == (p.Action == "scroll") {
						c = u
					}
				}
			}
			if c == nil {
				turnup := w.run.t.Turnup
				if w.run.req.Fast { // nothing there waits for an animation
					turnup /= 2
				}
				if w.missing.IsZero() {
					w.missing = time.Now()
				}
				if time.Since(w.missing) < turnup {
					return p, nil, true, true
				}
				w.list, w.gone = w.list[1:], 0
				w.run.addLocked(step{Target: w.target, Action: p.Action, Control: &control{Name: p.Name, Label: p.Label},
					From: w.at, FromController: w.atCtl, Missed: true})
				continue
			}
		}
		w.list, w.missing = w.list[1:], time.Time{}
		return p, c, false, true
	}
	return press{}, nil, false, false
}
