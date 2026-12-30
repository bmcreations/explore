//go:build darwin && cgo

package main

import (
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"testing"
	"time"
)

func TestTheWalkRunsAtAnAppsPriority(t *testing.T) {
	// until waits for the process to have raised threads, or to have none.
	until := func(want bool) bool {
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			out, err := exec.Command("ps", "-M", "-p", strconv.Itoa(os.Getpid())).Output()
			if err != nil {
				t.Fatal(err)
			}
			if regexp.MustCompile(`\b47T\b`).Match(out) == want {
				return true
			}
		}
		return false
	}
	if !until(false) {
		t.Fatal("a thread is raised before the walk")
	}
	w := newWorld(t, `{"controllers":[]}`, shop())
	w.slow = 100 * time.Millisecond
	id := w.start(runBody(""))
	if !until(true) {
		t.Error("no thread is raised during the walk")
	}
	w.finish(id)
	if !until(false) {
		t.Error("a thread is still raised after the walk")
	}
}
