// Command explore is a loupe extension that walks an app on iOS
// simulators or Android emulators: it presses controls nobody has pressed yet
// and reports every step. It reads the screen and touches it through loupe, or
// through a small library loaded into the app when a run asks for the hook. It reaches devices only through loupe's HTTP API and imports none of
// loupe's code.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:18493", "listen address; loopback only")
	loupeURL := flag.String("loupe", "https://localhost:18456", "loupe base URL")
	src := flag.String("src", defaultSrcDir(), "directory holding ios/, android/ and apps/")
	dataDir := flag.String("data-dir", defaultDataDir(), "where the built library and run logs live")
	name := flag.String("name", "explore", "name to register with loupe")
	flag.Parse()

	if !loopback(*addr) {
		log.Fatalf("explore: -addr %s is not a loopback address", *addr)
	}
	token := loupeToken()
	if token == "" {
		log.Fatal("explore: no loupe token in LOUPE_TOKEN or ~/Library/Caches/loupe/token")
	}
	loupe, err := newLoupe(*loupeURL, token)
	if err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	s := newServer(serverConfig{
		Name: *name, Addr: ln.Addr().String(), Token: token, Secret: randomHex(32), DataDir: *dataDir,
		Loupe:        loupe,
		Apps:         appFiles{dirs: appDirs(*src, *dataDir)},
		Build:        newBuilder(filepath.Join(*src, "ios"), filepath.Join(*dataDir, "build"), ".dylib").lib,
		BuildAndroid: newBuilder(filepath.Join(*src, "android"), filepath.Join(*dataDir, "build"), ".android").lib,
	})
	go loupe.keepRegistered(s.cfg.Addr, *name, s.cfg.Secret)
	log.Printf("explore: %s listening on %s, loupe %s, data %s", *name, s.cfg.Addr, *loupeURL, *dataDir)
	log.Fatal(http.Serve(ln, s.handler()))
}

func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

func loupeToken() string {
	if t := os.Getenv("LOUPE_TOKEN"); t != "" {
		return t
	}
	home, _ := os.UserHomeDir()
	b, _ := os.ReadFile(filepath.Join(home, "Library/Caches/loupe/token"))
	return strings.TrimSpace(string(b))
}

// appDirs lists where app files are read from. Your own go in loupe's config
// directory, the last one here and the one a refused run names. Not under
// Caches, which macOS may empty. The data directories are where they used to go.
// They are still read, so that nobody's block list shrinks with an upgrade.
func appDirs(src, dataDir string) []string {
	dirs := []string{filepath.Join(src, "apps"), filepath.Join(defaultDataDir(), "apps")}
	if dataDir != defaultDataDir() {
		dirs = append(dirs, filepath.Join(dataDir, "apps"))
	}
	return append(dirs, yourAppsDir())
}

func yourAppsDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library/Application Support/loupe/explore/apps")
}

func defaultDataDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library/Caches/loupe/explore")
}

// defaultSrcDir is the directory this binary was built from.
func defaultSrcDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	return filepath.Dir(file)
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
