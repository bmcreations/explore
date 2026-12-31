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
	"syscall"
)

// packageRe is what a bundle ID may contain. It also keeps a package name from
// leaving the app file directories.
var packageRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,154}$`)

// appFile says what explore must leave alone in one app. A run needs one: the
// person who writes it is the one who has looked at what the app can do.
type appFile struct {
	// Controllers are view controllers on which nothing is pressed. An entry
	// matches any class name containing it, so Checkout also covers
	// MyApp.CheckoutViewController and a SwiftUI host of CheckoutView.
	Controllers []string `json:"controllers"`
	// Controls are controls never pressed: any with an entry in its class, its
	// text or an identifier, its own or that of something inside it.
	Controls []string `json:"controls"`
	// AppGroups are containers that "wipe" empties along with the app's own.
	AppGroups []string `json:"appGroups"`
	// Packages are the bundle IDs a repo's file is for. Any other app file has
	// its bundle ID in its name.
	Packages []string `json:"packages"`

	from []string // the files this was read from
}

type appFiles struct{ dirs []string }

// projectFile is a repo's app file. Loupe's extensions share .loupe, so a repo
// has one place for all of them.
const projectFile = ".loupe/explore.json"

// load merges the package's file from every directory and from the project, so
// each adds to the others and none can loosen another. The project is the
// directory the caller names or, when they name none, the one they called from.
// Only a named one has to have a file for the package.
func (a appFiles) load(pkg, project, cwd string) (*appFile, error) {
	if !packageRe.MatchString(pkg) {
		return nil, fmt.Errorf("package %q is not a bundle ID", pkg)
	}
	from := project
	if !filepath.IsAbs(from) { // also when it is empty
		from = filepath.Join(cwd, from)
	}
	if project != "" && !filepath.IsAbs(from) {
		return nil, fmt.Errorf("project %q must be a full path: only loupe ext call says which directory it runs in", project)
	}
	out := &appFile{}
	add := func(path string, f *appFile) {
		out.Controllers = append(out.Controllers, f.Controllers...)
		out.Controls = append(out.Controls, f.Controls...)
		out.AppGroups = append(out.AppGroups, f.AppGroups...)
		out.from = append(out.from, path)
	}
	for _, dir := range a.dirs {
		path := filepath.Join(dir, pkg+".json")
		f, err := readAppFile(path)
		if err != nil {
			return nil, err
		}
		if f != nil {
			add(path, f)
		}
	}
	missing := ""
	if filepath.IsAbs(from) {
		path, f, err := findProject(from, pkg)
		switch {
		case err != nil:
			return nil, err
		case f != nil:
			add(path, f)
		case path != "":
			missing = fmt.Sprintf("%s doesn't have %s in its packages", path, pkg)
		case project != "":
			missing = fmt.Sprintf("no %s in %s or above it in its repo", projectFile, from)
		}
	}
	if missing != "" && (project != "" || len(out.from) == 0) {
		return nil, errors.New(missing)
	}
	if len(out.from) == 0 {
		return nil, fmt.Errorf("no app file for %s: write %s in the app's repo, or %s, naming the view controllers explore must leave alone",
			pkg, projectFile, filepath.Join(a.dirs[len(a.dirs)-1], pkg+".json"))
	}
	return out, nil
}

// readAppFile returns nil when there is no such file.
func readAppFile(path string) (*appFile, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return nil, nil
	}
	if err != nil { // what can't be read may block something
		return nil, err
	}
	f := &appFile{}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Controllers == nil {
		return nil, fmt.Errorf(`%s: "controllers" is missing; write [] if there is nothing to leave alone`, path)
	}
	for _, e := range slices.Concat(f.Controllers, f.Controls) {
		if strings.TrimSpace(e) == "" {
			return nil, fmt.Errorf("%s: an empty entry would match everything", path)
		}
	}
	return f, nil
}

// findProject returns the nearest project file for the package, looking in dir
// and then upwards to the top of its repo. When the only ones there are for
// other apps, it returns the path of the nearest and no file.
func findProject(dir, pkg string) (string, *appFile, error) {
	other := ""
	for dir = filepath.Clean(dir); ; dir = filepath.Dir(dir) {
		path := filepath.Join(dir, projectFile)
		f, err := readAppFile(path)
		if err != nil {
			return "", nil, err
		}
		if f != nil && slices.Contains(f.Packages, pkg) {
			return path, f, nil
		}
		if f != nil && other == "" {
			other = path
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil || dir == filepath.Dir(dir) {
			return other, nil, nil
		}
	}
}

// blockedController returns the controller on screen that the file names.
func (f *appFile) blockedController(o *observation) string {
	for _, v := range append([]string{o.Controller}, o.Visible...) {
		for _, e := range f.Controllers {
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

var dismissText = regexp.MustCompile(`(?i)^(cancel|close|dismiss|no|not now|don['’]t allow|back|keep)\b`)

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
