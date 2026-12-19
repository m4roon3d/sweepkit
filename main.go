//go:debug winsymlink=0

// Sweepkit — a small Windows declutter tool.
// Runs a local web UI on 127.0.0.1 and opens it in the default browser.
package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed ui.html
var uiFS embed.FS

const version = "0.1.1"

var (
	token    string
	addr     string
	lastPing atomic.Int64

	mu  sync.Mutex
	job Job

	filesCounter atomic.Int64
	currentPath  atomic.Value

	cacheItems   []*Item
	projectItems []*Item
	projectRoot  string
	diskView     *DiskView

	cachesScanned   bool
	projectsScanned bool
)

type Job struct {
	Kind    string  `json:"kind"`
	Running bool    `json:"running"`
	Files   int64   `json:"files"`
	Current string  `json:"current"`
	Message string  `json:"message"`
	Seconds float64 `json:"seconds"`
	Seq     int     `json:"seq"`
	started time.Time
}

type Item struct {
	ID      string `json:"id"`
	Group   string `json:"group"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Files   int64  `json:"files"`
	Note    string `json:"note,omitempty"`
	Admin   bool   `json:"admin,omitempty"`
	Project string `json:"project,omitempty"`
	AgeDays int    `json:"ageDays"`
	// "contents" = empty the folder but keep it; "whole" = delete the folder itself
	Mode string `json:"mode"`
}

type DiskEntry struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	Files int64  `json:"files"`
	IsDir bool   `json:"isDir"`
	Link  bool   `json:"link,omitempty"`
}

type DiskView struct {
	Path    string       `json:"path"`
	Parent  string       `json:"parent"`
	Total   int64        `json:"total"`
	Files   int64        `json:"files"`
	Entries []*DiskEntry `json:"entries"`
	Hidden  int          `json:"hidden"`
	HiddenB int64        `json:"hiddenBytes"`
	Error   string       `json:"error,omitempty"`
}

type Drive struct {
	Path  string `json:"path"`
	Free  uint64 `json:"free"`
	Total uint64 `json:"total"`
}

func main() {
	b := make([]byte, 16)
	rand.Read(b)
	token = hex.EncodeToString(b)
	currentPath.Store("")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Println("Could not start local server:", err)
		pause()
		return
	}
	addr = ln.Addr().String()
	url := fmt.Sprintf("http://%s/?t=%s", addr, token)

	mux := http.NewServeMux()
	mux.HandleFunc("/", serveUI)
	mux.HandleFunc("/api/", handleAPI)

	fmt.Printf("Sweepkit %s\n\n", version)
	fmt.Println("Opening in your browser. If it doesn't open, paste this address into it:")
	fmt.Println("  " + url)
	fmt.Println("\nKeep this window open while you use Sweepkit. Close it to quit.")

	if os.Getenv("SWEEPKIT_NO_BROWSER") == "" {
		go func() { time.Sleep(300 * time.Millisecond); openBrowser(url) }()
	}
	go watchdog()
	if err := http.Serve(ln, mux); err != nil {
		fmt.Println("Server stopped:", err)
		pause()
	}
}

func pause() {
	if runtime.GOOS == "windows" {
		fmt.Println("Press Enter to close.")
		fmt.Scanln()
	}
}

// Quit a few minutes after the browser tab goes away, unless a job is running.
func watchdog() {
	for {
		time.Sleep(15 * time.Second)
		lp := lastPing.Load()
		if lp == 0 {
			continue
		}
		mu.Lock()
		running := job.Running
		mu.Unlock()
		if !running && time.Since(time.Unix(0, lp)) > 4*time.Minute {
			fmt.Println("Browser tab closed — exiting.")
			os.Exit(0)
		}
	}
}

func serveUI(w http.ResponseWriter, r *http.Request) {
	if r.Host != addr || r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, _ := uiFS.ReadFile("ui.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(data)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func handleAPI(w http.ResponseWriter, r *http.Request) {
	// Only our own page (same host, secret token in a custom header) may call the API.
	if r.Host != addr || r.Header.Get("X-Token") != token {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	lastPing.Store(time.Now().UnixNano())
	if r.URL.Path != "/api/state" && r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Path    string   `json:"path"`
		IDs     []string `json:"ids"`
		ID      string   `json:"id"`
		Refresh bool     `json:"refresh"`
	}
	if r.Method == http.MethodPost {
		json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
	}

	switch r.URL.Path {
	case "/api/state":
		writeJSON(w, snapshot())
	case "/api/ping":
		writeJSON(w, map[string]bool{"ok": true})
	case "/api/scan/caches":
		writeJSON(w, map[string]bool{"started": startJob("caches", scanCaches)})
	case "/api/scan/projects":
		root := strings.TrimSpace(req.Path)
		if root == "" {
			root = defaultProjectRoot()
		}
		root = normalize(root)
		if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
			writeJSON(w, map[string]any{"started": false, "error": "Folder not found: " + root})
			return
		}
		writeJSON(w, map[string]bool{"started": startJob("projects", func() string { return scanProjects(root) })})
	case "/api/scan/disk":
		p := strings.TrimSpace(req.Path)
		if p == "" {
			p = defaultDiskPath()
		}
		p = normalize(p)
		refresh := req.Refresh
		writeJSON(w, map[string]bool{"started": startJob("disk", func() string { return scanDisk(p, refresh) })})
	case "/api/clean":
		ids := req.IDs
		writeJSON(w, map[string]bool{"started": startJob("clean", func() string { return clean(ids) })})
	case "/api/reveal":
		if p := lookupPath(req.ID); p != "" {
			reveal(p)
		}
		writeJSON(w, map[string]bool{"ok": true})
	case "/api/quit":
		writeJSON(w, map[string]bool{"ok": true})
		go func() { time.Sleep(200 * time.Millisecond); os.Exit(0) }()
	default:
		http.NotFound(w, r)
	}
}

func normalize(p string) string {
	if len(p) == 2 && p[1] == ':' { // "C:" -> "C:\"
		p += string(os.PathSeparator)
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return filepath.Clean(p)
}

func startJob(kind string, fn func() string) bool {
	mu.Lock()
	if job.Running {
		mu.Unlock()
		return false
	}
	job = Job{Kind: kind, Running: true, started: time.Now(), Seq: job.Seq + 1}
	filesCounter.Store(0)
	currentPath.Store("")
	mu.Unlock()

	go func() {
		msg := ""
		defer func() {
			if rec := recover(); rec != nil {
				msg = fmt.Sprint("Something went wrong: ", rec)
			}
			mu.Lock()
			job.Running = false
			job.Message = msg
			job.Files = filesCounter.Load()
			job.Seconds = time.Since(job.started).Seconds()
			mu.Unlock()
		}()
		msg = fn()
	}()
	return true
}

func snapshot() map[string]any {
	mu.Lock()
	defer mu.Unlock()
	j := job
	if j.Running {
		j.Files = filesCounter.Load()
		j.Current, _ = currentPath.Load().(string)
		j.Seconds = time.Since(j.started).Seconds()
	}
	root := projectRoot
	if root == "" {
		root = defaultProjectRoot()
	}
	return map[string]any{
		"version":         version,
		"os":              runtime.GOOS,
		"job":             j,
		"caches":          cacheItems,
		"cachesScanned":   cachesScanned,
		"projects":        projectItems,
		"projectsScanned": projectsScanned,
		"projectRoot":     root,
		"disk":            diskView,
		"diskDefault":     defaultDiskPath(),
		"drives":          drives(),
	}
}

func drives() []Drive {
	var out []Drive
	for _, r := range listRoots() {
		free, total, ok := diskFree(r)
		if ok && total > 0 {
			out = append(out, Drive{Path: r, Free: free, Total: total})
		}
	}
	return out
}

func lookupPath(id string) string {
	mu.Lock()
	defer mu.Unlock()
	for _, it := range cacheItems {
		if it.ID == id {
			return it.Path
		}
	}
	for _, it := range projectItems {
		if it.ID == id {
			return it.Path
		}
	}
	if diskView != nil {
		if id == "dview" {
			return diskView.Path
		}
		for _, e := range diskView.Entries {
			if e.ID == id {
				return e.Path
			}
		}
	}
	return ""
}

func humanBytes(n int64) string {
	f := float64(n)
	units := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}
