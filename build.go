package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// builder compiles the library once per version of its sources. The file name
// carries their hash, so an upgrade never loads an old library.
type builder struct {
	src, out, ext string
	mu            sync.Mutex
}

func newBuilder(src, out, ext string) *builder { return &builder{src: src, out: out, ext: ext} }

// lib is a file for iOS, and a directory of them for Android.
func (b *builder) lib() (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	files, _ := filepath.Glob(filepath.Join(b.src, "*"))
	sort.Strings(files)
	h := sha256.New()
	for _, f := range files {
		c, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s %d\n", filepath.Base(f), len(c))
		h.Write(c)
	}
	path := filepath.Join(b.out, "explore-"+hex.EncodeToString(h.Sum(nil))[:12]+b.ext)
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if err := os.MkdirAll(b.out, 0o755); err != nil {
		return "", err
	}
	tmp := path + ".tmp"
	os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	out, err := exec.Command("/bin/sh", filepath.Join(b.src, "build.sh"), tmp).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("building the library: %v: %s", err, compilerErrors(string(out)))
	}
	return path, os.Rename(tmp, path)
}

// compilerErrors keeps the lines that say what is wrong. clang follows each
// with source excerpts and notes, so the end of its output rarely does.
func compilerErrors(out string) string {
	var lines []string
	for l := range strings.Lines(out) {
		if strings.Contains(l, "error:") && len(lines) < 5 {
			lines = append(lines, strings.TrimSpace(l))
		}
	}
	if len(lines) > 0 {
		return strings.Join(lines, "; ")
	}
	out = strings.TrimSpace(out)
	return out[max(0, len(out)-400):]
}
