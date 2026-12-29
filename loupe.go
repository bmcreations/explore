package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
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

// claim takes or renews the caller's claim. humanAgo is how long since a
// person last touched the device, or -1 when loupe doesn't say. Only a claim
// that waits is refused on a device marked hands off, hence the 1 ms.
func (c *loupeClient) claim(ctx context.Context, who caller, target string) (humanAgo time.Duration, err error) {
	var out struct {
		RecentHumanInputMs *int64 `json:"recentHumanInputMs"`
	}
	if err := c.call(ctx, who, "POST", "/api/claims", url.Values{"target": {target}, "wait": {"1ms"}}, nil, &out); err != nil {
		return -1, err
	}
	if out.RecentHumanInputMs == nil {
		return -1, nil
	}
	return time.Duration(*out.RecentHumanInputMs) * time.Millisecond, nil
}

func (c *loupeClient) launch(ctx context.Context, who caller, target, pkg string, with []string) error {
	return c.call(ctx, who, "POST", "/api/input", url.Values{"target": {target}},
		map[string]any{"action": "launch", "package": pkg, "relaunch": true, "with": with}, nil)
}

type uiNode struct {
	Text     string   `json:"text"`
	Desc     string   `json:"desc"`
	Children []uiNode `json:"children"`
}

// labels returns every text and description on the screen, iOS's own prompts
// included.
func (c *loupeClient) labels(ctx context.Context, who caller, target string) (map[string]bool, error) {
	var doc struct {
		Nodes []uiNode `json:"nodes"`
	}
	if err := c.call(ctx, who, "GET", "/api/ui", url.Values{"target": {target}, "interactive": {"1"}}, nil, &doc); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var walk func(uiNode)
	walk = func(n uiNode) {
		seen[n.Text], seen[n.Desc] = true, true
		for _, k := range n.Children {
			walk(k)
		}
	}
	for _, n := range doc.Nodes {
		walk(n)
	}
	return seen, nil
}

// tapText taps the one node with exactly this text, never a coordinate.
func (c *loupeClient) tapText(ctx context.Context, who caller, target, text string) error {
	return c.call(ctx, who, "POST", "/api/input", url.Values{"target": {target}},
		map[string]any{"action": "tap", "match": map[string]any{"text": text}}, nil)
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
