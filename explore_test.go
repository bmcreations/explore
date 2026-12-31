package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestStateKey(t *testing.T) {
	base := observation{Controller: "Settings", Controls: []control{{Kind: "view", Class: "Cell", ID: "a", Label: "On"}, {Kind: "view", Class: "Cell", ID: "b"}}}
	same := observation{Controller: "Settings", Sig: "x", Controls: []control{{Kind: "view", Class: "Cell", ID: "b"}, {Kind: "view", Class: "Cell", ID: "a", Label: "Off"},
		{Kind: "view", Class: "Cell", ID: "a"}, {Kind: "view", Class: "Cell", Label: "no id"}, {Kind: "scroll", Class: "Table", ID: "t"}}}
	if base.stateKey() != same.stateKey() {
		t.Error("text, order, repeats, scroll views and unidentified controls must not change the key")
	}
	more := observation{Controller: "Settings", Controls: append([]control{{Kind: "view", Class: "Cell", ID: "c"}}, base.Controls...)}
	other := observation{Controller: "Home", Controls: base.Controls}
	if base.stateKey() == more.stateKey() || base.stateKey() == other.stateKey() {
		t.Error("another control or controller is another state")
	}
	x := observation{Controller: "A", Controls: []control{{Class: "B", Label: "one"}}}
	y := observation{Controller: "A", Controls: []control{{Class: "B", Label: "two"}}}
	if x.stateKey() == y.stateKey() {
		t.Error("labels must tell states apart when nothing has an identifier")
	}
}

func TestAppFiles(t *testing.T) {
	shipped, mine := t.TempDir(), t.TempDir()
	files := appFiles{dirs: []string{shipped, mine}}
	write := func(dir, pkg, body string) {
		if err := os.WriteFile(filepath.Join(dir, pkg+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for pkg, body := range map[string]string{"none": "", "nokey": `{}`, "empty": `{"controllers":[""]}`, "typo": `{"controllers":[],"control":["x"]}`,
		"allqueues": `{"controllers":[],"idleQueues":[""]}`, "twoqueues": `{"controllers":[],"idleQueues":["a,b"]}`,
		"nulqueue": `{"controllers":[],"idleQueues":["a\u0000"]}`} {
		if body != "" {
			write(shipped, pkg, body)
		}
		if _, err := files.load(pkg, "", "", true); err == nil {
			t.Errorf("%s: loaded", pkg)
		}
	}
	if _, err := files.load("../shipped/none", "", "", true); err == nil || !strings.Contains(err.Error(), "bundle ID") {
		t.Errorf("a path passed for a package: %v", err)
	}
	write(shipped, "a.b", `{"controllers":["Checkout"],"controls":["Import"],"idleQueues":["log"]}`)
	write(mine, "a.b", `{"controllers":["Wallet"],"appGroups":["group.a"],"idleQueues":["trace"]}`)
	f, err := files.load("a.b", "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"My.CheckoutViewController", "My.WalletView"} {
		if f.blockedController(&observation{Controller: "Home", Visible: []string{"Home", c}}) != c {
			t.Errorf("%s behind another controller is not blocked", c)
		}
	}
	if f.blockedController(&observation{Controller: "Home"}) != "" {
		t.Error("Home is blocked")
	}
	if got := strings.Join(f.IdleQueues, ","); got != "log,trace" {
		t.Errorf("idle queues %q", got)
	}
}

func TestSkip(t *testing.T) {
	f := &appFile{Controls: []string{"Import"}}
	plain := &observation{}
	alert := &observation{IsAlert: true, Alert: "Send $5 to Ada?"}
	for _, c := range []struct {
		o        *observation
		c        control
		switches bool
		want     string
	}{
		{plain, control{Name: "Cell|History#1", Label: "History"}, false, ""},
		{plain, control{Name: "Cell|x#1", ID: "ImportRow"}, false, "app file"},
		{plain, control{Name: "cell|x#1", IDs: []string{"row", "ImportRow"}}, false, "app file"},
		{plain, control{Name: "cell|x#1", Class: "ImportCell"}, false, "app file"},
		{plain, control{Label: "Files", Spoken: "Files Import a file"}, false, "app file"},
		{plain, control{Kind: "scroll", ID: "ImportList"}, false, "app file"},
		{plain, control{Name: "cell|x#1", Classes: []string{"UILabel", "Shop.ImportSummaryView"}}, false, "app file"},
		{plain, control{Label: "Go on", Classes: []string{"SendButton"}}, false, ""},
		{plain, control{Label: "Go on", IDs: []string{"deleteIcon"}}, false, "text"},
		{plain, control{Label: "Terms", Spoken: "Terms", Cut: true}, false, "text"},
		{plain, control{Label: "Delete account"}, false, "text"},
		{plain, control{Label: "Log Out"}, false, "text"},
		{plain, control{ID: "confirmSendButton"}, false, "text"},
		{plain, control{Label: "Sign out"}, false, "text"},
		{plain, control{Label: "Erase All"}, false, "text"},
		{plain, control{ID: "placeOrder", Spoken: "Place order"}, false, "text"},
		{plain, control{Label: "Border style"}, false, ""},
		{plain, control{Label: "Go ahead", Destructive: true}, false, "destructive"},
		{plain, control{Label: "Remove", Spoken: "Remove Deletes your account"}, false, "text"},
		{plain, control{Kind: "switch", Label: "Dark"}, false, "switch"},
		{plain, control{Kind: "switch", Label: "Dark"}, true, ""},
		{plain, control{Kind: "scroll", ID: "paymentsList"}, false, ""},
		{alert, control{Label: "Confirm"}, false, "alert text"},
		{alert, control{Label: "Cancel"}, false, ""},
		{&observation{IsAlert: true, Alert: "Terms", AlertCut: true}, control{Label: "Agree"}, false, "alert text"},
	} {
		if got := f.skip(c.o, &c.c, c.switches); got != c.want {
			t.Errorf("%+v: %q, want %q", c.c, got, c.want)
		}
	}
}

func TestPolicy(t *testing.T) {
	b := newBrain()
	b.see(&observation{Controller: "Home"}, []*control{{Name: "a"}, {Name: "b"}})
	b.see(&observation{Controller: "Deep"}, []*control{{Name: "x"}})
	b.led("Home", "a", "Deep")
	b.led("Home", "b", "Home")
	b.tried[controlKey("Home", "a")], b.tried[controlKey("Home", "b")] = true, true
	o := &observation{Controller: "Home", Sig: "1"}
	home := []*control{{Name: "a"}, {Name: "b"}}
	if got, fresh := newPolicy(1, 0).choose(b, o, home, false); got == nil || got.Name != "a" || fresh {
		t.Errorf("chose %+v, want a: it leads to an untried control", got)
	}
	b.avoid[controlKey("Home", "a")] = true
	for range 20 {
		if got, _ := newPolicy(1, 0).choose(b, o, home, true); got == nil || got.Name == "a" {
			t.Fatalf("chose %+v, which leads somewhere explore must not go", got)
		}
	}
	if b.frontier()["Home"] != 0 || len(b.frontier()) != 1 {
		t.Errorf("frontier %v goes through an avoided control", b.frontier())
	}
}

func TestAControlThatStaysAwayIsGivenUp(t *testing.T) {
	b := newBrain()
	b.see(&observation{Controller: "Home"}, []*control{{Name: "a"}, {Name: "rare"}})
	b.tried[controlKey("Home", "a")] = true
	o, p := &observation{Controller: "Home", Sig: "1"}, newPolicy(1, 0)
	for range maxMissed / missedHere {
		if len(b.frontier()) != 1 {
			t.Fatal("it was given up too early")
		}
		if l := b.lost(); len(l) != 0 {
			t.Fatalf("%v is still looked for", l)
		}
		p.choose(b, o, []*control{{Name: "a"}}, true)
	}
	if len(b.frontier()) != 0 {
		t.Error("the walk still looks for it")
	}
	if l := b.lost(); !slices.Equal(l, []skipped{{"Home", "rare", "not found again"}}) {
		t.Errorf("given up on %v", l)
	}
	if got, fresh := p.choose(b, o, []*control{{Name: "a"}, {Name: "rare"}}, false); got == nil || got.Name != "rare" || !fresh {
		t.Errorf("chose %+v, want the control that turned up again", got)
	}
}

func TestARowFurtherDownIsNotGivenUpEarly(t *testing.T) {
	page := func(name string) *observation {
		return &observation{Controller: "List", Sig: name, Controls: []control{{Name: name, Kind: "scroll"}}}
	}
	b, p := newBrain(), newPolicy(1, 0)
	b.see(page("p3"), []*control{{Name: "row"}})
	for range 12 { // three trips from the top through p0 to p2 and back
		p.choose(b, page("p0"), nil, true)
	}
	if len(b.frontier()) != 1 {
		t.Error("a row was given up in looks at another part of its list")
	}
	for range maxMissed {
		p.choose(b, page("p0"), nil, true)
	}
	if len(b.frontier()) != 0 {
		t.Error("the walk looks for the row for ever")
	}
}

func TestRowsLeftFurtherDownAreGoneBackFor(t *testing.T) {
	scroll := control{Name: "SCROLL|List at a", Kind: "scroll"}
	top := &observation{Controller: "List", Sig: "top", Controls: []control{scroll}}
	home := &control{Name: "BACK", Kind: "back"}
	b, p := newBrain(), newPolicy(1, 0)
	p.down = true
	b.see(&observation{Controller: "Home"}, []*control{{Name: "list"}})
	b.see(top, []*control{&scroll, home})
	b.see(&observation{Controller: "List", Sig: "end"}, []*control{{Name: "z"}})
	for _, k := range []string{controlKey("Home", "list"), controlKey("List", scroll.Name), controlKey("List", "BACK")} {
		b.tried[k] = true
	}
	b.led("Home", "list", "List")
	b.led("List", "BACK", "Home")
	b.led("List", scroll.Name, "List")
	for i := range maxMissed - 1 {
		if got, _ := p.choose(b, top, []*control{home, &scroll}, false); got == nil || got.Kind != "scroll" {
			t.Fatalf("visit %d: chose %+v, not the way down to z", i+1, got)
		}
	}
	b.tried[controlKey("List", "z")] = true
	if b.elsewhere(top) {
		t.Error("nothing is left further down")
	}
}

func TestNumbersAreCheckedWhenTheAppFileHasOne(t *testing.T) {
	for entry, want := range map[string]bool{"Continue#1": true, "#2": true, "3": true, "Continue": false, "Pay 3": false} {
		if got := (&appFile{Controls: []string{"x", entry}}).numbers(); got != want {
			t.Errorf("%q: %v, want %v", entry, got, want)
		}
	}
}

func TestYourAppFilesAreReadInEveryInstall(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	write := func(dir, controller string) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "com.example.app.json"), []byte(`{"controllers":["`+controller+`"]}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(yourAppsDir(), "Checkout")
	write(filepath.Join(defaultDataDir(), "apps"), "Wallet") // where they used to go
	for _, dataDir := range []string{defaultDataDir(), t.TempDir()} {
		files := appFiles{dirs: appDirs(t.TempDir(), dataDir)}
		f, err := files.load("com.example.app", "", "", true)
		if err != nil {
			t.Fatalf("data in %s: %v", dataDir, err)
		}
		if !slices.Equal(f.Controllers, []string{"Wallet", "Checkout"}) {
			t.Errorf("data in %s: controllers %v", dataDir, f.Controllers)
		}
		if _, err := files.load("no.file", "", "", true); err == nil || !strings.Contains(err.Error(), yourAppsDir()) {
			t.Errorf("data in %s: a missing file is asked for elsewhere: %v", dataDir, err)
		}
	}
}

func TestEveryAppFileNamesWhatTheRunGoesBy(t *testing.T) {
	mine, repo := t.TempDir(), t.TempDir()
	write := func(path, body string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(mine, "a.b.json"), `{"screens":["Wallet"],"controllers":["Wallet"]}`)
	files := appFiles{dirs: []string{mine}}
	for _, c := range []struct {
		body         string
		hook, refuse bool
	}{
		{`{"packages":["a.b"],"controllers":["Checkout"]}`, true, false},
		{`{"packages":["a.b"],"controllers":["Checkout"]}`, false, true},
		{`{"packages":["a.b"],"screens":["Checkout"]}`, false, false},
		{`{"packages":["a.b"],"screens":["Checkout"]}`, true, true},
	} {
		write(filepath.Join(repo, projectFile), c.body)
		if _, err := files.load("a.b", repo, "", c.hook); (err != nil) != c.refuse {
			t.Errorf("%s, hook %v: %v", c.body, c.hook, err)
		}
	}
}

func TestAProjectKeepsItsOwnAppFile(t *testing.T) {
	mine, root := t.TempDir(), t.TempDir()
	repo := filepath.Join(root, "repo")
	deep, tool := filepath.Join(repo, "Sources", "Shop"), filepath.Join(repo, "Tool")
	write := func(path, body string) string {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, dir := range []string{deep, filepath.Join(repo, ".git")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	own := write(filepath.Join(mine, "a.b.json"), `{"controllers":["Wallet"]}`)
	other := write(filepath.Join(mine, "c.d.json"), `{"controllers":["Wallet"]}`)
	shared := write(filepath.Join(repo, projectFile), `{"packages":["a.b","a.b.debug"],"controllers":["Checkout"]}`)
	tools := write(filepath.Join(tool, projectFile), `{"packages":["a.tool"],"controllers":["Checkout"]}`)
	write(filepath.Join(root, projectFile), `{"packages":["outside.repo"],"controllers":["Checkout"]}`)
	files := appFiles{dirs: []string{mine}}

	for _, c := range []struct {
		name, pkg, project, cwd string
		want                    []string // nil when refused
	}{
		{"called from the repo", "a.b", "", repo, []string{own, shared}},
		{"called from inside it", "a.b", "", deep, []string{own, shared}},
		{"another build of the app", "a.b.debug", "", deep, []string{shared}},
		{"called from elsewhere", "a.b", "", mine, []string{own}},
		{"over MCP, which sends no directory", "a.b", "", "", []string{own}},
		{"named", "a.b", repo, "", []string{own, shared}},
		{"named from elsewhere", "a.b", repo, mine, []string{own, shared}},
		{"named by a relative path", "a.b", "repo", root, []string{own, shared}},
		{"an app with its own folder", "a.tool", "", tool, []string{tools}},
		{"past the file of another app", "a.b", "", tool, []string{own, shared}},
		{"another app, from the repo", "c.d", "", repo, []string{other}},
		{"another app with no file, from the repo", "e.f", "", repo, nil},
		{"another app, naming the repo", "c.d", repo, "", nil},
		{"a relative path from nowhere", "a.b", "repo", "", nil},
		{"named, with no file", "a.b", mine, repo, nil},
		{"a file above the repo", "outside.repo", "", deep, nil},
	} {
		f, err := files.load(c.pkg, c.project, c.cwd, true)
		if c.want == nil {
			if err == nil {
				t.Errorf("%s: read %v", c.name, f.from)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else if !slices.Equal(f.from, c.want) || len(f.Controllers) != len(c.want) {
			t.Errorf("%s: read %v blocking %v, want %v", c.name, f.from, f.Controllers, c.want)
		}
	}
}
