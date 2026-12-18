package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type stat struct{ size, files int64 }

// Sizes of every folder seen during a disk scan, so drilling down is instant.
var (
	dirCacheMu sync.RWMutex
	dirCache   = map[string]stat{}
)

func isLink(t fs.FileMode) bool { return t&(fs.ModeSymlink|fs.ModeIrregular) != 0 }

func tick(p string) {
	if filesCounter.Add(1)%512 == 0 {
		currentPath.Store(p)
	}
}

// sizeTree adds up regular files under p. Links and junctions are never followed.
func sizeTree(p string, remember bool) stat {
	var s stat
	entries, err := os.ReadDir(p)
	if err != nil {
		return s
	}
	for _, e := range entries {
		full := filepath.Join(p, e.Name())
		if e.IsDir() {
			c := sizeTree(full, remember)
			s.size += c.size
			s.files += c.files
			continue
		}
		if isLink(e.Type()) {
			continue
		}
		if info, err := e.Info(); err == nil {
			s.size += info.Size()
			s.files++
		}
		tick(full)
	}
	if remember {
		dirCacheMu.Lock()
		dirCache[p] = s
		dirCacheMu.Unlock()
	}
	return s
}

func cachedSize(p string) stat {
	dirCacheMu.RLock()
	s, ok := dirCache[p]
	dirCacheMu.RUnlock()
	if ok {
		return s
	}
	return sizeTree(p, true)
}

func forgetUnder(p string) {
	dirCacheMu.Lock()
	defer dirCacheMu.Unlock()
	prefix := strings.TrimRight(p, `\/`) + string(os.PathSeparator)
	for k := range dirCache {
		if k == p || strings.HasPrefix(k, prefix) {
			delete(dirCache, k)
		}
	}
}

// parallel runs fn over n items with a few workers.
func parallel(n, workers int, fn func(i int)) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, workers)
	for i := 0; i < n; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func(i int) {
			defer func() { <-sem; wg.Done() }()
			fn(i)
		}(i)
	}
	wg.Wait()
}

// ---------- Caches ----------

type cacheDef struct {
	Group, Name, Path, Note string
	Admin                   bool
}

func scanCaches() string {
	defs := cacheLocations()
	var items []*Item
	seen := map[string]bool{}
	for _, d := range defs {
		if d.Path == "" || seen[strings.ToLower(d.Path)] {
			continue
		}
		fi, err := os.Lstat(d.Path)
		if err != nil || !fi.IsDir() {
			continue
		}
		seen[strings.ToLower(d.Path)] = true
		items = append(items, &Item{
			ID: fmt.Sprintf("c%d", len(items)), Group: d.Group, Name: d.Name, Path: d.Path,
			Note: d.Note, Admin: d.Admin, Mode: "contents", AgeDays: -1,
		})
	}
	// Keep each group together, in the order groups first appear.
	order := map[string]int{}
	for _, it := range items {
		if _, ok := order[it.Group]; !ok {
			order[it.Group] = len(order)
		}
	}
	sort.SliceStable(items, func(a, b int) bool { return order[items[a].Group] < order[items[b].Group] })
	for i, it := range items {
		it.ID = fmt.Sprintf("c%d", i)
	}
	parallel(len(items), 4, func(i int) {
		s := sizeTree(items[i].Path, false)
		items[i].Size, items[i].Files = s.size, s.files
	})
	var total int64
	for _, it := range items {
		total += it.Size
	}
	mu.Lock()
	cacheItems = items
	cachesScanned = true
	mu.Unlock()
	return fmt.Sprintf("Found %s in %d cache locations", humanBytes(total), len(items))
}

// ---------- Project build artefacts ----------

var (
	alwaysSkip = map[string]bool{".git": true, ".hg": true, ".svn": true, "$recycle.bin": true, "system volume information": true}
	// System folders, skipped only directly under a drive root.
	rootSkip = map[string]bool{"windows": true, "program files": true, "program files (x86)": true,
		"programdata": true, "proc": true, "sys": true, "dev": true, "snap": true, "usr": true, "var": true}
	// Tool caches in the home folder — the Caches tab covers these.
	homeSkip = map[string]bool{"appdata": true, ".cache": true, ".npm": true, ".gradle": true, ".m2": true,
		".nuget": true, ".cargo": true, ".rustup": true, "go": true, ".android": true, ".pub-cache": true}
)

type siblings struct {
	names             map[string]bool
	dotnet, terraform bool
}

func readSiblings(entries []os.DirEntry) siblings {
	s := siblings{names: map[string]bool{}}
	for _, e := range entries {
		n := strings.ToLower(e.Name())
		s.names[n] = true
		switch filepath.Ext(n) {
		case ".csproj", ".fsproj", ".vbproj":
			s.dotnet = true
		case ".tf":
			s.terraform = true
		}
	}
	return s
}

func (s siblings) has(names ...string) bool {
	for _, n := range names {
		if s.names[n] {
			return true
		}
	}
	return false
}

// matchArtefact says whether folder `name` inside a project is a regenerable build output or cache.
func matchArtefact(name, full string, sib siblings) (kind, note string, ok bool) {
	switch name {
	case "node_modules":
		if sib.has("package.json") {
			return "Node.js", "Restore with npm / pnpm / yarn install", true
		}
	case ".venv", "venv", "env", ".env", "virtualenv":
		if _, err := os.Stat(filepath.Join(full, "pyvenv.cfg")); err == nil {
			return "Python venv", "Recreate the venv and pip install", true
		}
	case "target":
		if sib.has("cargo.toml") {
			return "Rust", "Rebuilt by cargo build", true
		}
		if sib.has("pom.xml") {
			return "Maven", "Rebuilt by mvn package", true
		}
	case "build":
		if sib.has("build.gradle", "build.gradle.kts") {
			return "Gradle / Android", "Rebuilt by Gradle", true
		}
		if sib.has("pubspec.yaml") {
			return "Flutter", "Rebuilt by flutter build", true
		}
	case ".gradle":
		if sib.has("settings.gradle", "settings.gradle.kts", "build.gradle", "build.gradle.kts", "gradlew") {
			return "Gradle / Android", "Project-level Gradle cache", true
		}
	case ".dart_tool":
		if sib.has("pubspec.yaml") {
			return "Flutter", "Restored by flutter pub get", true
		}
	case "bin", "obj":
		if sib.dotnet {
			return ".NET", "Rebuilt by dotnet build", true
		}
	case ".next", ".nuxt", ".svelte-kit", ".parcel-cache", ".turbo", ".angular", ".expo", ".vite":
		if sib.has("package.json") {
			return "JS build cache", "Rebuilt by the dev server", true
		}
	case ".pytest_cache", ".mypy_cache", ".ruff_cache", ".tox":
		return "Python tool cache", "Recreated automatically", true
	case ".terraform":
		if sib.terraform {
			return "Terraform", "Restored by terraform init", true
		}
	}
	return "", "", false
}

func scanProjects(root string) string {
	var found []*Item
	home, _ := os.UserHomeDir()
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 30 {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		currentPath.Store(dir)
		filesCounter.Add(1)
		sib := readSiblings(entries)
		for _, e := range entries {
			if !e.IsDir() { // links and junctions are not IsDir, so never followed
				continue
			}
			name := strings.ToLower(e.Name())
			full := filepath.Join(dir, e.Name())
			if kind, note, ok := matchArtefact(name, full, sib); ok {
				found = append(found, &Item{
					Group: kind, Name: e.Name(), Path: full, Note: note,
					Project: dir, Mode: "whole", AgeDays: -1,
				})
				continue
			}
			if alwaysSkip[name] ||
				(rootSkip[name] && filepath.Dir(dir) == dir) ||
				(homeSkip[name] && strings.EqualFold(dir, home)) {
				continue
			}
			walk(full, depth+1)
		}
	}
	walk(root, 0)

	artefactNames := map[string]bool{}
	for _, it := range found {
		artefactNames[strings.ToLower(it.Name)] = true
	}
	now := time.Now()
	parallel(len(found), 4, func(i int) {
		it := found[i]
		s := sizeTree(it.Path, false)
		it.Size, it.Files = s.size, s.files
		// "Last touched" = newest file or folder directly in the project, ignoring build outputs.
		var newest time.Time
		if entries, err := os.ReadDir(it.Project); err == nil {
			for _, e := range entries {
				if artefactNames[strings.ToLower(e.Name())] || e.Name() == ".git" {
					continue
				}
				if info, err := e.Info(); err == nil && info.ModTime().After(newest) {
					newest = info.ModTime()
				}
			}
		}
		if !newest.IsZero() {
			it.AgeDays = int(now.Sub(newest).Hours() / 24)
		}
	})
	// Drop tiny hits (empty caches) to keep the list useful.
	kept := found[:0]
	for _, it := range found {
		if it.Size >= 1<<20 {
			kept = append(kept, it)
		}
	}
	sort.Slice(kept, func(a, b int) bool { return kept[a].Size > kept[b].Size })
	var total int64
	for i, it := range kept {
		it.ID = fmt.Sprintf("p%d", i)
		total += it.Size
	}
	mu.Lock()
	projectItems = kept
	projectRoot = root
	projectsScanned = true
	mu.Unlock()
	return fmt.Sprintf("Found %s of build output in %d folders", humanBytes(total), len(kept))
}

// ---------- Disk usage ----------

func scanDisk(p string, refresh bool) string {
	if refresh {
		forgetUnder(p)
	}
	entries, err := os.ReadDir(p)
	view := &DiskView{Path: p}
	if parent := filepath.Dir(p); parent != p {
		view.Parent = parent
	}
	if err != nil {
		view.Error = "Can't open this folder: " + err.Error()
		mu.Lock()
		diskView = view
		mu.Unlock()
		return view.Error
	}
	list := make([]*DiskEntry, len(entries))
	for i, e := range entries {
		de := &DiskEntry{Name: e.Name(), Path: filepath.Join(p, e.Name())}
		switch {
		case e.IsDir():
			de.IsDir = true
		case isLink(e.Type()):
			de.Link = true
		default:
			if info, err := e.Info(); err == nil {
				de.Size, de.Files = info.Size(), 1
			}
		}
		list[i] = de
	}
	parallel(len(list), 6, func(i int) {
		if list[i].IsDir {
			s := cachedSize(list[i].Path)
			list[i].Size, list[i].Files = s.size, s.files
		}
	})
	sort.Slice(list, func(a, b int) bool { return list[a].Size > list[b].Size })
	for _, de := range list {
		view.Total += de.Size
		view.Files += de.Files
	}
	const maxShown = 300
	if len(list) > maxShown {
		for _, de := range list[maxShown:] {
			view.Hidden++
			view.HiddenB += de.Size
		}
		list = list[:maxShown]
	}
	for i, de := range list {
		de.ID = fmt.Sprintf("d%d", i)
	}
	view.Entries = list
	dirCacheMu.Lock()
	dirCache[p] = stat{view.Total, view.Files}
	dirCacheMu.Unlock()
	mu.Lock()
	diskView = view
	mu.Unlock()
	return ""
}

// ---------- Cleaning ----------

func removeOne(p string) error {
	err := os.Remove(p)
	if err != nil && !os.IsNotExist(err) {
		os.Chmod(p, 0o666) // clear read-only (git objects, Go module cache)
		err = os.Remove(p)
	}
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// removeTree deletes p. A link or junction is removed as a link; its target is never touched.
func removeTree(p string) (freed int64, failed int) {
	fi, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0
		}
		return 0, 1
	}
	if !fi.IsDir() || isLink(fi.Mode()) {
		size := int64(0)
		if fi.Mode().IsRegular() {
			size = fi.Size()
		}
		tick(p)
		if removeOne(p) != nil {
			return 0, 1
		}
		return size, 0
	}
	entries, _ := os.ReadDir(p)
	for _, e := range entries {
		f, n := removeTree(filepath.Join(p, e.Name()))
		freed += f
		failed += n
	}
	if err := removeOne(p); err != nil && failed == 0 {
		failed = 1
	}
	return freed, failed
}

func emptyDir(p string) (freed int64, failed int) {
	entries, err := os.ReadDir(p)
	if err != nil {
		return 0, 1
	}
	for _, e := range entries {
		f, n := removeTree(filepath.Join(p, e.Name()))
		freed += f
		failed += n
	}
	return
}

// safeTarget is a last line of defence: never touch a drive root, the home folder or system folders.
func safeTarget(p string) bool {
	p = filepath.Clean(p)
	if !filepath.IsAbs(p) || filepath.Dir(p) == p {
		return false
	}
	vol := filepath.VolumeName(p)
	rest := strings.Trim(p[len(vol):], `\/`)
	if strings.Count(rest, string(os.PathSeparator)) < 1 {
		return false // e.g. C:\Users or /home
	}
	home, _ := os.UserHomeDir()
	for _, bad := range protectedDirs(home) {
		if bad != "" && strings.EqualFold(filepath.Clean(bad), p) {
			return false
		}
	}
	return true
}

func clean(ids []string) string {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	mu.Lock()
	var targets []*Item
	for _, it := range append(append([]*Item{}, cacheItems...), projectItems...) {
		if want[it.ID] {
			targets = append(targets, it)
		}
	}
	mu.Unlock()

	var freed int64
	var failed, done int
	for _, it := range targets {
		currentPath.Store(it.Path)
		if !safeTarget(it.Path) {
			failed++
			continue
		}
		var f int64
		var n int
		if it.Mode == "contents" {
			f, n = emptyDir(it.Path)
		} else {
			f, n = removeTree(it.Path)
		}
		freed += f
		failed += n
		done++
		forgetUnder(it.Path)
	}

	// Refresh what's left.
	mu.Lock()
	for _, it := range targets {
		if _, err := os.Lstat(it.Path); os.IsNotExist(err) {
			it.Size, it.Files = -1, 0
		} else {
			s := sizeTree(it.Path, false)
			it.Size, it.Files = s.size, s.files
		}
	}
	keep := projectItems[:0]
	for _, it := range projectItems {
		if it.Size != -1 {
			keep = append(keep, it)
		}
	}
	projectItems = keep
	for _, it := range cacheItems {
		if it.Size == -1 {
			it.Size = 0
		}
	}
	mu.Unlock()

	msg := fmt.Sprintf("Freed %s from %d locations", humanBytes(freed), done)
	if failed > 0 {
		msg += fmt.Sprintf(" · %d items skipped (in use, or need administrator rights)", failed)
	}
	return msg
}
