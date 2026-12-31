package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

// androidSpec asks what an Android launch should add, as loupe does.
func (w *world) androidSpec(target, pkg, abi string) (int, string) {
	b, _ := json.Marshal(map[string]any{"target": target, "platform": "android", "package": pkg, "abi": abi, "sdk": 36})
	resp, err := http.Post(w.srv.URL+"/launch-spec", "application/json", bytes.NewReader(b))
	if err != nil {
		w.t.Error(err)
		return 0, ""
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

func TestAndroidWithTheHook(t *testing.T) {
	const avd = "avd:pixel"
	w := newWorld(t, `{"screens":[]}`, nil)
	w.held = strings.ReplaceAll(claimsOf("s1", "2026-01-02T15:04:05Z"), simA, avd)
	screens := map[string]string{
		"a.b.HomeActivity": `{"class":"TextView","text":"Home","bounds":[60,140,400,220]},
			{"class":"LinearLayout","bounds":[0,300,1080,700],"children":[
				{"class":"Button","text":"Shop","bounds":[0,300,1080,420],"clickable":true}]}`,
		"a.b.ShopActivity": `{"class":"TextView","text":"Shop","bounds":[60,140,400,220]}`,
	}
	var got []string
	w.android = func(target, pkg string) {
		code, body := w.androidSpec(target, pkg, "arm64-v8a")
		var spec struct {
			Reverse string
			Agent   struct {
				So, Dex string
				Options map[string]string
			}
		}
		json.Unmarshal([]byte(body), &spec)
		if o := spec.Agent.Options; code != 200 || spec.Reverse != "explore" || spec.Agent.So != "/lib.android/arm64-v8a.so" ||
			spec.Agent.Dex != "/lib.android/explore.dex" || o["runtime"] != "@dex" || o["server"] != "explore" || o["token"] == "" || o["warmup"] == "" {
			t.Errorf("launch-spec answered %d %s", code, body)
		}
		go func() {
			c, r, _ := w.dial(spec.Agent.Options["token"])
			if c == nil {
				return
			}
			defer c.Close()
			for at := "a.b.HomeActivity"; ; {
				line := fmt.Sprintf(`{"active":true,"result":"ok","settleMs":3,"screen":{"width":1080,"height":2400,"activity":%q,"fragments":["a.b.CartFragment"],"nodes":[{"class":"FrameLayout","bounds":[0,0,1080,2400],"children":[%s]}]}}`, at, screens[at])
				io.WriteString(c, strings.NewReplacer("\n", "", "\t", "").Replace(line)+"\n")
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				var m struct {
					Op, Kind string
					Index    int
				}
				json.Unmarshal([]byte(l), &m)
				if m.Op == "press" {
					w.mu.Lock()
					got = append(got, fmt.Sprintf("%s %s %d", at[4:8], m.Kind, m.Index))
					w.mu.Unlock()
				}
				switch {
				case m.Op == "stop":
					return
				case m.Kind == "view":
					at = "a.b.ShopActivity"
				default:
					at = "a.b.HomeActivity"
				}
			}
		}()
	}
	id := w.start(fmt.Sprintf(`{"target":%q,"package":"a.b","hook":true,"warmupMs":0}`, avd))
	st, steps := w.finish(id)
	if st.Reason != "nothing left to press" {
		t.Errorf("stopped by %q", st.Reason)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	// The button is the fourth node of its tree, though it is the first control.
	if s := strings.Join(got, ", "); !strings.HasPrefix(s, "Home view 3, Shop back 0") {
		t.Errorf("the library was told %s", s)
	}
	if steps[0].Controller != "HomeActivity Home" {
		t.Errorf("started on %q", steps[0].Controller)
	}
	if code, body := w.androidSpec(avd, "a.b", "arm64-v8a"); code != http.StatusNoContent {
		t.Errorf("a launch that no run asked for was answered %d %s", code, body)
	}
}

func TestAnAndroidLibraryNeedsItsABI(t *testing.T) {
	w := newWorld(t, `{"screens":[]}`, nil)
	w.held = strings.ReplaceAll(claimsOf("s1", "2026-01-02T15:04:05Z"), simA, "avd:pixel")
	asked := make(chan int, 1)
	w.android = func(target, pkg string) {
		code, _ := w.androidSpec(target, pkg, "armeabi-v7a")
		select {
		case asked <- code:
		default:
		}
	}
	w.finish(w.start(`{"target":"avd:pixel","package":"a.b","hook":true,"warmupMs":0}`))
	if code := <-asked; code != http.StatusUnprocessableEntity {
		t.Errorf("answered %d", code)
	}
}

func TestAFragmentCanBeBlocked(t *testing.T) {
	d := &androidApp{place: place{android: true}}
	o, err := d.read([]byte(`{"active":true,"screen":{"width":1080,"height":2400,"activity":"a.b.HomeActivity","fragments":["a.b.PayFragment"],"nodes":[{"class":"TextView","text":"Home","bounds":[0,0,100,100]}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{"PayFragment", "HomeActivity"} {
		if (&appFile{Screens: []string{entry}}).blockedController(o) == "" {
			t.Errorf("%s is not blocked", entry)
		}
	}
	if _, err := d.read([]byte(`{"active":true,"screen":{"nodes":[]}}`)); err == nil {
		t.Error("a screen with nothing on it was read")
	}
}
