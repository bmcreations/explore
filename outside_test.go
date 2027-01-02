package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// phone is a fake loupe with one device, whose app exists only as a tree and
// what touches do to it. A screen maps its rows to what pressing them does, as
// screen does: "!" is a crash, "?" a system prompt, "@" another app, "%" covers
// the screen with a view that swallows every press, else the next screen.
type phone struct {
	t       *testing.T
	android bool
	person  bool // prompts are left to a person
	app     map[string]screen
	srv     *httptest.Server
	server  *server

	mu      sync.Mutex
	at      string // "" is not running
	pid     int
	prompt  bool
	away    bool
	covered bool
	pressed []string // rows, "back", or "denied"
	lost    int      // presses the cover swallowed
	starts  int
}

func newPhone(t *testing.T, android bool, appFileBody string, app map[string]screen) *phone {
	p := &phone{t: t, android: android, app: app}
	mux := http.NewServeMux()
	reply := func(rw http.ResponseWriter, code int, v any) {
		rw.WriteHeader(code)
		json.NewEncoder(rw).Encode(v)
	}
	mux.HandleFunc("POST /api/claims", func(rw http.ResponseWriter, r *http.Request) {
		reply(rw, 200, map[string]string{"since": "2026-01-02T15:04:05Z"})
	})
	mux.HandleFunc("GET /api/claims", func(rw http.ResponseWriter, r *http.Request) {
		reply(rw, 200, []map[string]string{{"target": p.target(), "agent": "claude", "session": "s1", "since": "2026-01-02T15:04:05Z"}})
	})
	mux.HandleFunc("DELETE /api/claims", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /api/ui", func(rw http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		reply(rw, 200, p.tree())
	})
	mux.HandleFunc("GET /api/app", func(rw http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		switch {
		case r.URL.Query().Get("package") != "":
			if p.at == "" {
				reply(rw, 404, map[string]string{"code": "appNotRunning"})
				return
			}
			reply(rw, 200, map[string]any{"package": "a.b", "pid": p.pid})
		case p.at == "" || p.away:
			reply(rw, 200, map[string]any{"package": "com.launcher", "activity": "com.launcher.Main", "pid": 1})
		default:
			reply(rw, 200, map[string]any{"package": "a.b", "activity": "a.b." + p.at + "Activity", "pid": p.pid})
		}
	})
	mux.HandleFunc("POST /api/input", func(rw http.ResponseWriter, r *http.Request) {
		var b struct {
			Action, Prompt, Choice, Button string
			X, Y                           int
			With                           []string
		}
		json.NewDecoder(r.Body).Decode(&b)
		p.mu.Lock()
		defer p.mu.Unlock()
		if b.Action != "launch" && b.Action != "answer" && p.prompt {
			reply(rw, 409, map[string]string{"code": "promptBlocked", "error": "a prompt is up"})
			return
		}
		switch b.Action {
		case "launch":
			if len(b.With) != 0 || b.With == nil {
				t.Errorf("launched with %q: nothing goes into the app", b.With)
			}
			p.at, p.away, p.covered = "Home", false, false
			p.pid++
			p.starts++
		case "answer":
			if b.Prompt != "p1" || b.Choice != "deny" {
				t.Errorf("answered %q to %q", b.Choice, b.Prompt)
			}
			p.prompt = false
			p.pressed = append(p.pressed, "denied")
		case "button":
			p.pressed = append(p.pressed, b.Button)
			p.at = "Home"
		case "tap":
			p.tap(b.Y)
		default:
			t.Errorf("unexpected %q", b.Action)
		}
		reply(rw, 200, map[string]bool{"ok": true})
	})
	loupe := httptest.NewTLSServer(mux)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "apps"), 0o700)
	os.WriteFile(filepath.Join(dir, "apps", "a.b.json"), []byte(appFileBody), 0o600)
	lc, err := newLoupe(loupe.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}
	p.server = newServer(serverConfig{Name: "explore", Token: "tok", Secret: "sec", DataDir: dir, Loupe: lc,
		Apps: appFiles{dirs: []string{filepath.Join(dir, "apps")}}, Build: func() (string, error) { t.Error("built the library"); return "", nil },
		Timings: &timings{Claim: 20 * time.Millisecond, Stale: 5 * time.Second, Release: time.Second, HumanQuiet: 2 * time.Second, Hold: 400 * time.Millisecond,
			Silent: time.Second, Connect: 2 * time.Second, Dismiss: 50 * time.Millisecond, Turnup: 100 * time.Millisecond,
			Poll: time.Millisecond, Steady: 4 * time.Millisecond, React: 8 * time.Millisecond, Settle: 300 * time.Millisecond, Away: 20 * time.Millisecond, Fresh: 250 * time.Millisecond}})
	p.srv = httptest.NewServer(p.server.handler())
	t.Cleanup(func() {
		p.server.mu.Lock()
		for _, r := range p.server.runs {
			r.stop("test over")
		}
		p.server.mu.Unlock()
		p.srv.Close()
		loupe.Close()
	})
	return p
}

func (p *phone) target() string {
	if p.android {
		return "avd:Test_1"
	}
	return simA
}

func (p *phone) rows() (names []string) {
	for name := range p.app[p.at] {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (p *phone) tap(y int) {
	names := p.rows()
	i := (y - 400) / 100
	if p.at == "" || p.away || y < 400 || i >= len(names) {
		p.t.Errorf("a tap at %d hit nothing on %q", y, p.at)
		return
	}
	if p.covered {
		p.lost++
		return
	}
	p.pressed = append(p.pressed, names[i])
	switch to := p.app[p.at][names[i]]; to {
	case "":
	case "!":
		p.at = ""
	case "?":
		p.prompt = !slices.Contains(p.pressed, "denied") // asked once
	case "@":
		p.away = true
	case "%":
		p.covered = true
	default:
		p.at = to
	}
}

func (p *phone) tree() any {
	type m = map[string]any
	out := m{"width": 1080, "height": 2400}
	title, class, root := p.at, "Heading", m{"class": "Application", "text": "Shop", "bounds": [4]int{0, 0, 1080, 2400}}
	if p.android {
		class, root = "TextView", m{"class": "FrameLayout", "bounds": [4]int{0, 0, 1080, 2400}}
	}
	if p.at == "" || p.away {
		title = "Something else"
		if !p.android {
			root["text"] = "Safari"
		}
	}
	kids := []m{{"class": class, "text": title, "bounds": [4]int{60, 140, 900, 220}}}
	if title == p.at {
		for i, name := range p.rows() {
			kids = append(kids, m{"class": "Button", "text": name, "bounds": [4]int{60, 400 + 100*i, 1000, 490 + 100*i}, "clickable": true})
		}
	}
	if p.covered { // all the tree shows of it
		kids = append(kids, m{"class": "StaticText", "text": "Thanks", "bounds": [4]int{60, 2000, 900, 2100}})
	}
	if p.prompt {
		by := "agent"
		if p.person {
			by = "person"
		}
		if !p.android {
			root["text"] = " "
		}
		out["prompt"] = m{"id": "p1", "choices": []string{"allowOnce", "deny"}, "answeredBy": by}
	}
	root["children"] = kids
	out["nodes"] = []m{root}
	return out
}

func (p *phone) walk(extra string) (runStatus, []step) {
	w := &world{t: p.t, srv: p.srv}
	return w.finish(w.start(fmt.Sprintf(`{"target":%q,"package":"a.b","warmupMs":0,"seed":1%s}`, p.target(), extra)))
}

func both(t *testing.T, f func(t *testing.T, android bool)) {
	t.Run("ios", func(t *testing.T) { f(t, false) })
	t.Run("android", func(t *testing.T) { f(t, true) })
}

const outsideFile = `{"screens":["CheckoutActivity","Checkout"]}`

func TestWalkingFromOutside(t *testing.T) {
	both(t, func(t *testing.T, android bool) {
		p := newPhone(t, android, outsideFile, map[string]screen{
			"Home":     {"About": "About", "Location": "?", "Crash": "!", "Browser": "@", "Shop": "Checkout", "Delete everything": ""},
			"About":    {"Version": "", "Home": "Home"},
			"Checkout": {"Pay": ""},
		})
		st, steps := p.walk("")
		if st.Reason != "nothing left to press" {
			t.Fatalf("stopped by %q", st.Reason)
		}
		for _, name := range []string{"About", "Location", "Crash", "Browser", "Shop", "Version", "denied"} {
			if !slices.Contains(p.pressed, name) {
				t.Errorf("never pressed %q: %q", name, p.pressed)
			}
		}
		for _, name := range []string{"Pay", "Delete everything"} {
			if slices.Contains(p.pressed, name) {
				t.Errorf("pressed %q", name)
			}
		}
		if got := slices.Contains(p.pressed, "back"); got != android {
			t.Errorf("went back: %v", got)
		}
		ends := map[string]string{}
		for _, s := range steps {
			if s.Boundary != "" && s.Control != nil {
				ends[s.Control.Label] = s.Boundary
			}
		}
		for name, how := range map[string]string{"Shop": "blocked", "Location": "prompt", "Crash": "lost", "Browser": "prompt"} {
			if ends[name] != how {
				t.Errorf("%s ended as %q, want %q", name, ends[name], how)
			}
		}
	})
}

func TestACoveredScreenIsStartedAgain(t *testing.T) {
	both(t, func(t *testing.T, android bool) {
		for seed := range 12 { // the cover comes up early, late, and last
			coveredWalk(t, android, seed)
		}
	})
}

func coveredWalk(t *testing.T, android bool, seed int) {
	t.Helper()
	home := screen{"Overlay": "%"}
	for i := range 8 {
		home[string(rune('A'+i))] = ""
	}
	p := newPhone(t, android, outsideFile, map[string]screen{"Home": home})
	st, _ := p.walk(fmt.Sprintf(`,"seed":%d`, seed))
	if st.Reason != "nothing left to press" {
		t.Fatalf("stopped by %q", st.Reason)
	}
	for name := range home {
		if !slices.Contains(p.pressed, name) {
			t.Errorf("never pressed %q", name)
		}
	}
	if p.starts > 2 || p.lost > maxDead {
		t.Errorf("%d starts and %d presses on the cover", p.starts, p.lost)
	}
}

func TestAPromptForAPersonEndsAnOutsideWalk(t *testing.T) {
	both(t, func(t *testing.T, android bool) {
		p := newPhone(t, android, outsideFile, map[string]screen{"Home": {"Location": "?"}})
		p.person = true
		if st, _ := p.walk(""); !strings.Contains(st.Reason, "leaves to a person") {
			t.Errorf("stopped by %q", st.Reason)
		}
	})
}

func TestAnOldLookIsNotPressed(t *testing.T) {
	both(t, func(t *testing.T, android bool) {
		p := newPhone(t, android, outsideFile, map[string]screen{"Home": {"A": ""}, "Checkout": {"Pay": ""}})
		go func() { // the app moves on by itself while the step is held
			for {
				p.mu.Lock()
				if p.at == "Home" {
					p.at = "Checkout"
					p.mu.Unlock()
					return
				}
				p.mu.Unlock()
				time.Sleep(time.Millisecond)
			}
		}()
		p.walk("")
		if slices.Contains(p.pressed, "Pay") {
			t.Error("pressed on a screen the app file blocks")
		}
	})
}

// Keep HTTP inside the test clock so a poll sees exactly the intended tree.
type treeTransport func(*http.Request) (*http.Response, error)

func (f treeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOutsidePressSettlesAfterDismissal(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		dismissBanner            bool
		menuUntil, destinationAt int // milliseconds after the final tap, zero for no destination
		want                     string
		settled                  int
	}{
		{"direct", false, 0, 1, "Library", 600},
		{"brief return", false, 110, 780, "Library", 930},
		{"after banner dismissal", true, 110, 876, "Library", 1050},
		{"late destination", false, 110, 910, "Library", 1080},
		{"lingering menu", false, 660, 970, "Library", 1140},
		{"last poll before cutoff", false, 110, 1020, "Library", 1170},
		{"dismiss only", false, 110, 0, "Home", 1050},
		{"no change", false, 2000, 0, "Menu", 750},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := phone{at: "Home", app: map[string]screen{
					"Home":    {"Menu": "", "Tabs": ""},
					"Menu":    {"Library": ""},
					"Library": {"Back": ""},
				}}
				taps, finalTap := 0, 2
				if tc.dismissBanner {
					p.app["Menu"]["Dismiss"] = ""
					finalTap++
				}
				var pressed time.Time
				tr := treeTransport(func(req *http.Request) (*http.Response, error) {
					switch req.URL.Path {
					case "/api/input":
						taps++
						pressed = time.Now()
						p.at = "Menu"
						if tc.dismissBanner && taps == 2 {
							delete(p.app["Menu"], "Dismiss")
						}
					case "/api/ui":
						if taps == finalTap {
							elapsed := int(time.Since(pressed).Milliseconds())
							switch {
							case tc.destinationAt > 0 && elapsed >= tc.destinationAt:
								p.at = "Library"
							case elapsed >= tc.menuUntil:
								p.at = "Home"
							}
						}
					default:
						t.Fatalf("unexpected request %s", req.URL)
					}
					b, err := json.Marshal(p.tree())
					return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, err
				})
				r := &run{req: runRequest{WarmupMs: new(int)}, t: defaultTimings, loupe: &loupeClient{hc: &http.Client{Transport: tr}}}
				d := outside{w: &walker{run: r}}
				ctx := t.Context()
				if o := d.launched(ctx); o == nil || o.Controller != "Home" {
					t.Fatalf("initial look: %+v", o)
				}
				if o := d.press(ctx, 0); o == nil || o.Controller != "Menu" || o.SettleMs != 600 {
					t.Fatalf("opening the menu: %+v", o)
				}
				if tc.dismissBanner {
					before := d.shown.stateKey()
					if o := d.press(ctx, 0); o == nil || o.Controller != "Menu" || o.stateKey() == before || o.SettleMs != 600 {
						t.Fatalf("dismissing the banner: %+v", o)
					}
				}
				o := d.press(ctx, 0)
				if o == nil || taps != finalTap || o.Timeout || o.Result != "ok" {
					t.Fatalf("after %d taps: %+v", taps, o)
				}
				if o.Controller != tc.want || o.SettleMs != float64(tc.settled) {
					t.Errorf("got %s at %g ms, want %s at %d ms", o.Controller, o.SettleMs, tc.want, tc.settled)
				}
			})
		})
	}
}
