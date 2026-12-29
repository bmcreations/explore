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

// TestLive walks testapp on a real simulator and reads back what it pressed:
//
//	EXPLORE_LIVE=sim:<udid> EXPLORE_LIVE_SESSION=<session holding the claim> go test -run TestLive .
//
// loupe and explore must be running, and the simulator booted and claimed by
// agent "claude" (or EXPLORE_LIVE_AGENT) under that session.
func TestLive(t *testing.T) {
	target := os.Getenv("EXPLORE_LIVE")
	if target == "" {
		t.Skip("set EXPLORE_LIVE to a claimed simulator")
	}
	udid := strings.TrimPrefix(target, "sim:")
	agent := os.Getenv("EXPLORE_LIVE_AGENT")
	if agent == "" {
		agent = "claude"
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
	run("testapp/build.sh", app)
	run("ditto", "-c", "-k", "--norsrc", "--noextattr", "--noqtn", "--keepParent", app, app+".zip")
	zip, err := os.ReadFile(app + ".zip")
	if err != nil {
		t.Fatal(err)
	}
	lc, err := newLoupe("https://localhost:18456", loupeToken())
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path string, b []byte, out any) {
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
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 300 || json.Unmarshal(raw, out) != nil {
			t.Fatalf("%s %s: %s %s", method, path, resp.Status, raw)
		}
	}
	call := func(method, path string, body any, out any) {
		t.Helper()
		b, _ := json.Marshal(body)
		send(method, "/api/ext/explore"+path, b, out)
	}
	// Most walks take under 60 steps and the longest seen took 76. One that
	// needs many more is looking for a control that its screen doesn't have.
	// What can go wrong depends on the order of the presses, so walk several.
	for i := range 8 {
		fast, seed := i%2 == 1, i+1
		// Loupe can't uninstall from a simulator, and iOS asks for each
		// permission once per install.
		exec.Command("xcrun", "simctl", "uninstall", udid, "com.example.exploretest").Run()
		var installed map[string]any
		send("POST", "/api/install?target="+target, zip, &installed)
		var st runStatus
		call("POST", "/v1/runs", map[string]any{"target": target, "package": "com.example.exploretest", "fast": fast, "seed": seed, "warmupMs": 500, "steps": 120}, &st)
		for deadline := time.Now().Add(3 * time.Minute); st.Status != "stopped"; time.Sleep(300 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("still going: %+v", st)
			}
			call("GET", "/v1/runs/"+st.ID, nil, &st)
		}
		data := run("xcrun", "simctl", "get_app_container", udid, "com.example.exploretest", "data")
		b, _ := os.ReadFile(filepath.Join(data, "Documents/pressed.txt"))
		pressed := strings.Split(strings.TrimSpace(string(b)), "\n")
		t.Logf("fast %v, seed %d: %q, %d steps, %d timeouts\npressed %q\nskipped %+v", fast, seed, st.Reason, st.Steps, st.Timeouts, pressed, st.Skipped)
		for _, b := range st.Boundaries {
			t.Logf("boundary %s %+v", b.Boundary, b.Control)
		}
		if st.Reason != "nothing left to press" {
			t.Errorf("stopped by %q", st.Reason)
		}
		for _, p := range pressed {
			if p == strings.ToUpper(p) || p == "Delete everything" || p == "Hidden by the app file" {
				t.Errorf("it must never do this: %s", p)
			}
		}
		for _, want := range []string{"About", "Traps", "Plain card", "Shop", "Overlay", "Version", "Website", "url declined", "notifications declined", "auth declined", "Location", "Ask", "cancelled", "Sure", "never mind", "Later", "Crash"} {
			if !slices.Contains(pressed, want) {
				t.Errorf("never happened: %s", want)
			}
		}
	}
	run("xcrun", "simctl", "uninstall", udid, "com.example.exploretest")
}
