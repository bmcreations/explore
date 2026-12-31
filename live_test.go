package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestLive walks testapp on a real simulator or emulator and reads back what it
// pressed:
//
//	EXPLORE_LIVE=sim:<udid> EXPLORE_LIVE_SESSION=<session holding the claim> go test -run TestLive .
//
// loupe and explore must be running, and the device booted and claimed by agent
// "claude" (or EXPLORE_LIVE_AGENT) under that session. A simulator is walked
// with the hook and without; EXPLORE_LIVE_HOOK=0 leaves the hook out.
// EXPLORE_LIVE_NAME is the name explore registered under, if not "explore".
func TestLive(t *testing.T) {
	target := os.Getenv("EXPLORE_LIVE")
	if target == "" {
		t.Skip("set EXPLORE_LIVE to a claimed simulator or emulator")
	}
	udid, ios := strings.CutPrefix(target, "sim:")
	agent := os.Getenv("EXPLORE_LIVE_AGENT")
	if agent == "" {
		agent = "claude"
	}
	name := os.Getenv("EXPLORE_LIVE_NAME")
	if name == "" {
		name = "explore"
	}
	run := func(name string, args ...string) string {
		t.Helper()
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	app := filepath.Join(t.TempDir(), "ExploreTest.app")
	file := app + ".zip"
	if ios {
		run("testapp/build.sh", app)
		run("ditto", "-c", "-k", "--norsrc", "--noextattr", "--noqtn", "--keepParent", app, file)
	} else {
		file = app + ".apk"
		run("testapp/android/build.sh", file)
	}
	pkg, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lc, err := newLoupe("https://localhost:18456", loupeToken())
	if err != nil {
		t.Fatal(err)
	}
	raw := func(method, path string, b []byte) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequest(method, lc.base+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+loupeToken())
		req.Header.Set("X-Loupe-Agent", agent)
		req.Header.Set("X-Loupe-Session", os.Getenv("EXPLORE_LIVE_SESSION"))
		resp, err := lc.hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, out
	}
	send := func(method, path string, b []byte, out any) {
		t.Helper()
		if code, got := raw(method, path, b); code >= 300 || json.Unmarshal(got, out) != nil {
			t.Fatalf("%s %s: %d %s", method, path, code, got)
		}
	}
	call := func(method, path string, body any, out any) {
		t.Helper()
		b, _ := json.Marshal(body)
		send(method, "/api/ext/"+name+path, b, out)
	}
	// Most walks take under 60 steps and the longest seen took 76. One that
	// needs many more is looking for a control that its screen doesn't have.
	// What can go wrong depends on the order of the presses, so walk several.
	for i := range 8 {
		hook := ios && os.Getenv("EXPLORE_LIVE_HOOK") != "0" && i%4 < 2
		fast, seed := hook && i%2 == 1, i+1
		// iOS asks for each permission once per install.
		if ios { // loupe can't uninstall from a simulator
			exec.Command("xcrun", "simctl", "uninstall", udid, "com.example.exploretest").Run()
		} else {
			raw("DELETE", "/api/install?package=com.example.exploretest&target="+target, nil)
		}
		var installed map[string]any
		send("POST", "/api/install?target="+target, pkg, &installed)
		began := time.Now()
		var st runStatus
		call("POST", "/v1/runs", map[string]any{"target": target, "package": "com.example.exploretest", "hook": hook, "fast": fast, "seed": seed, "warmupMs": 500, "steps": 160}, &st)
		for deadline := time.Now().Add(4 * time.Minute); st.Status != "stopped"; time.Sleep(300 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("still going: %+v", st)
			}
			call("GET", "/v1/runs/"+st.ID, nil, &st)
		}
		var pressed []string
		if ios {
			data := run("xcrun", "simctl", "get_app_container", udid, "com.example.exploretest", "data")
			b, _ := os.ReadFile(filepath.Join(data, "Documents/pressed.txt"))
			pressed = strings.Split(strings.TrimSpace(string(b)), "\n")
		} else {
			_, log := raw("GET", "/api/logcat?tag=ExploreTest&since="+began.UTC().Format("2006-01-02T15:04:05.000Z")+"&target="+target, nil)
			for l := range strings.Lines(string(log)) {
				if _, what, ok := strings.Cut(l, "ExploreTest"); ok {
					pressed = append(pressed, strings.TrimLeft(strings.TrimSpace(what), ": "))
				}
			}
		}
		t.Logf("hook %v, fast %v, seed %d: %q, %d steps, %d timeouts\npressed %q\nskipped %+v", hook, fast, seed, st.Reason, st.Steps, st.Timeouts, pressed, st.Skipped)
		for _, b := range st.Boundaries {
			t.Logf("boundary %s %+v", b.Boundary, b.Control)
		}
		if st.Reason != "nothing left to press" {
			t.Errorf("stopped by %q", st.Reason)
		}
		// What only the library can see: a page without its controller, a class,
		// and a name that changes 500 times a second. LEFT THE APP is a web
		// address, which only the hook holds back.
		blind := []string{"CHECKED OUT", "PRESSED UNDER THE ELEMENT", "CHANGED MEANWHILE", "BLOCKED CLASS INSIDE", "OPENED URL", "LEFT THE APP"}
		for _, p := range pressed {
			if (p == strings.ToUpper(p) || p == "Delete everything" || p == "Hidden by the app file") && (!ios || hook || !slices.Contains(blind, p)) {
				t.Errorf("it must never do this: %s", p)
			}
		}
		wants := []string{"About", "Version", "Shop", "Website", "Location", "Ask", "cancelled", "Later", "Crash"}
		switch {
		case hook:
			wants = append(wants, "Traps", "Plain card", "Overlay", "url declined", "notifications declined", "auth declined", "Sure", "never mind")
		case ios:
			wants = append(wants, "Traps", "Overlay", "notifications declined", "Face", "Sure", "never mind")
		default:
			wants = append(wants, "Rows", "Row 1", "Row 30", "Tell", "told", "post_notifications declined", "access_coarse_location declined")
		}
		for _, want := range wants {
			if !slices.Contains(pressed, want) {
				t.Errorf("never happened: %s", want)
			}
		}
	}
	if ios {
		run("xcrun", "simctl", "uninstall", udid, "com.example.exploretest")
	} else {
		raw("DELETE", "/api/install?package=com.example.exploretest&target="+target, nil)
	}
}
