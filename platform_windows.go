//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	kernel32     = syscall.NewLazyDLL("kernel32.dll")
	procDiskFree = kernel32.NewProc("GetDiskFreeSpaceExW")
	procSetTitle = kernel32.NewProc("SetConsoleTitleW")
)

func init() {
	if t, err := syscall.UTF16PtrFromString("Sweepkit"); err == nil {
		procSetTitle.Call(uintptr(unsafe.Pointer(t)))
	}
}

func diskFree(path string) (free, total uint64, ok bool) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return
	}
	var avail, tot, totFree uint64
	r, _, _ := procDiskFree.Call(uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&avail)), uintptr(unsafe.Pointer(&tot)), uintptr(unsafe.Pointer(&totFree)))
	return avail, tot, r != 0
}

func listRoots() []string {
	var out []string
	for c := 'C'; c <= 'Z'; c++ {
		r := string(c) + `:\`
		if _, err := os.Stat(r); err == nil {
			out = append(out, r)
		}
	}
	return out
}

func openBrowser(url string) { exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start() }

func reveal(p string) {
	cmd := exec.Command("explorer")
	// explorer needs this exact quoting, which exec's argument escaping would break.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer /select,"` + p + `"`}
	cmd.Start()
}

func defaultProjectRoot() string { h, _ := os.UserHomeDir(); return h }
func defaultDiskPath() string {
	if d := os.Getenv("SystemDrive"); d != "" {
		return d + `\`
	}
	return `C:\`
}

func protectedDirs(home string) []string {
	win := os.Getenv("SystemRoot")
	local := os.Getenv("LOCALAPPDATA")
	roam := os.Getenv("APPDATA")
	return []string{home, win, filepath.Join(win, "System32"), local, roam,
		os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramData"),
		filepath.Join(home, "Documents"), filepath.Join(home, "Desktop"), filepath.Join(home, "Downloads"),
		filepath.Join(home, "Pictures"), filepath.Join(home, "OneDrive")}
}

func cacheLocations() []cacheDef {
	home, _ := os.UserHomeDir()
	local := os.Getenv("LOCALAPPDATA")
	roam := os.Getenv("APPDATA")
	win := os.Getenv("SystemRoot")
	if win == "" {
		win = `C:\Windows`
	}
	j := filepath.Join
	const redl = "Downloaded again when next needed"
	defs := []cacheDef{
		{"Windows", "Your temp files", os.Getenv("TEMP"), "Files in use are skipped", false},
		{"Windows", "System temp files", j(win, "Temp"), "Needs administrator", true},
		{"Windows", "Windows Update downloads", j(win, "SoftwareDistribution", "Download"), "Installed updates aren't affected · needs administrator", true},
		{"Windows", "Crash dumps", j(local, "CrashDumps"), "Only needed for debugging crashes", false},
		{"Windows", "Error reports", j(local, "Microsoft", "Windows", "WER"), "Old Windows error reports", false},
		{"Windows", "Error reports (system)", j(os.Getenv("ProgramData"), "Microsoft", "Windows", "WER"), "Needs administrator", true},

		{"Package managers", "npm cache", j(local, "npm-cache"), redl, false},
		{"Package managers", "Yarn cache", j(local, "Yarn", "Cache"), redl, false},
		{"Package managers", "pnpm store", j(local, "pnpm", "store"), "Existing node_modules keep working", false},
		{"Package managers", "pip cache", j(local, "pip", "Cache"), redl, false},
		{"Package managers", "uv cache", j(local, "uv", "cache"), redl, false},
		{"Package managers", "Poetry cache", j(local, "pypoetry", "Cache"), redl, false},
		{"Package managers", "NuGet packages", j(home, ".nuget", "packages"), redl, false},
		{"Package managers", "NuGet HTTP cache", j(local, "NuGet", "v3-cache"), redl, false},
		{"Package managers", "Maven repository", j(home, ".m2", "repository"), redl, false},
		{"Package managers", "Cargo registry", j(home, ".cargo", "registry"), redl, false},
		{"Package managers", "Go module cache", j(home, "go", "pkg", "mod"), redl, false},
		{"Package managers", "Dart / Flutter pub cache", j(local, "Pub", "Cache"), "Run flutter pub get afterwards", false},

		{"Build tools", "Gradle caches", j(home, ".gradle", "caches"), "Stop Gradle daemons first · " + redl, false},
		{"Build tools", "Gradle wrapper downloads", j(home, ".gradle", "wrapper", "dists"), redl, false},
		{"Build tools", "Android build cache", j(home, ".android", "cache"), "Rebuilt automatically", false},
		{"Build tools", "Go build cache", j(local, "go-build"), "Rebuilt automatically", false},

		{"Editors", "VS Code cache", j(roam, "Code", "Cache"), "Close VS Code first", false},
		{"Editors", "VS Code cached data", j(roam, "Code", "CachedData"), "Close VS Code first", false},
		{"Editors", "VS Code extension downloads", j(roam, "Code", "CachedExtensionVSIXs"), "Installed extensions aren't affected", false},
		{"Editors", "VS Code logs", j(roam, "Code", "logs"), "", false},
	}
	browsers := []struct{ name, dir string }{
		{"Chrome", j(local, "Google", "Chrome", "User Data")},
		{"Edge", j(local, "Microsoft", "Edge", "User Data")},
		{"Brave", j(local, "BraveSoftware", "Brave-Browser", "User Data")},
	}
	for _, b := range browsers {
		profiles, _ := filepath.Glob(j(b.dir, "*", "Cache"))
		for _, c := range profiles {
			prof := filepath.Base(filepath.Dir(c))
			name := b.name + " cache"
			if prof != "Default" {
				name += " (" + prof + ")"
			}
			defs = append(defs, cacheDef{"Browsers", name, c, "Close " + b.name + " first · logins and history aren't touched", false})
		}
	}
	return defs
}
