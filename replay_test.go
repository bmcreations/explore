package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func shop() map[string]screen {
	return map[string]screen{
		"Home":   {"list": "List", "about": "About"},
		"List":   {"row": "Detail", "homeTab": "Home"},
		"Detail": {"done": "List"},
		"About":  {"ok": "Home"},
	}
}

// actions is what each simulator did, in order.
func actions(steps []step) map[string][]string {
	did := map[string][]string{}
	for _, s := range steps {
		switch s.Action {
		case "press", "scroll":
			did[s.Target] = append(did[s.Target], s.Action+" "+s.FromController+"/"+s.Control.Name)
		case "reset":
			did[s.Target] = append(did[s.Target], "reset")
		}
	}
	return did
}

func replayBody(targets []string, lists ...[]press) string {
	b, _ := json.Marshal(map[string]any{"targets": targets, "package": "a.b", "warmupMs": 0, "hook": true, "replay": lists})
	return string(b)
}

func TestAReplayPressesTheSameControls(t *testing.T) {
	app := shop()
	app["Detail"]["scrollDetail"] = "Detail"
	app["End"] = screen{} // only a reset leaves it, and three ways in means one simulator takes two
	app["Home"]["end1"], app["Home"]["end2"], app["Home"]["end3"] = "End", "End", "End"
	first := newWorld(t, `{"controllers":[]}`, app)
	id := first.start(`{"targets":["` + simA + `","` + simB + `"],"package":"a.b","warmupMs":0,"hook":true,"steps":40,"seconds":20,"wipe":true}`)
	_, walked := first.finish(id)
	var list map[string]any
	if code := first.call("GET", "/v1/runs/"+id+"/replay", "", &list); code != http.StatusOK {
		t.Fatalf("%d %v", code, list)
	}
	if list["wipe"] != true || list["package"] != "a.b" || list["seconds"] != 20.0 || list["targets"] != nil {
		t.Errorf("list %v", list)
	}
	list["targets"] = []string{simA, simB}
	body, _ := json.Marshal(list)

	second := newWorld(t, `{"controllers":[]}`, app)
	st, steps := second.finish(second.start(string(body)))
	want, got := actions(walked), actions(steps)
	for _, sim := range []string{simA, simB} {
		if len(want[sim]) == 0 || !slices.Equal(want[sim], got[sim]) {
			t.Errorf("%s did %v, want %v", sim, got[sim], want[sim])
		}
	}
	if all := fmt.Sprint(want); !strings.Contains(all, "reset") || !strings.Contains(all, "scroll Detail/scrollDetail") {
		t.Errorf("the walk has no reset or no scroll to repeat: %s", all)
	}
	if st.Reason != "end of the replay" || st.Missed != 0 {
		t.Errorf("status %+v", st)
	}
	for _, s := range steps {
		if s.Missed {
			t.Errorf("missed %+v", s)
		}
	}
}

func TestAReplayKeepsItsOrderAndRepeats(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, shop())
	w.finish(w.start(replayBody([]string{simA}, []press{
		{Action: "press", On: "Home", Name: "list"},
		{Action: "press", On: "List", Name: "row"},
		{Action: "reset"},
		{Action: "press", On: "Home", Name: "list"},
		{Action: "press", On: "List", Name: "homeTab"},
	})))
	if got := strings.Join(w.pressesNow(), " "); got != "Home/list List/row Home/list List/homeTab" {
		t.Errorf("pressed %s", got)
	}
}

func TestAReplaySaysWhatItCouldNotPress(t *testing.T) {
	w := newWorld(t, `{"controllers":[],"controls":["about"]}`, shop())
	st, steps := w.finish(w.start(replayBody([]string{simA}, []press{
		{Action: "press", On: "Home", Name: "nope"},
		{Action: "press", On: "Home", Name: "about"}, // the app file still holds
		{Action: "press", On: "List", Name: "list"},  // right name, wrong screen
		{Action: "press", On: "Home", Name: "list"},
	})))
	if st.Missed != 3 || !slices.Equal(w.pressesNow(), []string{"Home/list"}) {
		t.Errorf("missed %d, pressed %v", st.Missed, w.pressesNow())
	}
	var missed []string
	for _, s := range steps {
		if s.Missed {
			missed = append(missed, s.Control.Name)
		}
	}
	if !slices.Equal(missed, []string{"nope", "about", "list"}) {
		t.Errorf("missed %v", missed)
	}
	if len(steps) != 5 { // the launch, three misses and a press: looking again is no step
		t.Errorf("%d steps", len(steps))
	}
}

func TestAReplayWaitsForAControl(t *testing.T) {
	app := map[string]screen{"Home": {"a": "Home", "rare": "Rare"}, "Rare": {"ok": "Home"}}
	w := newWorld(t, `{"controllers":[]}`, app)
	w.away = 3
	st, _ := w.finish(w.start(replayBody([]string{simA}, []press{
		{Action: "press", On: "Home", Name: "a"},
		{Action: "press", On: "Home", Name: "rare"},
	})))
	if st.Missed != 0 || w.pressed("Home/rare") != 1 {
		t.Errorf("missed %d, pressed %v", st.Missed, w.pressesNow())
	}
}

func TestAReplayClosesWhatCoversItsScreen(t *testing.T) {
	app := shop()
	app["Tip"] = screen{"close": "List"}
	w := newWorld(t, `{"controllers":[]}`, app)
	w.tip = true
	id := w.start(replayBody([]string{simA}, []press{
		{Action: "press", On: "Home", Name: "list"},
		{Action: "press", On: "List", Name: "row"},
		{Action: "press", On: "Detail", Name: "done"},
	}))
	st, steps := w.finish(id)
	if got := strings.Join(w.pressesNow(), " "); st.Missed != 0 || got != "Home/list List/row Detail/done" {
		t.Errorf("missed %d, pressed %s", st.Missed, got)
	}
	if s := steps[2]; s.Action != "dismiss" || s.FromController != "Tip" || s.Controller != "List" || s.Control != nil {
		t.Errorf("closing the tip was recorded as %+v", s)
	}
	var again struct{ Replay [][]press }
	if code := w.call("GET", "/v1/runs/"+id+"/replay", "", &again); code != http.StatusOK || len(again.Replay[0]) != 3 {
		t.Errorf("replaying it again: %d %+v", code, again)
	}
}

func TestAReplayPressesAgainWhatWasGone(t *testing.T) {
	for _, c := range []struct {
		flaky, missed int
		pressed       string
	}{{2, 0, "Home/list List/row"}, {3, 2, ""}} {
		w := newWorld(t, `{"controllers":[]}`, shop())
		w.flaky = c.flaky
		st, _ := w.finish(w.start(replayBody([]string{simA}, []press{
			{Action: "press", On: "Home", Name: "list"},
			{Action: "press", On: "List", Name: "row"},
		})))
		if got := strings.Join(w.pressesNow(), " "); st.Missed != c.missed || got != c.pressed {
			t.Errorf("gone %d times: missed %d, pressed %q", c.flaky, st.Missed, got)
		}
	}
}

func TestAReplayGivesUpOnWhatKeepsBeingCovered(t *testing.T) {
	app := shop()
	app["Tip"] = screen{"close": "List"}
	w := newWorld(t, `{"controllers":[]}`, app)
	w.tips, w.flaky = true, 10
	st, _ := w.finish(w.start(replayBody([]string{simA}, []press{{Action: "press", On: "Home", Name: "list"}})))
	if w.flaky != 7 || st.Missed != 1 || len(w.pressesNow()) != 0 {
		t.Errorf("%d tries left, missed %d, pressed %v", w.flaky, st.Missed, w.pressesNow())
	}
}

func TestAReplayPressesAgainAfterAPrompt(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, shop())
	w.late, w.flaky = true, 1
	st, _ := w.finish(w.start(replayBody([]string{simA}, []press{
		{Action: "press", On: "Home", Name: "list"},
		{Action: "press", On: "List", Name: "row"},
	})))
	if got := strings.Join(w.pressesNow(), " "); st.Missed != 0 || got != "Home/list List/row" {
		t.Errorf("missed %d, pressed %q", st.Missed, got)
	}
}

func TestAReplayDoesNotRepeatACrash(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"boom": "!", "about": "About"}, "About": {"ok": "Home"}})
	st, _ := w.finish(w.start(replayBody([]string{simA}, []press{
		{Action: "press", On: "Home", Name: "boom"},
		{Action: "press", On: "Home", Name: "boom"},
		{Action: "press", On: "Home", Name: "about"},
	})))
	if w.pressed("Home/boom") != 1 || w.pressed("Home/about") != 1 || st.Missed != 1 {
		t.Errorf("missed %d, pressed %v", st.Missed, w.pressesNow())
	}
}

func TestAReplayDoesWhatTheEntrySays(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, map[string]screen{"Home": {"scrollHome": "Home", "about": "Home"}})
	st, _ := w.finish(w.start(replayBody([]string{simA}, []press{
		{Action: "press", On: "Home", Name: "scrollHome"},
		{Action: "scroll", On: "Home", Name: "about"},
		{Action: "scroll", On: "Home", Name: "scrollHome"},
		{Action: "press", On: "Home", Name: "about"},
	})))
	if got := strings.Join(w.pressesNow(), " "); st.Missed != 2 || got != "Home/scrollHome Home/about" {
		t.Errorf("missed %d, pressed %s", st.Missed, got)
	}
}

func TestBadReplays(t *testing.T) {
	w := newWorld(t, `{"controllers":[]}`, shop())
	for _, extra := range []string{
		`,"replay":null`,
		`,"replay":[null]`,
		`,"replay":[[{"action":"reset","nmae":"x"}]]`,
		`,"replay":[]`,
		`,"replay":[[]]`,
		`,"replay":[[{"action":"reset"}],[{"action":"reset"}]]`,
		`,"replay":[[{"action":"press"}]]`,
		`,"replay":[[{"action":"jump","name":"x"}]]`,
		`,"replay":[[{"action":"reset"}]],"steps":5`,
		`,"replay":[[{"action":"reset"}]],"seed":5`,
	} {
		if code := w.call("POST", "/v1/runs", runBody(extra), nil); code != http.StatusBadRequest {
			t.Errorf("%s: %d", extra, code)
		}
	}
}

func TestARunThatCannotBeReplayed(t *testing.T) {
	app := shop()
	app["About"]["boom"] = "!"
	w := newWorld(t, `{"controllers":[]}`, app)
	id := w.start(runBody(""))
	w.finish(id)
	if code := w.call("GET", "/v1/runs/"+id+"/replay", "", nil); code != http.StatusConflict {
		t.Errorf("a run that crashed: %d", code)
	}
	slow := newWorld(t, `{"controllers":[]}`, wide())
	slow.slow = 20 * time.Millisecond
	id = slow.start(runBody(""))
	slow.call("GET", "/v1/runs/"+id+"/steps?after=0", "", nil) // it has begun
	if code := slow.call("GET", fmt.Sprintf("/v1/runs/%s/replay", id), "", nil); code != http.StatusConflict {
		t.Errorf("a run that is still going: %d", code)
	}
}
