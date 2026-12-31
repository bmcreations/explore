package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// caller names whoever started a run. Loupe checks claims against it, so every
// call explore makes for the run carries it.
type caller struct{ Agent, Session string }

func callerOf(r *http.Request) caller {
	return caller{r.Header.Get("X-Loupe-Agent"), r.Header.Get("X-Loupe-Session")}
}

type loupeClient struct {
	base, token string
	hc          *http.Client
}

func newLoupe(base, token string) (*loupeClient, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		// Loupe's certificate is its own, and the connection never leaves this Mac.
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	default:
		return nil, fmt.Errorf("explore: -loupe %s is not on this Mac; the app under test loads a library from this Mac's disk", base)
	}
	return &loupeClient{base: base, token: token, hc: &http.Client{Transport: tr}}, nil
}

// apiError is an answer from loupe that is not a 200.
type apiError struct {
	Path   string
	Status int
	Code   string
	Msg    string
}

func (e *apiError) Error() string {
	what := e.Code
	if what == "" {
		what = e.Msg
	}
	return fmt.Sprintf("loupe %s answered %d %s", e.Path, e.Status, what)
}

func (c *loupeClient) call(ctx context.Context, who caller, method, path string, q url.Values, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	if who.Agent != "" {
		req.Header.Set("X-Loupe-Agent", who.Agent)
	}
	if who.Session != "" {
		req.Header.Set("X-Loupe-Session", who.Session)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var e struct{ Error, Code string }
		if json.Unmarshal(b, &e) != nil {
			e.Error = string(bytes.TrimSpace(b))
		}
		return &apiError{path, resp.StatusCode, e.Code, e.Error}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(b, out)
}

// claim is one simulator's claim. Since tells it from a later one by the same
// caller.
type claim struct {
	Target  string    `json:"target"`
	Agent   string    `json:"agent"`
	Session string    `json:"session"`
	Since   time.Time `json:"since"`
	// RecentHumanInputMs is how long ago a person last touched the device,
	// when loupe knows. Only claim's answer has it.
	RecentHumanInputMs *int64 `json:"recentHumanInputMs"`
}

// claim takes or renews the caller's claim. Only a claim that waits is refused
// on a device marked hands off, hence the 1 ms.
func (c *loupeClient) claim(ctx context.Context, who caller, target string) (got claim, err error) {
	err = c.call(ctx, who, "POST", "/api/claims", url.Values{"target": {target}, "wait": {"1ms"}}, nil, &got)
	return got, err
}

// holder returns the target's claim, or nil. Asking renews nothing.
func (c *loupeClient) holder(ctx context.Context, who caller, target string) (*claim, error) {
	var all []claim
	if err := c.call(ctx, who, "GET", "/api/claims", nil, nil, &all); err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].Target == target {
			return &all[i], nil
		}
	}
	return nil, nil
}

func (c *loupeClient) release(ctx context.Context, who caller, target string) error {
	return c.call(ctx, who, "DELETE", "/api/claims", url.Values{"target": {target}}, nil, nil)
}

func (c *loupeClient) launch(ctx context.Context, who caller, target, pkg string, with []string) error {
	return c.call(ctx, who, "POST", "/api/input", url.Values{"target": {target}},
		map[string]any{"action": "launch", "package": pkg, "relaunch": true, "with": with}, nil)
}

// foreground is the app in front, on Android.
type foreground struct {
	Package, Activity string
	PID               int
}

func (c *loupeClient) foreground(ctx context.Context, who caller, target string) (f foreground, err error) {
	err = c.call(ctx, who, "GET", "/api/app", url.Values{"target": {target}}, nil, &f)
	return f, err
}

// running says whether the app has a process, in front or not.
func (c *loupeClient) running(ctx context.Context, who caller, target, pkg string) (bool, error) {
	err := c.call(ctx, who, "GET", "/api/app", url.Values{"target": {target}, "package": {pkg}}, nil, nil)
	var e *apiError
	if errors.As(err, &e) && e.Code == "appNotRunning" {
		return false, nil
	}
	return err == nil, err
}

func (c *loupeClient) ui(ctx context.Context, who caller, target string) (*uiDoc, error) {
	doc := &uiDoc{}
	err := c.call(ctx, who, "GET", "/api/ui", url.Values{"target": {target}}, nil, doc)
	return doc, err
}

// act does to a control what a finger would. Its frame is in device pixels, as
// /api/ui gave it.
func (c *loupeClient) act(ctx context.Context, who caller, target string, k *control) error {
	x, y := int(k.Frame[0]+k.Frame[2]/2), int(k.Frame[1]+k.Frame[3]/2)
	body := map[string]any{"action": "tap", "x": x, "y": y}
	switch k.Kind {
	case "scroll":
		body = map[string]any{"action": "scroll", "direction": "down", "x": x, "y": y}
	case "back":
		body = map[string]any{"action": "button", "button": "back"}
	}
	return c.call(ctx, who, "POST", "/api/input", url.Values{"target": {target}}, body, nil)
}

var errPerson = errors.New("a prompt is waiting for a person")

// iOS ignores a tap on a prompt for its first 0.4 s, and loupe then waits 3 s
// for the prompt to go before it says so.
const promptReady = 500 * time.Millisecond

// An Android app with the hook knows that something covers it before the tree
// shows what.
const promptDrawn = time.Second

// decline says no to the system prompt on screen, and whether there was one to
// say it to. errPerson means loupe leaves this one to a person.
func (c *loupeClient) decline(ctx context.Context, who caller, target string) (bool, error) {
	var doc *uiDoc
	for began := time.Now(); ; sleep(ctx, 50*time.Millisecond) {
		doc = &uiDoc{}
		if err := c.call(ctx, who, "GET", "/api/ui", url.Values{"target": {target}, "interactive": {"1"}}, nil, doc); err != nil {
			return false, err
		}
		if doc.Prompt != nil || strings.HasPrefix(target, "sim:") || time.Since(began) > promptDrawn {
			break
		}
	}
	if p := doc.Prompt; p != nil {
		switch {
		case p.AnsweredBy == "person":
			return false, errPerson
		case p.AnsweredBy == "rule": // loupe is about to
			return true, nil
		case slices.Contains(p.Choices, "deny"):
			answer := func() error {
				return c.call(ctx, who, "POST", "/api/input", url.Values{"target": {target}},
					map[string]any{"action": "answer", "prompt": p.ID, "choice": "deny"}, nil)
			}
			if strings.HasPrefix(target, "sim:") {
				sleep(ctx, promptReady)
			}
			err := answer()
			var refused *apiError
			if errors.As(err, &refused) && refused.Code == "promptBlocked" {
				err = answer()
			}
			return true, err
		}
	}
	if !strings.HasPrefix(target, "sim:") { // Android names no app in the tree, so a Cancel there may be the app's
		return false, nil
	}
	nodes := promptNodes(doc)
	for _, text := range dismissals {
		n := nodes[text]
		if n == nil {
			continue
		}
		err := c.tapNode(ctx, who, target, n, text)
		var refused *apiError
		if err == nil || errors.As(err, &refused) && refused.Code == "expectMismatch" {
			return true, nil // when refused, the screen changed, and another button read with this one may be gone too
		}
	}
	return false, nil
}

// promptNodes returns what is on the screen by its text and description when
// what is in front is iOS itself, and nothing when it is an app: an app's own OK
// or Cancel is not a prompt to decline. Loupe names the app in front in the first
// node and leaves it blank for iOS. Words in two places are left out, since only
// one of them may be the prompt's; a button and the text in it are one place.
func promptNodes(doc *uiDoc) map[string]*uiNode {
	seen := map[string]*uiNode{}
	if len(doc.Nodes) == 0 || strings.TrimSpace(doc.Nodes[0].Text) != "" {
		return seen
	}
	for _, f := range everything(doc) {
		if f.Bounds[2] > f.Bounds[0] && f.Bounds[3] > f.Bounds[1] {
			for _, words := range []string{f.Text, f.Desc} {
				if n, ok := seen[words]; ok && (n == nil || !within(f.Bounds, n.Bounds) && !within(n.Bounds, f.Bounds)) {
					seen[words] = nil
				} else {
					seen[words] = f.uiNode
				}
			}
		}
	}
	return seen
}

func within(a, b [4]int) bool {
	return a[0] >= b[0] && a[1] >= b[1] && a[2] <= b[2] && a[3] <= b[3]
}

// tapNode taps the middle of n, which loupe refuses unless something that reads
// text is still there. Matching by text alone would find it anywhere on the
// screen, so once the prompt was gone a button of the app could take the tap.
func (c *loupeClient) tapNode(ctx context.Context, who caller, target string, n *uiNode, text string) error {
	b := n.Bounds
	return c.call(ctx, who, "POST", "/api/input", url.Values{"target": {target}}, map[string]any{"action": "tap",
		"x": (b[0] + b[2]) / 2, "y": (b[1] + b[3]) / 2, "expect": map[string]any{"text": text}}, nil)
}

func (c *loupeClient) register(listen, name, secret string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.call(ctx, caller{}, "POST", "/api/extensions", nil, map[string]any{
		"name": name, "url": "http://" + listen, "label": "Explore", "launch": true, "proxySecret": secret,
	}, nil)
}

// keepRegistered registers every 30 s, inside loupe's 90 s expiry, so a loupe
// restart heals on its own.
func (c *loupeClient) keepRegistered(listen, name, secret string) {
	failing := false
	for {
		err := c.register(listen, name, secret)
		if err != nil && !failing {
			log.Printf("explore: registering with loupe: %v", err)
		} else if err == nil && failing {
			log.Printf("explore: registered with loupe")
		}
		failing = err != nil
		time.Sleep(30 * time.Second)
	}
}
