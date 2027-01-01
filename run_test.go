package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	simA = "sim:00000000-0000-0000-0000-00000000000A"
	simB = "sim:00000000-0000-0000-0000-00000000000B"
)

// screen is one screen of a fake app: control name to what pressing it does.
// "!" is a crash, "?" an iOS prompt, "~" an iOS prompt that comes up late and
// swallows the next press, else the next screen.
type screen map[string]string

// world is a fake loupe and the fake apps it launches.
type world struct {
	t        *testing.T
	dir      string
	srv      *httptest.Server
	loupe    *httptest.Server
	app      map[string]screen
	root     string
	slow     time.Duration
	stall    string // pressing this takes half a second, the first time
	mu       sync.Mutex
	presses  []string
	tapped   []string
	prompt   map[string]bool // target -> an iOS prompt is up
	stubborn bool            // the prompt ignores taps
	fleeting bool            // the prompt closes between a look and the tap, over an app button with the same words
	stalled  int             // presses made by the time the stalled one was done
	garbage  bool
	late     bool
	hidden   int // how many times the "Alert" screen comes up without its buttons
	claim    func() (int, string)
	held     string        // what GET /api/claims lists
	slowly   time.Duration // how long GET /api/claims takes
	claims   int           // POST /api/claims calls
	released int           // DELETE /api/claims calls
	front    string        // the app in front when a prompt is up; blank is iOS
	away     int           // looks at the root, after the first, that don't show "rare"
	drift    string        // the screen the app moves to by itself while a step is held
	tip      bool          // the screen "Tip" comes up over the one the next press leads to
	tips     bool          // and over each screen whose control changed
	flaky    int           // how many presses find their control changed
	specs    []map[string]string
	android  func(target, pkg string) // what a launch does on an emulator
}

func newWorld(t *testing.T, appFileBody string, app map[string]screen) *world {
	w := &world{t: t, app: app, root: "Home", prompt: map[string]bool{}, front: " ",
		claim: func() (int, string) { return 200, `{"since":"2026-01-02T15:04:05Z"}` },
		held:  claimsOf("s1", "2026-01-02T15:04:05Z")}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/claims", func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Loupe-Session") != "s1" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("claim sent as %q", r.Header.Get("X-Loupe-Session"))
		}
		w.mu.Lock()
		w.claims++
		code, body := w.claim()
		w.mu.Unlock()
		if strings.Contains(body, `"handsOff"`) && r.URL.Query().Get("wait") == "" {
			code, body = 200, `{"since":"2026-01-02T15:04:05Z"}` // as loupe does: only a claim that waits is refused
		}
		rw.WriteHeader(code)
		io.WriteString(rw, body)
	})
	mux.HandleFunc("GET /api/claims", func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		body, wait := w.held, w.slowly
		w.mu.Unlock()
		time.Sleep(wait)
		io.WriteString(rw, body)
	})
	mux.HandleFunc("DELETE /api/claims", func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		w.released++
		w.mu.Unlock()
	})
	mux.HandleFunc("GET /api/ui", func(rw http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(rw, `{"nodes":[{"class":"Application","text":%q,"children":[{"text":"Allow Once","bounds":[100,500,300,560]},{"text":"Don’t Allow","bounds":[100,600,300,660]}]}]}`, w.front)
	})
	mux.HandleFunc("POST /api/input", func(rw http.ResponseWriter, r *http.Request) {
		target := r.URL.Query().Get("target")
		var b struct {
			Action, Package string
			With            []string
			X, Y            int
			Match, Expect   struct{ Text string }
		}
		json.NewDecoder(r.Body).Decode(&b)
		if b.Action == "tap" {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.prompt[target] = w.stubborn
			at := b.Match.Text
			if b.X >= 100 && b.X < 300 && b.Y >= 600 && b.Y < 660 && !w.fleeting {
				at = "Don’t Allow"
			}
			if b.Expect.Text != "" && b.Expect.Text != at {
				rw.WriteHeader(http.StatusConflict)
				io.WriteString(rw, `{"error":"something else is there","code":"expectMismatch"}`)
				return
			}
			w.tapped = append(w.tapped, at)
			return
		}
		if w.android != nil {
			w.android(target, b.Package)
			return
		}
		env := w.spec(target, b.Package)
		if env == nil {
			t.Errorf("launch on %s got no library", target)
			return
		}
		w.mu.Lock()
		w.specs = append(w.specs, env)
		w.prompt[target] = false
		w.mu.Unlock()
		go w.runApp(target, env["EXPLORE_TOKEN"])
	})
	w.loupe = httptest.NewTLSServer(mux)
	dir := t.TempDir()
	w.dir = dir
	os.MkdirAll(filepath.Join(dir, "apps"), 0o700)
	os.WriteFile(filepath.Join(dir, "apps", "a.b.json"), []byte(appFileBody), 0o600)
	lc, err := newLoupe(w.loupe.URL, "tok")
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(serverConfig{Name: "explore", Token: "tok", Secret: "sec", DataDir: dir, Loupe: lc,
		Apps: appFiles{dirs: []string{filepath.Join(dir, "apps"), filepath.Join(dir, "mine")}}, Build: func() (string, error) { return "/lib.dylib", nil },
		BuildAndroid: func() (string, error) { return "/lib.android", nil },
		Timings: &timings{Claim: 20 * time.Millisecond, Stale: 500 * time.Millisecond, Release: time.Second, HumanQuiet: 2 * time.Second, Hold: 400 * time.Millisecond,
			Silent: time.Second, Connect: 2 * time.Second, Dismiss: 50 * time.Millisecond, Turnup: 100 * time.Millisecond}})
	w.srv = httptest.NewServer(s.handler())
	t.Cleanup(func() {
		s.mu.Lock()
		for _, r := range s.runs {
			r.stop("test over")
		}
		s.mu.Unlock()
		w.srv.Close()
		w.loupe.Close()
	})
	return w
}

func claimsOf(session, since string) string {
	var all []string
	for _, t := range []string{simA, simB} {
		all = append(all, fmt.Sprintf(`{"target":%q,"agent":"claude","session":%q,"since":%q}`, t, session, since))
	}
	return "[" + strings.Join(all, ",") + "]"
}

func (w *world) spec(target, pkg string) map[string]string {
	b, _ := json.Marshal(map[string]string{"target": target, "platform": "ios-simulator", "package": pkg})
	resp, err := http.Post(w.srv.URL+"/launch-spec", "application/json", bytes.NewReader(b))
	if err != nil {
		w.t.Error(err)
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	var out struct{ Env map[string]string }
	json.NewDecoder(resp.Body).Decode(&out)
	return out.Env
}

func (w *world) dial(token string) (net.Conn, *bufio.Reader, string) {
	c, err := net.Dial("tcp", strings.TrimPrefix(w.srv.URL, "http://"))
	if err != nil {
		w.t.Error(err)
		return nil, nil, ""
	}
	fmt.Fprintf(c, "GET /agent HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: explore\r\nX-Explore-Token: %s\r\n\r\n", token)
	r := bufio.NewReader(c)
	status, _ := r.ReadString('\n')
	for {
		l, err := r.ReadString('\n')
		if err != nil || l == "\r\n" {
			return c, r, status
		}
	}
}

func (w *world) runApp(target, token string) {
	c, r, _ := w.dial(token)
	if c == nil {
		return
	}
	defer c.Close()
	if w.garbage {
		io.WriteString(c, "{\"active\":1}\n")
	}
	at, stack, looks, result := w.root, []string{}, 0, "ok"
	enc := json.NewEncoder(c)
	for {
		var names []string
		o := observation{Active: true, Controller: at, Sig: at, Result: result}
		result = "ok"
		w.mu.Lock()
		o.Active = !w.prompt[target]
		w.mu.Unlock()
		shown := w.app[at]
		if o.IsAlert = at == "Alert"; o.IsAlert && w.hidden > 0 {
			w.hidden--
			shown = nil
		}
		if at == w.root {
			looks++
		}
		for n := range shown {
			if n == "rare" && looks > 1 && looks <= 1+w.away {
				continue
			}
			names = append(names, n)
			kind := "view"
			if strings.HasPrefix(n, "sw") {
				kind = "switch"
			} else if strings.HasPrefix(n, "scroll") {
				kind = "scroll"
			}
			o.Controls = append(o.Controls, control{Name: n, Kind: kind, Class: "B", ID: n, Label: n})
		}
		if enc.Encode(o) != nil {
			return
		}
		line, err := r.ReadBytes('\n')
		if err != nil {
			return
		}
		var m reply
		json.Unmarshal(line, &m)
		time.Sleep(w.slow)
		switch m.Op {
		case "stop":
			return
		case "observe":
			w.mu.Lock()
			if w.drift != "" && at != w.root {
				at, w.drift = w.drift, ""
			} else if m.On == at {
				w.t.Errorf("asked to uncover %s, which is on top", at)
			}
			if n := len(stack); m.On != "" && at == "Tip" && stack[n-1] == m.On {
				at, stack, result = m.On, stack[:n-1], "uncovered"
			}
			w.mu.Unlock()
		case "reset":
			at, stack = w.root, nil
		case "press":
			n := names[m.Index]
			w.mu.Lock()
			if w.late {
				w.late, w.prompt[target] = false, true
				if w.flaky > 0 {
					w.flaky--
					result = "gone"
				}
				w.mu.Unlock()
				continue
			}
			if w.flaky > 0 {
				w.flaky--
				result = "gone"
				if w.tips {
					stack, at = append(stack, at), "Tip"
				}
				w.mu.Unlock()
				continue
			}
			w.presses = append(w.presses, at+"/"+n)
			if at+"/"+n == w.stall {
				w.stall = ""
				w.mu.Unlock()
				time.Sleep(500 * time.Millisecond)
				w.mu.Lock()
				w.stalled = len(w.presses)
			}
			to := w.app[at][n]
			switch to[0] {
			case '!':
				w.mu.Unlock()
				return
			case '?':
				w.prompt[target] = true
			case '~':
				w.late = !slices.Contains(w.presses[:len(w.presses)-1], at+"/"+n) // iOS asks once
			default:
				stack = append(stack, at)
				at = to
				if w.tip {
					stack, at, w.tip = append(stack, at), "Tip", false
				}
			}
			w.mu.Unlock()
		}
	}
}

func (w *world) call(method, path, body string, out any) int {
	req, _ := http.NewRequest(method, w.srv.URL+path, strings.NewReader(body))
	req.Header.Set("X-Loupe-Proxy-Secret", "sec")
	req.Header.Set("X-Loupe-Agent", "claude")
	req.Header.Set("X-Loupe-Session", "s1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			w.t.Fatal(err)
		}
	}
	return resp.StatusCode
}

func (w *world) start(body string) string {
	w.t.Helper()
	var st runStatus
	var raw json.RawMessage
	if code := w.call("POST", "/v1/runs", body, &raw); code != http.StatusCreated {
		w.t.Fatalf("starting a run: %d %s", code, raw)
	}
	json.Unmarshal(raw, &st)
	return st.ID
}

// finish follows a run to its end.
func (w *world) finish(id string) (runStatus, []step) {
	w.t.Helper()
	var all []step
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var page struct {
			Steps  []step
			Status string
		}
		w.call("GET", fmt.Sprintf("/v1/runs/%s/steps?after=%d", id, len(all)), "", &page)
		all = append(all, page.Steps...)
		if page.Status == "stopped" && len(page.Steps) == 0 {
			var st runStatus
			w.call("GET", "/v1/runs/"+id, "", &st)
			return st, all
		}
	}
	w.t.Fatal("the run never stopped")
	return runStatus{}, nil
}

func (w *world) pressesNow() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.presses)
}

func (w *world) pressed(what string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, p := range w.presses {
		if p == what {
			n++
		}
	}
	return n
}

func runBody(extra string) string {
	return `{"targets":["` + simA + `"],"package":"a.b","warmupMs":0,"hook":true` + extra + `}`
}

func TestRunTriesEverythingThenStops(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{
		"Home":   {"list": "List", "about": "About", "deleteAll": "Home", "sw1": "Home"},
		"List":   {"row": "Detail", "homeTab": "Home"},
		"Detail": {"done": "List"},
		"About":  {"ok": "Home"},
	})
	st, steps := w.finish(w.start(runBody("")))
	if st.Reason != "nothing left to press" || st.States != 4 || st.Controllers != 4 {
		t.Errorf("status %+v", st)
	}
	for _, p := range []string{"Home/list", "Home/about", "List/row", "List/homeTab", "Detail/done", "About/ok"} {
		if w.pressed(p) == 0 {
			t.Errorf("%s was never pressed", p)
		}
	}
	if w.pressed("Home/deleteAll")+w.pressed("Home/sw1") != 0 {
		t.Errorf("pressed a control it must skip: %v", w.presses)
	}
	if len(st.Skipped) != 2 {
		t.Errorf("skipped %+v", st.Skipped)
	}
	if steps[0].Action != "launch" || !steps[0].New || steps[0].N != 1 {
		t.Errorf("first step %+v", steps[0])
	}
	if len(steps) != st.Steps {
		t.Errorf("%d steps listed, %d counted", len(steps), st.Steps)
	}
}

func TestAControlThatComesBackAtTheEndIsPressed(t *testing.T) {
	for seed := range 6 { // some of them press "rare" at first sight
		w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"a": "Home", "rare": "Rare"}, "Rare": {"ok": "Home"}})
		w.away = maxMissed / missedHere
		w.finish(w.start(runBody(fmt.Sprintf(`,"seed":%d`, seed+1))))
		if w.pressed("Home/rare") != 1 {
			t.Errorf("seed %d: pressed %v", seed+1, w.presses)
		}
	}
}

func TestTwoSimulatorsShareOneMap(t *testing.T) {
	app := map[string]screen{"Home": {}}
	for i := range 30 {
		app["Home"][fmt.Sprintf("c%d", i)] = "Home"
	}
	w := newWorld(t, `{"controllers":[]}`, app)
	w.slow = time.Millisecond
	st, steps := w.finish(w.start(`{"targets":["` + simA + `","` + simB + `"],"package":"a.b","warmupMs":0,"hook":true}`))
	if st.Reason != "nothing left to press" {
		t.Errorf("stopped by %q", st.Reason)
	}
	for c := range app["Home"] {
		if w.pressed("Home/"+c) == 0 {
			t.Errorf("%s was never pressed", c)
		}
	}
	by := map[string]int{}
	for _, s := range steps {
		by[s.Target]++
	}
	if by[simA] < 5 || by[simB] < 5 {
		t.Errorf("steps per simulator %v", by)
	}
}

// What the slow press opens is only known when it is done. The other simulator
// has nothing new to press until then, and must not stand still.
func TestNobodyWaitsForAnotherSimulator(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"a": "Home", "slow": "B"}, "B": {"b": "Home"}})
	w.slow, w.stall = 5*time.Millisecond, "Home/slow"
	st, _ := w.finish(w.start(`{"targets":["` + simA + `","` + simB + `"],"package":"a.b","warmupMs":0,"hook":true}`))
	if w.stalled < 10 || w.pressed("B/b") == 0 || st.Reason != "nothing left to press" {
		t.Errorf("%d presses during the slow one, B/b pressed %d times, stopped by %q", w.stalled, w.pressed("B/b"), st.Reason)
	}
}

// A held screen's controls are not on the map yet, so the run is not over, and
// the other simulator must not use up the steps meanwhile.
func TestAHeldScreenKeepsTheRunGoing(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"a": "B"}, "B": {"b": "Home"}})
	id := w.start(`{"targets":["` + simA + `","` + simB + `"],"package":"a.b","warmupMs":0,"hook":true,"holdOnNew":true}`)
	for after, held := 0, 0; held < 2; {
		var page struct {
			Steps  []step
			Status string
		}
		w.call("GET", fmt.Sprintf("/v1/runs/%s/steps?after=%d", id, after), "", &page)
		if page.Status == "stopped" {
			break
		}
		for _, s := range page.Steps {
			if after = s.N; !s.Held {
				continue
			}
			if held++; held == 2 {
				time.Sleep(50 * time.Millisecond)
				if n := len(w.pressesNow()); n != 1 {
					t.Errorf("%d presses by the time B was released", n)
				}
			}
			w.call("POST", "/v1/runs/"+id+"/continue", fmt.Sprintf(`{"step":%d}`, s.N), nil)
		}
	}
	if st, _ := w.finish(id); w.pressed("B/b") == 0 || st.Reason != "nothing left to press" {
		t.Errorf("presses %v, stopped by %q", w.presses, st.Reason)
	}
}

func TestStepBudget(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"a": "B"}, "B": {"b": "C"}, "C": {"c": "D"}, "D": {"d": "E"}, "E": {"e": "Home"}})
	st, _ := w.finish(w.start(runBody(`,"steps":3`)))
	if len(w.presses) != 3 || st.Steps != 4 || st.Reason != "step budget" {
		t.Errorf("%d presses, %d steps, %q", len(w.presses), st.Steps, st.Reason)
	}
}

func TestBlockedControllerIsLeftAlone(t *testing.T) {
	w := newWorld(t, `{"controllers":["Checkout"]}`, map[string]screen{
		"Home":         {"shop": "CheckoutView", "about": "About"},
		"CheckoutView": {"confirm": "Home"},
		"About":        {"ok": "Home"},
	})
	st, _ := w.finish(w.start(runBody("")))
	if w.pressed("CheckoutView/confirm") != 0 || w.pressed("Home/shop") != 1 || w.pressed("About/ok") != 1 {
		t.Errorf("presses %v", w.presses)
	}
	if len(st.Boundaries) != 1 || st.Boundaries[0].Boundary != "blocked" || st.Boundaries[0].Control.Name != "shop" {
		t.Errorf("boundaries %+v", st.Boundaries)
	}

	w = newWorld(t, `{"controllers":["Home"]}`, map[string]screen{"Home": {"a": "Home"}})
	if st, _ := w.finish(w.start(runBody(""))); len(w.presses) != 0 || !strings.Contains(st.Reason, "app file blocks") {
		t.Errorf("a blocked first screen: %v, %q", w.presses, st.Reason)
	}
}

func TestPromptIsDeclined(t *testing.T) {
	app := map[string]screen{"Home": {"photos": "?", "about": "About"}, "About": {"ok": "Home"}}
	w := newWorld(t, `{"controllers":[]}`, app)
	st, _ := w.finish(w.start(runBody("")))
	if len(w.tapped) != 2 || w.tapped[0] != "Don’t Allow" || w.pressed("Home/photos") != 2 || w.pressed("About/ok") != 1 {
		t.Errorf("tapped %v, presses %v", w.tapped, w.presses)
	}
	if len(st.Boundaries) != 2 || st.Boundaries[0].Boundary != "prompt" {
		t.Errorf("boundaries %+v", st.Boundaries)
	}

	w = newWorld(t, `{"controllers":[]}`, app)
	w.stubborn = true
	st, _ = w.finish(w.start(runBody("")))
	if len(w.specs) != 3 || st.Reason != "nothing left to press" {
		t.Errorf("a prompt that stays up: %d launches, %q", len(w.specs), st.Reason)
	}
}

func TestLatePromptDoesNotCostAControl(t *testing.T) {
	for seed := range 10 {
		w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"location": "~", "about": "About", "help": "Help"}, "About": {"ok": "Home"}, "Help": {"ok": "Home"}})
		w.finish(w.start(runBody(fmt.Sprintf(`,"seed":%d`, seed+1))))
		for _, p := range []string{"Home/location", "Home/about", "Home/help", "About/ok", "Help/ok"} {
			if w.pressed(p) == 0 {
				t.Errorf("seed %d: %s was never pressed: %v", seed+1, p, w.presses)
			}
		}
	}
}

func TestHiddenAlertIsTriedAgain(t *testing.T) {
	for hidden, want := range map[int]struct{ asks, cancels int }{2: {3, 1}, 100: {3, 0}} {
		w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"ask": "Alert"}, "Alert": {"Cancel": "Home"}})
		w.hidden = hidden
		st, _ := w.finish(w.start(runBody("")))
		if asks, cancels := w.pressed("Home/ask"), w.pressed("Alert/Cancel"); asks != want.asks || cancels != want.cancels || st.Reason != "nothing left to press" {
			t.Errorf("hidden %d times: asked %d, cancelled %d, stopped by %q", hidden, asks, cancels, st.Reason)
		}
	}
}

func TestCrashIsRecordedAndNotRepeated(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"boom": "!", "about": "About"}, "About": {"ok": "Home"}})
	st, _ := w.finish(w.start(runBody(`,"wipe":true`)))
	if w.pressed("Home/boom") != 1 || w.pressed("About/ok") != 1 {
		t.Errorf("presses %v", w.presses)
	}
	if len(st.Boundaries) != 1 || st.Boundaries[0].Boundary != "lost" || st.Boundaries[0].Control.Name != "boom" {
		t.Errorf("boundaries %+v", st.Boundaries)
	}
	if len(w.specs) != 2 || w.specs[0]["EXPLORE_WIPE"] != "a.b" || w.specs[1]["EXPLORE_WIPE"] != "" {
		t.Errorf("only the first launch wipes: %v", w.specs)
	}
	if w.specs[0]["EXPLORE_TOKEN"] == w.specs[1]["EXPLORE_TOKEN"] {
		t.Error("two launches shared a token")
	}
}

func TestLaunchSaysWhatFastModeSkips(t *testing.T) {
	for body, want := range map[string]struct {
		queues   string
		pictures bool
	}{
		"":                             {"", false},
		`,"fast":true`:                 {"log", true},
		`,"fast":true,"headless":true`: {"log", false},
	} {
		w := newWorld(t, `{"controllers":[],"idleQueues":["log"]}`, map[string]screen{"Home": {"about": "About"}, "About": {"ok": "Home"}})
		w.finish(w.start(runBody(body)))
		env := w.specs[0]
		if env["EXPLORE_IDLE_QUEUES"] != want.queues || filepath.IsAbs(env["EXPLORE_PICTURES"]) != want.pictures {
			t.Errorf("%s: %v", body, env)
		}
	}
}

func TestRunStopsWhenTheSimulatorIsTaken(t *testing.T) {
	loop := map[string]screen{"Home": {"a": "B"}, "B": {"b": "Home"}}
	for i := range 200 {
		loop["Home"][fmt.Sprint("c", i)] = "Home"
	}
	const since = "2026-01-02T15:04:05Z"
	mine := claimsOf("s1", since)
	for name, answer := range map[string]struct {
		held string
		code int
		body string
		want string
	}{
		"claimed":      {claimsOf("s2", since), 409, `{"error":"claimed","code":"claimedBy"}`, "someone else claimed"},
		"just claimed": {mine, 409, `{"error":"claimed","code":"claimedBy"}`, "claimedBy"},
		"hands off":    {mine, 409, `{"error":"no","code":"handsOff"}`, "handsOff"},
		"touched":      {mine, 200, `{"since":"` + since + `","recentHumanInputMs":150}`, "a person touched"},
		"broken":       {mine, 500, `oops`, "500"},
	} {
		w := newWorld(t, `{"controllers":[]}`, loop)
		w.slow = 5 * time.Millisecond
		id := w.start(runBody(""))
		time.Sleep(100 * time.Millisecond)
		w.mu.Lock()
		w.claim, w.held = func() (int, string) { return answer.code, answer.body }, answer.held
		w.mu.Unlock()
		st, _ := w.finish(id)
		if !strings.Contains(st.Reason, answer.want) {
			t.Errorf("%s: stopped by %q", name, st.Reason)
		}
		w.mu.Lock()
		n := len(w.presses)
		w.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
		w.mu.Lock()
		if len(w.presses) > n+1 { // one can already be on its way to the app
			t.Errorf("%s: %d presses after the run stopped", name, len(w.presses)-n)
		}
		w.mu.Unlock()

		var e map[string]string
		if code := w.call("POST", "/v1/runs", runBody(""), &e); code != http.StatusConflict {
			t.Errorf("%s: a new run answered %d", name, code)
		}
	}
}

// wide is an app with enough to press to outlast a test.
func wide() map[string]screen {
	app := map[string]screen{"Home": {}}
	for i := range 2000 {
		app["Home"][fmt.Sprint("c", i)] = "Home"
	}
	return app
}

func TestAReleasedClaimIsNotTakenAgain(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, wide())
	w.slow = 2 * time.Millisecond
	id := w.start(runBody(""))
	time.Sleep(100 * time.Millisecond)
	w.mu.Lock()
	w.held = "[]"
	w.mu.Unlock()
	st, _ := w.finish(id)
	w.mu.Lock()
	claims := w.claims
	w.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	w.mu.Lock()
	defer w.mu.Unlock()
	if !strings.Contains(st.Reason, "was released") || w.claims != claims || w.released != 0 {
		t.Errorf("stopped by %q, %d claims after, %d released", st.Reason, w.claims-claims, w.released)
	}

	// Let go between the check and the renewal, which then makes a new claim,
	// just as a person picks the simulator up.
	w2 := newWorld(t, `{"controllers":[]}`, wide())
	w2.slow = 2 * time.Millisecond
	id = w2.start(runBody(""))
	time.Sleep(100 * time.Millisecond)
	w2.mu.Lock()
	w2.claim = func() (int, string) {
		return 200, `{"since":"` + time.Now().Format(time.RFC3339Nano) + `","recentHumanInputMs":5}`
	}
	w2.mu.Unlock()
	st, _ = w2.finish(id)
	w2.mu.Lock()
	defer w2.mu.Unlock()
	if !strings.Contains(st.Reason, "was released") || w2.released != 1 {
		t.Errorf("stopped by %q, %d released", st.Reason, w2.released)
	}
}

func TestNothingIsPressedOnAnOldClaimCheck(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, wide())
	w.slow = 2 * time.Millisecond
	id := w.start(runBody(`,"steps":2000`))
	count := func() int {
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.presses)
	}
	time.Sleep(100 * time.Millisecond)
	w.mu.Lock()
	w.slowly = 1200 * time.Millisecond
	w.mu.Unlock()
	time.Sleep(700 * time.Millisecond)
	before := count()
	time.Sleep(300 * time.Millisecond)
	if n := count(); before == 0 || n != before {
		t.Errorf("%d presses while loupe was slow, %d before", n-before, before)
	}
	w.mu.Lock()
	w.slowly = 0
	w.mu.Unlock()
	time.Sleep(600 * time.Millisecond)
	if n := count(); n == before {
		t.Error("the walk never went on")
	}
	w.call("DELETE", "/v1/runs/"+id, "", nil)
}

func TestAStoppedRunIssuesNothing(t *testing.T) {
	_, log := io.Pipe()
	r := newRun("x", runRequest{Targets: []string{simA}, Steps: 10}, caller{}, &appFile{}, nil, "explore", defaultTimings, log)
	w := r.walkers[0]
	w.checked = time.Now()
	r.stop("test")
	out, err := w.decide(&observation{Active: true, Controller: "Home", Controls: []control{{Name: "a", Kind: "view"}}}, "launch")
	if out != nil || err != errStopped || r.issued != 0 {
		t.Errorf("%+v, %v, %d issued", out, err, r.issued)
	}
}

func TestAPromptThatClosesByItselfLeavesNoTap(t *testing.T) {
	app := map[string]screen{"Home": {"photos": "?", "about": "About"}, "About": {"ok": "Home"}}
	w := newWorld(t, `{"controllers":[]}`, app)
	w.fleeting = true
	st, _ := w.finish(w.start(runBody("")))
	if len(w.tapped) != 0 || w.pressed("About/ok") != 1 || st.Reason != "nothing left to press" {
		t.Errorf("the app got %q, presses %v, %q", w.tapped, w.presses, st.Reason)
	}
}

func TestDeclineTriesNothingOnAnOldLook(t *testing.T) {
	button := func(text string, b string) string { return `{"text":"` + text + `","bounds":[` + b + `]}` }
	for name, c := range map[string]struct {
		nodes string
		code  int
		taps  []string
	}{
		// Once loupe says the prompt changed, OK may be the app's.
		"the prompt went away":  {button("Cancel", "0,0,50,20") + "," + button("OK", "50,0,100,20"), 409, []string{"Cancel"}},
		"two of them":           {button("Cancel", "0,0,50,20") + "," + button("Cancel", "0,90,50,110") + "," + button("Cancel", "0,90,50,110") + "," + button("OK", "50,0,100,20"), 200, []string{"OK"}},
		"a button and its text": {button("Cancel", "0,0,50,20") + "," + button("Cancel", "10,5,40,15"), 200, []string{"Cancel"}},
	} {
		var taps []string
		srv := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				io.WriteString(rw, `{"nodes":[{"class":"Application","text":" ","bounds":[0,0,100,200],"children":[`+c.nodes+`]}]}`)
				return
			}
			var b struct{ Expect struct{ Text string } }
			json.NewDecoder(r.Body).Decode(&b)
			taps = append(taps, b.Expect.Text)
			rw.WriteHeader(c.code)
			io.WriteString(rw, `{"code":"expectMismatch"}`)
		}))
		lc, err := newLoupe(srv.URL, "tok")
		if err != nil {
			t.Fatal(err)
		}
		if there, err := lc.decline(t.Context(), caller{}, simA); !there || err != nil || !slices.Equal(taps, c.taps) {
			t.Errorf("%s: tapped %q, %v, %v", name, taps, there, err)
		}
		srv.Close()
	}
}

func TestAPressWaitsForAClaimCheck(t *testing.T) {
	_, log := io.Pipe()
	r := newRun("x", runRequest{Targets: []string{simA}, Steps: 10}, caller{}, &appFile{}, nil, "explore", defaultTimings, log)
	w := r.walkers[0]
	sent := make(chan string, 1)
	w.conn = &agentConn{write: func(b []byte) error { sent <- string(b); return nil }}
	checked := func(at time.Time) {
		r.mu.Lock()
		w.checked = at
		r.mu.Unlock()
	}
	done := make(chan error, 1)
	send := func() { done <- w.send(reply{Op: "press"}) }

	// The process stalled after the press was chosen.
	checked(time.Now().Add(-2 * time.Second))
	go send()
	select {
	case m := <-sent:
		t.Fatalf("sent %s on an old check", m)
	case <-time.After(50 * time.Millisecond):
	}
	checked(time.Now())
	if err := <-done; err != nil || len(sent) != 1 {
		t.Errorf("%v, %d sent after a new check", err, len(sent))
	}

	<-sent
	checked(time.Now().Add(-2 * time.Second))
	go send()
	time.Sleep(50 * time.Millisecond) // until it waits
	r.stop("test")
	if err := <-done; err != errStopped || len(sent) != 0 {
		t.Errorf("%v, %d sent after the run stopped", err, len(sent))
	}
}

func TestAnAppInFrontIsNotAPrompt(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"share": "?", "about": "About"}, "About": {"ok": "Home"}})
	w.front = "Shop"
	st, _ := w.finish(w.start(runBody("")))
	if len(w.tapped) != 0 || len(w.specs) != 3 || st.Reason != "nothing left to press" {
		t.Errorf("tapped %v, %d launches, %q", w.tapped, len(w.specs), st.Reason)
	}
}

func TestBlockedPageDuringAHold(t *testing.T) {
	w := newWorld(t, `{"controllers":["Checkout"]}`, map[string]screen{
		"Home": {"list": "List"}, "List": {"row": "Home"}, "Checkout": {"confirm": "Home"}})
	w.drift = "Checkout"
	id := w.start(runBody(`,"holdOnNew":true`))
	after, same := 0, []bool{}
	for {
		var page struct {
			Steps  []step
			Status string
		}
		w.call("GET", fmt.Sprintf("/v1/runs/%s/steps?after=%d", id, after), "", &page)
		if page.Status == "stopped" && len(page.Steps) == 0 {
			break
		}
		for _, s := range page.Steps {
			if after = s.N; s.Held {
				var out map[string]bool
				w.call("POST", "/v1/runs/"+id+"/continue", fmt.Sprintf(`{"step":%d}`, s.N), &out)
				same = append(same, out["same"])
			}
		}
	}
	if w.pressed("Checkout/confirm") != 0 || w.pressed("Home/list") != 1 || !slices.Equal(same, []bool{true, false}) {
		t.Errorf("presses %v, same %v", w.presses, same)
	}
}

func TestFinishedRunsMakeRoom(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, wide())
	w.slow = 20 * time.Millisecond
	first := w.start(runBody(""))
	for range keepRuns + 5 {
		w.finish(w.start(`{"targets":["` + simB + `"],"package":"a.b","warmupMs":0,"hook":true,"steps":1}`))
	}
	var out struct{ Runs []runStatus }
	w.call("GET", "/v1/runs", "", &out)
	if len(out.Runs) != keepRuns || out.Runs[0].ID != first || out.Runs[0].Status == "stopped" {
		t.Errorf("%d runs kept, oldest %+v", len(out.Runs), out.Runs[0].ID)
	}
}

func TestHold(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"a": "B"}, "B": {"b": "Home"}})
	id := w.start(runBody(`,"holdOnNew":true`))
	after := 0
	for after < 2 {
		var page struct{ Steps []step }
		w.call("GET", fmt.Sprintf("/v1/runs/%s/steps?after=%d", id, after), "", &page)
		for _, s := range page.Steps {
			after = s.N
			if !s.Held {
				continue
			}
			time.Sleep(20 * time.Millisecond)
			w.mu.Lock()
			if len(w.presses) != s.N-1 {
				t.Errorf("pressed while step %d was held", s.N)
			}
			w.mu.Unlock()
			var out map[string]bool
			if code := w.call("POST", "/v1/runs/"+id+"/continue", fmt.Sprintf(`{"step":%d}`, s.N), &out); code != 200 || !out["same"] {
				t.Errorf("continue: %d %v", code, out)
			}
		}
	}
	if code := w.call("POST", "/v1/runs/"+id+"/continue", `{"step":1}`, nil); code != http.StatusConflict {
		t.Errorf("releasing twice answered %d", code)
	}

	w = newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"a": "Home"}})
	if st, _ := w.finish(w.start(runBody(`,"holdOnNew":true`))); !strings.Contains(st.Reason, "nobody released") || len(w.presses) != 0 {
		t.Errorf("an abandoned hold: %q, %v", st.Reason, w.presses)
	}
}

func TestOnlyARunsOwnLaunchGetsTheLibrary(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"a": "Home"}})
	if w.spec(simA, "a.b") != nil {
		t.Error("a launch with no run got the library")
	}
	id := w.start(runBody(`,"holdOnNew":true`))
	for w.call("GET", "/v1/runs/"+id+"/steps", "", nil); len(w.specs) == 0; {
		time.Sleep(time.Millisecond)
	}
	if w.spec(simA, "a.b") != nil || w.spec(simB, "a.b") != nil {
		t.Error("someone else's launch got the library")
	}
	if c, _, status := w.dial("wrong"); c == nil || !strings.Contains(status, "401") {
		t.Errorf("a wrong token was answered %q", status)
	}
	if code := w.call("POST", "/v1/runs", runBody(""), nil); code != http.StatusConflict {
		t.Errorf("a second run on the simulator answered %d", code)
	}
}

// An app waits for an answer for as long as its connection is open.
func TestAStoppedRunHangsUpOnAnAppItNeverMet(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"a": "Home"}})
	id := w.start(runBody(`,"holdOnNew":true`))
	var page struct{ Steps []step }
	for len(page.Steps) == 0 {
		w.call("GET", "/v1/runs/"+id+"/steps?after=0", "", &page)
	}
	w.mu.Lock()
	token := w.specs[0]["EXPLORE_TOKEN"]
	w.mu.Unlock()
	c, r, status := w.dial(token)
	if c == nil || !strings.Contains(status, "101") {
		t.Fatalf("the second connection was answered %q", status)
	}
	defer c.Close()
	w.call("DELETE", "/v1/runs/"+id, "", nil)
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := r.ReadByte(); err != io.EOF {
		t.Errorf("the connection outlived the run: %v", err)
	}
}

func TestUnreadableObservationStopsTheRun(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"a": "Home"}})
	w.garbage = true
	if st, _ := w.finish(w.start(runBody(""))); !strings.Contains(st.Reason, "unreadable") {
		t.Errorf("stopped by %q", st.Reason)
	}
}

func TestRequestsAreChecked(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {}})
	for body, want := range map[string]int{
		`{"target":"` + simA + `","package":"no.file"}`:                   422,
		`{"target":"00008110-000A","package":"a.b"}`:                      400,
		`{"target":"` + simA + `","package":"a.b","hook":true,"stepz":1}`: 400,
		`{"package":"a.b"}`: 400,
		`{"target":"` + simA + `","package":"a.b","hook":true,"steps":90000}`:   400,
		`{"target":"` + simA + `","package":"a.b"}`:                             422, // the app file names no screens
		`{"target":"` + simA + `","package":"a.b","fast":true}`:                 400,
		`{"target":"avd:x","package":"a.b","hook":true,"fast":true}`:            400,
		`{"targets":["avd:x","` + simA + `"],"package":"a.b"}`:                  400,
		`{"target":"` + simA + `","package":"a.b","hook":true,"headless":true}`: 400,
	} {
		if code := w.call("POST", "/v1/runs", body, nil); code != want {
			t.Errorf("%s answered %d, want %d", body, code, want)
		}
	}
	resp, err := http.Post(w.srv.URL+"/v1/runs", "application/json", strings.NewReader(runBody("")))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no credentials answered %d", resp.StatusCode)
	}
}

func TestStepsComeInPages(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"list": "List"}, "List": {"row": "Home"}})
	id := w.start(runBody(""))
	_, all := w.finish(id)
	var got []step
	for more := true; more; {
		var page struct {
			Steps []step
			More  bool
		}
		w.call("GET", fmt.Sprintf("/v1/runs/%s/steps?after=%d&limit=1", id, len(got)), "", &page)
		if len(page.Steps) != 1 {
			t.Fatalf("a page of %d steps after %d", len(page.Steps), len(got))
		}
		got, more = append(got, page.Steps...), page.More
	}
	if len(all) < 2 || len(got) != len(all) || got[len(got)-1].N != all[len(all)-1].N {
		t.Errorf("%d steps in pages, %d at once", len(got), len(all))
	}
	if code := w.call("GET", "/v1/runs/"+id+"/steps?limit=0", "", nil); code != http.StatusBadRequest {
		t.Errorf("limit=0 answered %d", code)
	}
}

func TestARunReadsTheCallersProject(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {}})
	repo := t.TempDir()
	path := filepath.Join(repo, projectFile)
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(`{"packages":["a.b"],"controllers":["Checkout"]}`), 0o644)
	req, _ := http.NewRequest("POST", w.srv.URL+"/v1/runs", strings.NewReader(runBody("")))
	req.Header.Set("X-Loupe-Proxy-Secret", "sec")
	req.Header.Set("X-Loupe-Agent", "claude")
	req.Header.Set("X-Loupe-Session", "s1")
	req.Header.Set("X-Loupe-Cwd", repo)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st runStatus
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	if len(st.AppFiles) != 2 || st.AppFiles[1] != path {
		t.Errorf("answered %d, having read %v; want %s too", resp.StatusCode, st.AppFiles, path)
	}
	w.finish(st.ID)
}

func TestPreviewMatchingModeChanged(t *testing.T) {
	w := newWorld(t, `{"controllers":[],"screens":[]}`, nil)
	repo := t.TempDir()
	path := filepath.Join(repo, projectFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"packages":["a.b"],"controllers":["CartVC"],"screens":["Cart"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var preview struct{ Digest string }
	project := fmt.Sprintf(`,"project":%q`, repo)
	body := `{"package":"a.b","target":"` + simA + `"` + project + `}`
	if code := w.call("POST", "/v1/protections/preview", body, &preview); code != 200 || preview.Digest == "" {
		t.Fatalf("outside preview answered %d: %+v", code, preview)
	}
	hooked := runBody(project + fmt.Sprintf(`,"digest":%q`, preview.Digest))
	if code := w.call("POST", "/v1/runs", hooked, nil); code != 409 {
		t.Fatalf("hooked start answered %d, want 409", code)
	}
	if _, err := os.Stat(filepath.Join(w.dir, "runs")); !os.IsNotExist(err) || w.claims != 0 {
		t.Fatal("mode mismatch reached log creation or a claim")
	}
}

func TestPreviewProtections(t *testing.T) {
	w := newWorld(t, `{"controllers":["Account"],"controls":["Import"]}`, map[string]screen{"Home": {"Edit": "Form"}})
	repo := t.TempDir()
	path, mine := filepath.Join(repo, projectFile), filepath.Join(w.dir, "mine", "a.b.json")
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const local = `{"controllers":[],"controls":["Import"],"idleQueues":["log"]}`
	const draft = `{"packages":["a.b"],"controllers":[],"screens":["Cart"],"controls":["Edit"],"appGroups":["group.a"]}`
	write(mine, local)
	project := fmt.Sprintf(`,"project":%q`, repo)
	preview := func(extra, source string) string {
		t.Helper()
		var got struct {
			Protections map[string][]protection
			Digest      string
		}
		body := `{"package":"a.b","target":"` + simA + `","hook":true` + extra + `}`
		if code := w.call("POST", "/v1/protections/preview", body, &got); code != 200 || got.Digest == "" {
			t.Fatalf("preview answered %d: %+v", code, got)
		}
		for key, want := range map[string][]protection{
			"controllers": {{"Account", "shipped"}},
			"screens":     {{"Cart", source}},
			"controls":    {{"Import", "shipped"}, {"Import", "mac"}, {"Edit", source}},
			"appGroups":   {{"group.a", source}},
			"idleQueues":  {{"log", "mac"}},
		} {
			if !slices.Equal(got.Protections[key], want) {
				t.Errorf("%s: got %v, want %v", key, got.Protections[key], want)
			}
		}
		return got.Digest
	}
	digest := preview(`,"draft":`+draft, "draft")
	start := runBody(project + fmt.Sprintf(`,"digest":%q`, digest))
	refuse := func(want int) {
		t.Helper()
		if code := w.call("POST", "/v1/runs", start, nil); code != want {
			t.Fatalf("start answered %d, want %d", code, want)
		}
	}
	refuse(422)
	write(path, `{"packages":["c.d"],"controllers":[]}`)
	refuse(422)
	write(path, draft)
	if preview(project, "project") != digest {
		t.Fatal("saving the draft changed its digest")
	}
	write(path, strings.Replace(draft, "Edit", "Open", 1))
	refuse(409)
	write(path, draft)
	write(mine, strings.Replace(local, "log", "trace", 1))
	refuse(409)
	if _, err := os.Stat(filepath.Join(w.dir, "runs")); !os.IsNotExist(err) || w.claims != 0 {
		t.Fatal("preview or refusal reached log creation or a claim")
	}
	write(mine, local)
	claim := w.claim
	w.claim = func() (int, string) {
		if w.claims == 1 {
			if err := os.WriteFile(path, []byte(`{"packages":["a.b"],"controllers":[]}`), 0o600); err != nil {
				t.Error(err)
			}
		}
		return claim()
	}
	w.finish(w.start(start))
	if w.pressed("Home/Edit") != 0 {
		t.Error("walk lost a reviewed protection after the claim")
	}
	w.finish(w.start(runBody(project)))
	if w.pressed("Home/Edit") == 0 {
		t.Error("a new run without a digest missed the edit")
	}
}

func TestPreviewValidation(t *testing.T) {
	w := newWorld(t, `{"controllers":[],"screens":[]}`, nil)
	const draft = `,"draft":{"packages":["a.b"],"screens":[]}`
	for _, c := range []struct {
		extra string
		want  int
	}{
		{"", 400},
		{draft + `,"project":"."`, 400},
		{draft + `,"hook":true`, 422},
		{strings.Replace(draft, "a.b", "c.d", 1), 422},
		{strings.Replace(draft, "[]", `[" "]`, 1), 422},
		{strings.Replace(draft, "}", `,"typo":[]}`, 1), 422},
		{draft, 200},
	} {
		body := `{"package":"a.b","targets":["` + simA + `"]` + c.extra + `}`
		if code := w.call("POST", "/v1/protections/preview", body, nil); code != c.want {
			t.Errorf("%s answered %d, want %d", body, code, c.want)
		}
	}
	if code := w.call("POST", "/v1/runs", runBody(draft), nil); code != 400 {
		t.Errorf("run with draft answered %d", code)
	}
}
