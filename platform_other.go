//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func diskFree(path string) (free, total uint64, ok bool) {
	var s syscall.Statfs_t
	if syscall.Statfs(path, &s) != nil {
		return
	}
	return s.Bavail * uint64(s.Bsize), s.Blocks * uint64(s.Bsize), true
}

func listRoots() []string { return []string{"/"} }

func openBrowser(url string) { exec.Command("xdg-open", url).Start() }

func reveal(p string) { exec.Command("xdg-open", filepath.Dir(p)).Start() }

func defaultProjectRoot() string { h, _ := os.UserHomeDir(); return h }
func defaultDiskPath() string    { h, _ := os.UserHomeDir(); return h }

func protectedDirs(home string) []string {
	return []string{home, "/usr", "/etc", "/var", "/bin", "/lib", filepath.Join(home, "Documents")}
}

func cacheLocations() []cacheDef {
	home, _ := os.UserHomeDir()
	j := filepath.Join
	return []cacheDef{
		{"Package managers", "npm cache", j(home, ".npm", "_cacache"), "", false},
		{"Package managers", "pip cache", j(home, ".cache", "pip"), "", false},
		{"Build tools", "Gradle caches", j(home, ".gradle", "caches"), "", false},
		{"Build tools", "Go build cache", j(home, ".cache", "go-build"), "", false},
		{"Package managers", "Maven repository", j(home, ".m2", "repository"), "", false},
		{"Package managers", "Cargo registry", j(home, ".cargo", "registry"), "", false},
	}
}
