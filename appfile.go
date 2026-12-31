package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// packageRe is what a bundle ID or an Android package may contain. It also keeps a package name from
// leaving the app file directories.
var packageRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,154}$`)

// appFile says what explore must leave alone in one app. A run needs one: the
// person who writes it is the one who has looked at what the app can do.
type appFile struct {
	// Controllers are view controllers on which nothing is pressed, for a run with
	// the hook on a simulator. An entry matches any class name containing it, so
	// Checkout also covers MyApp.CheckoutViewController and a SwiftUI host of
	// CheckoutView.
	Controllers []string `json:"controllers"`
	// Screens are the same for a run from outside, which can't see view
	// controllers, and for every run on Android. An entry matches a screen with it
	// in the title or a heading, in the identifier of anything on it but a control,
	// or on Android in the class of the activity, or of a fragment with the hook.
	Screens []string `json:"screens"`
	// Controls are controls never pressed: any with an entry in its class, its
	// text or an identifier, its own or that of something inside it.
	Controls []string `json:"controls"`
	// AppGroups are containers that "wipe" empties along with the app's own.
	AppGroups []string `json:"appGroups"`
	// IdleQueues are dispatch queues that never run in fast mode, by how their
	// label starts. They are for work no screen depends on, like a log file.
	IdleQueues []string `json:"idleQueues"`

	byController bool // which of Controllers and Screens this run goes by
}

type appFiles struct{ dirs []string }

// load merges the package's file from every directory, so your own file adds
// to a shipped one and can't loosen it. Controllers or Screens must be there,
// whichever this kind of run goes by: the other would silently guard nothing.
func (a appFiles) load(pkg string, byController bool) (*appFile, error) {
	if !packageRe.MatchString(pkg) {
		return nil, fmt.Errorf("package %q is not a bundle ID or an Android package", pkg)
	}
	var out *appFile
	needs, what := "screens", "screens"
	if byController {
		needs, what = "controllers", "view controllers"
	}
	for _, dir := range a.dirs {
		path := filepath.Join(dir, pkg+".json")
		b, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var f appFile
		dec := json.NewDecoder(strings.NewReader(string(b)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&f); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if byController && f.Controllers == nil || !byController && f.Screens == nil {
			return nil, fmt.Errorf(`%s: %q is missing, and this run goes by it; write [] if there is nothing to leave alone`, path, needs)
		}
		for _, e := range slices.Concat(f.Controllers, f.Screens, f.Controls) {
			if strings.TrimSpace(e) == "" {
				return nil, fmt.Errorf("%s: an empty entry would match everything", path)
			}
		}
		for _, q := range f.IdleQueues {
			if strings.TrimSpace(q) == "" || strings.ContainsAny(q, ",\x00") {
				return nil, fmt.Errorf("%s: %q can't be an idle queue: write the start of its label, without a comma", path, q)
			}
		}
		if out == nil {
			out = &appFile{byController: byController}
		}
		out.Controllers = append(out.Controllers, f.Controllers...)
		out.Screens = append(out.Screens, f.Screens...)
		out.Controls = append(out.Controls, f.Controls...)
		out.AppGroups = append(out.AppGroups, f.AppGroups...)
		out.IdleQueues = append(out.IdleQueues, f.IdleQueues...)
	}
	if out == nil {
		return nil, fmt.Errorf("no app file for %s: write %s with the %s explore must leave alone in %q",
			pkg, filepath.Join(a.dirs[len(a.dirs)-1], pkg+".json"), what, needs)
	}
	return out, nil
}

// blockedController returns what is on screen that the file names.
func (f *appFile) blockedController(o *observation) string {
	entries := f.Screens
	if f.byController {
		entries = f.Controllers
	}
	for _, v := range append([]string{o.Controller}, o.Visible...) {
		for _, e := range entries {
			if strings.Contains(v, e) {
				return v
			}
		}
	}
	return ""
}

// riskyText matches wording that tends to cost money or data. It reads English
// only and misses a button that says "Confirm", so the app file is the guard
// and this is the net under it. Matching inside words is deliberate:
// identifiers look like confirmSendButton.
var riskyText = regexp.MustCompile(`(?i)delete|remove|erase|wipe|clear|reset|deactivate|log[ _-]?out|sign[ _-]?out|pay|send|buy|purchase|check[ _-]?out|\border\b|donate|tip\b|subscribe|withdraw|transfer|publish`)

var dismissText = regexp.MustCompile(`(?i)^(cancel|close|dismiss|no|not now|don['’]t allow|never ?mind|back|keep)\b`)

// numbers says whether an entry could match a control for its number alone.
func (f *appFile) numbers() bool {
	return slices.ContainsFunc(f.Controls, func(e string) bool {
		return strings.Contains(e, "#") || strings.Trim(e, "0123456789") == ""
	})
}

// skip says why a control must not be pressed, or "" when it may be.
func (f *appFile) skip(o *observation, c *control, switches bool) string {
	texts := append([]string{c.Label, c.Spoken, c.ID}, c.IDs...)
	for _, e := range f.Controls {
		for _, t := range slices.Concat(texts, c.Classes, []string{c.Name, c.Class}) {
			if strings.Contains(t, e) {
				return "app file"
			}
		}
	}
	if c.Refuse != "" {
		return c.Refuse
	}
	if c.Kind == "scroll" {
		return ""
	}
	if c.Kind == "switch" && !switches {
		return "switch"
	}
	// Text too long to have been read whole is not known to be harmless.
	if c.Cut || slices.ContainsFunc(texts, riskyText.MatchString) {
		return "text"
	}
	if c.Destructive {
		return "destructive"
	}
	// "Send $5?" with Cancel and Confirm: the button alone doesn't say.
	if o.IsAlert && (o.AlertCut || riskyText.MatchString(o.Alert)) && !dismissText.MatchString(c.Label) {
		return "alert text"
	}
	return ""
}
