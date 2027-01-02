package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// outside drives an app through loupe alone: it reads the accessibility tree
// and sends touches, the way a person with a screen reader would. Nothing is
// loaded into the app. To the walker it is the same connection the library
// makes, observations in and replies out.
type outside struct {
	w     *walker
	place place
	pid   int          // Android: the process in front, to notice the system replacing a crashed one
	shown *observation // what the walker was last told
	seen  time.Time    // when that was on screen

	state, previous, twoBack string // current key and the two preceding changes since launch
}

func (w *walker) android() bool { return strings.HasPrefix(w.target, "avd:") }

// connectOutside begins driving an app that was just launched.
func (w *walker) connectOutside() *agentConn {
	ctx, cancel := context.WithCancel(w.run.ctx)
	replies := make(chan reply, 1)
	c := &agentConn{in: make(chan *observation, 1), gone: make(chan struct{}),
		write: func(b []byte) error {
			var m reply
			if err := json.Unmarshal(b, &m); err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return errLost
			case replies <- m:
				return nil
			}
		}}
	c.close = func() { cancel(); <-c.gone } // nothing touches the device after it
	d := &outside{w: w, place: place{android: w.android()}}
	go func() {
		defer func() { cancel(); close(c.gone); close(c.in) }()
		o := d.launched(ctx)
		for o != nil {
			select {
			case c.in <- o:
			case <-ctx.Done():
				return
			}
			select {
			case m := <-replies:
				o = d.do(ctx, m)
			case <-ctx.Done():
				return
			}
		}
	}()
	return c
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// launched waits for the first look at an app that was just started.
func (d *outside) launched(ctx context.Context) *observation {
	d.place.root, d.pid = "", 0
	d.state, d.previous, d.twoBack = "", "", ""
	if !sleep(ctx, time.Duration(*d.w.run.req.WarmupMs)*time.Millisecond) {
		return nil
	}
	return d.settle(ctx, nil, d.w.run.t.Silent, false)
}

// do carries out a reply. nil means the app is gone, or the walk is over.
func (d *outside) do(ctx context.Context, m reply) *observation {
	r := d.w.run
	switch m.Op {
	case "observe":
		return d.settle(ctx, nil, max(time.Duration(m.Ms)*time.Millisecond, r.t.Away), m.Ms > 0)
	case "reset":
		// Every screen between here and the first one would have to know its way
		// back, so starting again is the one that always works.
		if d.w.open(ctx, d.w.run.req.With) != nil {
			return nil
		}
		return d.launched(ctx)
	case "press":
		return d.press(ctx, m.Index)
	}
	return nil
}

func (d *outside) press(ctx context.Context, i int) *observation {
	r := d.w.run
	if d.shown == nil || i < 0 || i >= len(d.shown.Controls) {
		return nil
	}
	c, from := d.shown.Controls[i], d.shown.Controller
	if time.Since(d.seen) > r.t.Fresh {
		now := d.settle(ctx, nil, r.t.Away, false)
		if now == nil {
			return nil
		}
		if !now.Active || now.Controller != from || !stillThere(now, &c) {
			now.Result = "gone"
			return now
		}
	}
	result := "ok"
	if err := r.loupe.act(ctx, r.who, d.w.target, &c); err != nil {
		var refused *apiError
		if !errors.As(err, &refused) {
			return nil // nobody knows whether it was pressed
		}
		// A prompt came up first, or loupe wouldn't. When the claim is the reason,
		// keepClaim ends the run.
		result = "gone"
	}
	o := d.settle(ctx, &c, r.t.Away, false)
	if o != nil {
		o.Result = result
	}
	return o
}

func stillThere(o *observation, c *control) bool {
	for i := range o.Controls {
		if n := &o.Controls[i]; n.Name == c.Name && n.Frame == c.Frame {
			return true
		}
	}
	return false
}

// settle looks until the screen has stopped changing, and at least for React after a press.
// away is how long something other than the app may be in front before that is
// what it reports. A prompt is reported at once, unless it was just answered.
// nil means the app is gone.
func (d *outside) settle(ctx context.Context, pressed *control, away time.Duration, answered bool) *observation {
	r := d.w.run
	began := time.Now()
	last, since := "", began // what the screen looked like, and since when
	heard, home := began, began
	var react time.Duration
	if pressed != nil {
		react = r.t.React
	}
	wait := react
	for ctx.Err() == nil {
		doc, front, err := d.look(ctx)
		now := time.Now()
		if err != nil {
			if last = ""; now.Sub(heard) > r.t.Silent {
				return nil
			}
			sleep(ctx, r.t.Poll)
			continue
		}
		heard = now
		if !d.active(doc, front) {
			running, err := r.loupe.running(ctx, r.who, d.w.target, r.req.Package)
			if err == nil && !running || d.replaced(front) {
				return nil
			}
			if last = ""; now.Sub(home) >= away || doc.Prompt != nil && !answered {
				return &observation{Result: "ok", SettleMs: ms(now.Sub(began))}
			}
			sleep(ctx, r.t.Poll)
			continue
		}
		home = now
		d.pid = front.PID
		look := front.Activity + sigOf(everything(doc), true)
		if look != last {
			last, since, wait = look, now, react
		}
		calm := now.Sub(since) >= r.t.Steady && now.Sub(began) >= wait
		if late := now.Sub(began) > r.t.Settle; calm || late {
			d.place.activity, d.place.width, d.place.height = front.Activity, doc.Width, doc.Height
			o := d.place.read(doc)
			key := o.stateKey()
			// A menu can linger, then expose the underlying screen before
			// its destination appears. Dismissing a banner in the menu
			// can put that screen two state changes back.
			if pressed != nil && pressed.Kind == "view" && d.previous != "" && !late {
				switch key {
				case d.state:
					wait = react + r.t.Steady
				case d.previous, d.twoBack:
					wait = react + 3*r.t.Steady
				}
				if now.Sub(began) < wait {
					sleep(ctx, r.t.Poll)
					continue
				}
			}
			if key != d.state {
				d.twoBack, d.previous, d.state = d.previous, d.state, key
			}
			o.Timeout, o.SettleMs = !calm, ms(now.Sub(began))
			if d.place.root == "" {
				d.place.root = o.Controller
			}
			d.shown, d.seen = o, now
			return o
		}
		sleep(ctx, r.t.Poll)
	}
	return nil
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func everything(doc *uiDoc) (all []flat) {
	var walk func(ns []uiNode, depth int)
	walk = func(ns []uiNode, depth int) {
		for i := range ns {
			all = append(all, flat{uiNode: &ns[i], depth: depth})
			walk(ns[i].Children, depth+1)
		}
	}
	walk(doc.Nodes, 0)
	return all
}

// look reads the tree, and on Android which activity it belongs to: the tree
// doesn't say.
func (d *outside) look(ctx context.Context) (*uiDoc, foreground, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r := d.w.run
	var front foreground
	failed := make(chan error, 1)
	if d.place.android {
		go func() {
			var err error
			front, err = r.loupe.foreground(ctx, r.who, d.w.target)
			failed <- err
		}()
	} else {
		failed <- nil
	}
	doc, err := r.loupe.ui(ctx, r.who, d.w.target)
	if e := <-failed; err == nil {
		err = e
	}
	if err == nil && len(doc.Nodes) == 0 {
		err = errors.New("nothing on screen")
	}
	return doc, front, err
}

// active says whether the app itself is in front. A simulator only gives the
// name of the app in front, so the first one seen after the launch is taken to
// be the one launched. iOS itself has no name.
func (d *outside) active(doc *uiDoc, front foreground) bool {
	if doc.Prompt != nil {
		return false
	}
	if d.place.android {
		return front.Package == d.w.run.req.Package && !d.replaced(front)
	}
	name := strings.TrimSpace(doc.Nodes[0].Text)
	if name != "" && d.w.appName == "" {
		d.w.appName = name
	}
	return name != "" && name == d.w.appName
}

// replaced says whether Android has started the app again after a crash.
func (d *outside) replaced(front foreground) bool {
	return d.place.android && d.pid != 0 && front.Package == d.w.run.req.Package && front.PID != d.pid
}
