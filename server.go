package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"bufio"
)

var targetRe = regexp.MustCompile(`^(sim:[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}|avd:[A-Za-z0-9._-]+)$`)

const keepRuns = 20

type serverConfig struct {
	Name, Addr, Token, Secret, DataDir string
	Loupe                              *loupeClient
	Apps                               appFiles
	Build, BuildAndroid                func() (string, error) // return the path of the library
	Timings                            *timings
}

type server struct {
	cfg  serverConfig
	mu   sync.Mutex
	runs []*run // oldest first
}

func newServer(cfg serverConfig) *server {
	if cfg.Timings == nil {
		cfg.Timings = &defaultTimings
	}
	return &server{cfg: cfg}
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/protections/preview", s.auth(s.previewProtections))
	mux.HandleFunc("POST /v1/runs", s.auth(s.createRun))
	mux.HandleFunc("GET /v1/runs", s.auth(s.listRuns))
	mux.HandleFunc("GET /v1/runs/{id}", s.auth(s.withRun(s.getRun)))
	mux.HandleFunc("DELETE /v1/runs/{id}", s.auth(s.withRun(s.deleteRun)))
	mux.HandleFunc("GET /v1/runs/{id}/steps", s.auth(s.withRun(s.getSteps)))
	mux.HandleFunc("GET /v1/runs/{id}/replay", s.auth(s.withRun(s.getReplay)))
	mux.HandleFunc("POST /v1/runs/{id}/continue", s.auth(s.withRun(s.continueRun)))
	mux.HandleFunc("POST /launch-spec", s.launchSpec)
	mux.HandleFunc("GET /agent", s.agent)
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func same(a, b string) bool {
	return b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// auth lets in what loupe passed through and whoever holds loupe's token.
// Anything else on the Mac can reach this port too.
func (s *server) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bearer, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !same(r.Header.Get("X-Loupe-Proxy-Secret"), s.cfg.Secret) && !same(bearer, s.cfg.Token) {
			fail(w, http.StatusUnauthorized, "call this through loupe at /api/ext/"+s.cfg.Name+"/, or send loupe's token")
			return
		}
		h(w, r)
	}
}

func (s *server) withRun(h func(http.ResponseWriter, *http.Request, *run)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, x := range s.runs {
			if x.id == r.PathValue("id") {
				s.mu.Unlock()
				h(w, r, x)
				s.mu.Lock()
				return
			}
		}
		fail(w, http.StatusNotFound, "no such run")
	}
}

func (s *server) previewProtections(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Package string          `json:"package"`
		Project string          `json:"project"`
		Draft   json.RawMessage `json:"draft"`
		Target  string          `json:"target"`
		Targets []string        `json:"targets"`
		Hook    bool            `json:"hook"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<25))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if (req.Project != "") == (req.Draft != nil) {
		fail(w, http.StatusBadRequest, "send either project or draft")
		return
	}
	mode := runRequest{Target: req.Target, Targets: req.Targets, Hook: req.Hook}
	if err := mode.normalize(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	rules := map[string][]protection{}
	app, err := s.cfg.Apps.resolve(req.Package, req.Project, r.Header.Get("X-Loupe-Cwd"), mode.byController(), req.Draft, rules)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"protections": rules, "digest": app.digest(req.Package)})
}

func (s *server) createRun(w http.ResponseWriter, r *http.Request) {
	var req runRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<25)) // room for a replay of 20000 presses with long labels
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := req.normalize(); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	who := callerOf(r)
	if who.Agent == "" || who.Session == "" {
		fail(w, http.StatusBadRequest, "send X-Loupe-Agent and X-Loupe-Session: the run holds each device under your claim")
		return
	}
	app, err := s.cfg.Apps.load(req.Package, req.Project, r.Header.Get("X-Loupe-Cwd"), req.byController())
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if req.Digest != nil {
		var digest string
		if err := json.Unmarshal(req.Digest, &digest); err != nil || digest != app.digest(req.Package) {
			fail(w, http.StatusConflict, "protections differ from the preview")
			return
		}
	}
	id := time.Now().Format("20060102-150405-") + randomHex(3)
	log, err := createLog(filepath.Join(s.cfg.DataDir, "runs", id+".jsonl"))
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	x := newRun(id, req, who, app, s.cfg.Loupe, s.cfg.Name, *s.cfg.Timings, log)

	// Take the devices before checking claims, so two requests can't both pass.
	s.mu.Lock()
	for _, other := range s.runs {
		for _, t := range other.req.Targets {
			for _, mine := range req.Targets {
				if t == mine && !other.stopped() {
					s.mu.Unlock()
					log.Close()
					fail(w, http.StatusConflict, "run "+other.id+" is already on "+t)
					return
				}
			}
		}
	}
	for len(s.runs) >= keepRuns {
		i := slices.IndexFunc(s.runs, (*run).stopped)
		if i < 0 {
			break
		}
		s.runs = slices.Delete(s.runs, i, i+1)
	}
	s.runs = append(s.runs, x)
	s.mu.Unlock()

	for _, wk := range x.walkers {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		why := wk.takeClaim(ctx)
		cancel()
		if why != "" {
			x.stop(why)
			fail(w, http.StatusConflict, why)
			return
		}
	}
	x.start()
	writeJSON(w, http.StatusCreated, x.status())
}

func createLog(path string) (io.WriteCloser, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
}

func (s *server) listRuns(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	runs := slices.Clone(s.runs[max(0, len(s.runs)-keepRuns):])
	s.mu.Unlock()
	out := []runStatus{}
	for _, x := range runs {
		out = append(out, x.status())
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": out})
}

func (s *server) getRun(w http.ResponseWriter, _ *http.Request, x *run) {
	writeJSON(w, http.StatusOK, x.status())
}

func (s *server) deleteRun(w http.ResponseWriter, _ *http.Request, x *run) {
	x.stop("stopped by the caller")
	writeJSON(w, http.StatusOK, x.status())
}

func (s *server) getSteps(w http.ResponseWriter, r *http.Request, x *run) {
	after := 0
	if v := r.URL.Query().Get("after"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			fail(w, http.StatusBadRequest, "after is the number of the last step you have")
			return
		}
		after = n
	}
	limit := math.MaxInt
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "limit is the most steps to send, at least 1")
			return
		}
		limit = n
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	steps := x.stepsAfter(ctx, after)
	st := x.status()
	// loupe's CLI and MCP tool cut an answer at 64 KiB, about 90 steps.
	more := len(steps) > limit
	if more {
		steps = steps[:limit]
	}
	writeJSON(w, http.StatusOK, map[string]any{"steps": steps, "more": more, "status": st.Status, "reason": st.Reason})
}

func (s *server) continueRun(w http.ResponseWriter, r *http.Request, x *run) {
	var body struct {
		Step int `json:"step"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&body); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	same, held := x.release(body.Step)
	if !held {
		fail(w, http.StatusConflict, "step "+strconv.Itoa(body.Step)+" is not held")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"same": same})
}

// launchSpec answers loupe, which asks before every launch that could carry
// this extension. Only a launch a run is waiting for gets the library; any
// other gets 204, so ordinary launches never carry code that presses buttons.
func (s *server) launchSpec(w http.ResponseWriter, r *http.Request) {
	var req struct{ Target, Platform, Package, ABI string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	x, wk, token, wipe := s.expected(req.Target, req.Package)
	build := s.cfg.Build
	switch {
	case wk == nil, req.Platform != "ios-simulator" && req.Platform != "android":
		w.WriteHeader(http.StatusNoContent)
		return
	case req.Platform == "android":
		if build = s.cfg.BuildAndroid; req.ABI != "arm64-v8a" && req.ABI != "x86_64" {
			fail(w, http.StatusUnprocessableEntity, "there is no library for "+strconv.Quote(req.ABI))
			return
		}
	}
	lib, err := build()
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Platform == "android" {
		writeJSON(w, http.StatusOK, map[string]any{"reverse": s.cfg.Name, "agent": map[string]any{
			"so": filepath.Join(lib, req.ABI+".so"), "dex": filepath.Join(lib, "explore.dex"),
			"options": map[string]string{"runtime": "@dex", "server": s.cfg.Name, "token": token, "warmup": strconv.Itoa(*x.req.WarmupMs)},
		}})
		return
	}
	env := map[string]string{
		"DYLD_INSERT_LIBRARIES": lib,
		"EXPLORE_SERVER":        s.cfg.Addr,
		"EXPLORE_TOKEN":         token,
		"EXPLORE_WARMUP_MS":     strconv.Itoa(*x.req.WarmupMs),
	}
	if x.req.Fast {
		env["EXPLORE_FAST"] = "1"
		env["OS_ACTIVITY_MODE"] = "disable"
		if len(x.app.IdleQueues) > 0 {
			env["EXPLORE_IDLE_QUEUES"] = strings.Join(x.app.IdleQueues, ",")
		}
	}
	if x.req.Headless {
		env["EXPLORE_HEADLESS"] = "1"
	} else if x.req.Fast {
		env["EXPLORE_PICTURES"] = filepath.Join(s.cfg.DataDir, "pictures")
	}
	if wipe {
		env["EXPLORE_WIPE"] = x.req.Package
		if len(x.app.AppGroups) > 0 {
			env["EXPLORE_WIPE_GROUPS"] = strings.Join(x.app.AppGroups, ",")
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"env": env})
}

// expected finds the walker waiting for this launch and uses the wait up.
func (s *server) expected(target, pkg string) (*run, *walker, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.runs {
		if x.stopped() || x.req.Package != pkg {
			continue
		}
		x.mu.Lock()
		for _, wk := range x.walkers {
			if wk.target == target && wk.expecting {
				wk.expecting = false
				token, wipe := wk.token, wk.wiping
				x.mu.Unlock()
				return x, wk, token, wipe
			}
		}
		x.mu.Unlock()
	}
	return nil, nil, "", false
}

func (s *server) walkerFor(token string) *walker {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.runs {
		x.mu.Lock()
		for _, wk := range x.walkers {
			if same(token, wk.token) {
				x.mu.Unlock()
				return wk
			}
		}
		x.mu.Unlock()
	}
	return nil
}

// agent is where the library connects. The request is upgraded and both sides
// then send one JSON value per line: observations in, replies out. One open
// connection means a crash shows at once, as the connection closing.
func (s *server) agent(w http.ResponseWriter, r *http.Request) {
	token := r.Header.Get("X-Explore-Token")
	wk := s.walkerFor(token)
	if wk == nil {
		fail(w, http.StatusUnauthorized, "no run is waiting for this app")
		return
	}
	nc, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := io.WriteString(nc, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: explore\r\n\r\n"); err != nil {
		nc.Close()
		return
	}
	c := &agentConn{token: token, in: make(chan *observation, 1), gone: make(chan struct{}), close: func() { nc.Close() },
		write: func(b []byte) error {
			nc.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_, err := nc.Write(b)
			return err
		}}
	read := func(line []byte) (*observation, error) {
		o := &observation{}
		return o, json.Unmarshal(line, o)
	}
	if wk.android() {
		app, send := &androidApp{place: place{android: true}}, c.write
		read = app.read
		c.write = func(b []byte) error {
			b, err := app.reply(b)
			if err != nil {
				return err
			}
			return send(b)
		}
	}
	defer func() { nc.Close(); close(c.gone); close(c.in) }()
	// The walker may be over before it takes the connection, and the app waits
	// for an answer until this closes.
	defer context.AfterFunc(wk.run.ctx, func() { nc.Close() })()
	select {
	case wk.conns <- c:
	case <-wk.run.done:
		return
	}
	for {
		line, err := readLine(rw.Reader, 4<<20)
		if err != nil {
			return
		}
		hurry()
		o, err := read(line)
		if err != nil {
			wk.run.stop(fmt.Sprintf("%s sent something unreadable: %v", wk.target, err))
			return
		}
		select {
		case c.in <- o:
		case <-wk.run.done:
			return
		}
	}
}

func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		line = append(line, part...)
		if len(line) > limit {
			return nil, errors.New("line too long")
		}
		if err == nil {
			return line, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
	}
}
