package main

import (
	"encoding/json"
	"errors"
)

// androidApp is one launch of an Android app with the hook. The library there sends
// the tree of what is on screen, and it is read the same way as loupe's, so an
// app has the same screens and controls with the hook and without.
type androidApp struct {
	place place
	shown *observation // what the walker was last told
}

// read turns a line from the library into an observation.
func (d *androidApp) read(line []byte) (*observation, error) {
	var m struct {
		Problems []string
		Active   bool
		Result   string
		Timeout  bool
		SettleMs float64
		Screen   struct {
			uiDoc
			Activity  string
			Fragments []string
		}
	}
	if err := json.Unmarshal(line, &m); err != nil {
		return nil, err
	}
	o := &observation{}
	if m.Active {
		s := &m.Screen
		if s.Activity == "" || len(s.Nodes) == 0 {
			return nil, errors.New("a screen without an activity or without anything on it")
		}
		d.place.activity, d.place.width, d.place.height = s.Activity, s.Width, s.Height
		o = d.place.read(&s.uiDoc)
		o.Visible = append(o.Visible, s.Fragments...)
		if d.place.root == "" {
			d.place.root = o.Controller
		}
	}
	o.Problems, o.Active, o.Result, o.Timeout, o.SettleMs = m.Problems, m.Active, m.Result, m.Timeout, m.SettleMs
	d.shown = o
	return o, nil
}

// reply puts a press in the library's terms: a place in the tree it sent.
func (d *androidApp) reply(b []byte) ([]byte, error) {
	var m struct {
		reply
		Kind string `json:"kind,omitempty"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m.Op == "press" {
		if d.shown == nil || m.Index < 0 || m.Index >= len(d.shown.Controls) {
			return nil, errLost
		}
		c := &d.shown.Controls[m.Index]
		m.Index, m.Kind = c.node, c.Kind
	}
	b, err := json.Marshal(m)
	return append(b, '\n'), err
}
