package main

import (
	"hash/fnv"
	"sort"
	"strconv"
)

// control is something a finger could press right now: a hit test at its
// centre lands on it.
type control struct {
	Name  string `json:"name"` // class, label and ordinal; unique within an observation
	Kind  string `json:"kind"` // view, element (accessibility), switch, scroll or back
	Class string `json:"class"`
	ID    string `json:"id,omitempty"`
	Label string `json:"label,omitempty"`
	// Spoken is every text inside it plus what VoiceOver reads. It is only
	// used to decide what not to press.
	Spoken string `json:"spoken,omitempty"`
	// IDs is every accessibility identifier inside it, for the same purpose.
	IDs []string `json:"ids,omitempty"`
	// Classes is the class of every view inside it, also for that.
	Classes []string `json:"classes,omitempty"`
	// Cut is set when it holds more text than Spoken does.
	Cut         bool       `json:"cut,omitempty"`
	Destructive bool       `json:"destructive,omitempty"` // an alert button iOS draws in red
	Frame       [4]float64 `json:"frame"`                 // x, y, width, height: window points with the hook on iOS, device pixels otherwise
	// Refuse is why it is never pressed, app file or not. Only place.read sets it.
	Refuse string `json:"-"`
	node   int    // its place in the tree it was read from
}

// observation is what the library, or outside, sends once the app has settled.
type observation struct {
	// Problems lists private API the library needs and could not find. It is
	// sent once, on the first observation of a launch.
	Problems []string `json:"problems,omitempty"`

	Active     bool     `json:"active"`
	Controller string   `json:"controller"`      // on Android and without the hook, a name made from what is on screen
	Visible    []string `json:"visible"`         // every view controller on screen
	Alert      string   `json:"alert,omitempty"` // an alert's title and message
	IsAlert    bool     `json:"isAlert,omitempty"`
	AlertCut   bool     `json:"alertCut,omitempty"` // Alert isn't all of it
	Sheet      bool     `json:"sheet,omitempty"`
	Remote     bool     `json:"remote,omitempty"` // shows another process's view
	Sig        string   `json:"sig"`              // everything visible, flags included

	// Result is what became of the last press: ok, or gone when the control
	// or its screen had changed and nothing was pressed.
	Result   string    `json:"result"`
	Timeout  bool      `json:"timeout,omitempty"`
	SettleMs float64   `json:"settleMs"`
	Controls []control `json:"controls"`
}

// stateKey names a state: the controller plus the identifiers of the controls
// a finger can reach, or their labels when none has an identifier. Text, list
// contents and switch positions don't change it.
func (o *observation) stateKey() string {
	ids, labels := map[string]bool{}, map[string]bool{}
	for _, c := range o.Controls {
		switch {
		case c.Kind == "scroll":
		case c.ID != "":
			ids[c.Class+"#"+c.ID] = true
		default:
			labels[c.Class+"@"+c.Label] = true
		}
	}
	use := ids
	if len(use) == 0 {
		use = labels
	}
	names := make([]string, 0, len(use))
	for n := range use {
		names = append(names, n)
	}
	sort.Strings(names)
	h := fnv.New64a()
	h.Write([]byte(o.Controller))
	for _, n := range names {
		h.Write([]byte{0})
		h.Write([]byte(n))
	}
	return strconv.FormatUint(h.Sum64(), 16)
}
