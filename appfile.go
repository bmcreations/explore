package main

import (
	"crypto/sha256"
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
	// Packages are the bundle IDs and Android packages a repo's file is for. Any
	// other app file has its app in its name.
	Packages []string `json:"packages"`

	byController bool     // which of Controllers and Screens this run goes by
	from         []string // the files this was read from
}

type appFiles struct{ dirs []string }

type protection struct {
	Value  string `json:"value"`
	Source string `json:"source"`
}

// A draft changes its source when saved. Bind the digest to what the walk
// will use, including which list it checks, independently of file paths.
func (f *appFile) digest(pkg string) string {
	b, _ := json.Marshal(struct {
		Package      string
		ByController bool
		Rules        *appFile
	}{pkg, f.byController, f})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// projectFile is a repo's app file. Loupe's extensions share .loupe, so a repo
// has one place for all of them.
const projectFile = ".loupe/explore.json"

// load merges the package's file from every directory and from the project, so
// each adds to the others and none can loosen another. The project is the
// directory the caller names or, when they name none, the one they called from.
// Only a named one has to have a file for the package. Controllers or Screens
// must be in every file, whichever this kind of run goes by: the other would
// silently guard nothing.
func (a appFiles) load(pkg, project, cwd string, byController bool) (*appFile, error) {
	return a.resolve(pkg, project, cwd, byController, nil, nil)
}

func (a appFiles) resolve(pkg, project, cwd string, byController bool, draft json.RawMessage, preview map[string][]protection) (*appFile, error) {
	if !packageRe.MatchString(pkg) {
		return nil, fmt.Errorf("package %q is not a bundle ID or an Android package", pkg)
	}
	from := project
	if !filepath.IsAbs(from) { // also when it is empty
		from = filepath.Join(cwd, from)
	}
	if project != "" && !filepath.IsAbs(from) {
		return nil, fmt.Errorf("project %q must be a full path: only loupe ext call says which directory it runs in", project)
	}
	needs, what := "screens", "screens"
	if byController {
		needs, what = "controllers", "view controllers"
	}
	out := &appFile{byController: byController}
	add := func(path, source string, f *appFile) error {
		if byController && f.Controllers == nil || !byController && f.Screens == nil {
			return fmt.Errorf(`%s: %q is missing, and this run goes by it; write [] if there is nothing to leave alone`, path, needs)
		}
		merge := func(key string, dst *[]string, values []string) {
			*dst = append(*dst, values...)
			if preview != nil {
				for _, v := range values {
					preview[key] = append(preview[key], protection{v, source})
				}
			}
		}
		merge("controllers", &out.Controllers, f.Controllers)
		merge("screens", &out.Screens, f.Screens)
		merge("controls", &out.Controls, f.Controls)
		merge("appGroups", &out.AppGroups, f.AppGroups)
		merge("idleQueues", &out.IdleQueues, f.IdleQueues)
		out.from = append(out.from, path)
		return nil
	}
	for i, dir := range a.dirs {
		path := filepath.Join(dir, pkg+".json")
		f, err := readAppFile(path)
		if err != nil {
			return nil, err
		}
		if f != nil {
			source := "mac"
			if i == 0 { // appDirs puts the shipped files first
				source = "shipped"
			}
			if err := add(path, source, f); err != nil {
				return nil, err
			}
		}
	}
	missing := ""
	if draft != nil {
		f, err := parseAppFile("draft", draft)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(f.Packages, pkg) {
			return nil, fmt.Errorf("draft doesn't have %s in its packages", pkg)
		}
		if err := add("draft", "draft", f); err != nil {
			return nil, err
		}
	} else if filepath.IsAbs(from) {
		path, f, err := findProject(from, pkg)
		switch {
		case err != nil:
			return nil, err
		case f != nil:
			if err := add(path, "project", f); err != nil {
				return nil, err
			}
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
		return nil, fmt.Errorf("no app file for %s: write %s in the app's repo, or %s, with the %s explore must leave alone in %q",
			pkg, projectFile, filepath.Join(a.dirs[len(a.dirs)-1], pkg+".json"), what, needs)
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
	return parseAppFile(path, b)
}

func parseAppFile(path string, b []byte) (*appFile, error) {
	f := &appFile{}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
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
