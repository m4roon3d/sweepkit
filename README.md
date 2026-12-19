<img src="assets/logo-256.png" width="96" alt="Sweepkit logo">

# Sweepkit

A small, safe declutter tool for Windows 10/11. It's a single `.exe` with nothing to install, and it opens its interface in your browser.

[![Build Windows exe](https://github.com/m4roon3d/sweepkit/actions/workflows/build.yml/badge.svg)](https://github.com/m4roon3d/sweepkit/actions/workflows/build.yml)

## What it does

| Tab | What it covers |
|---|---|
| **Caches** | Measures and empties caches that rebuild themselves: Windows temp files, Windows Update downloads, crash dumps and error reports; npm, Yarn, pnpm, pip, uv, Poetry, NuGet, Maven, Cargo, Go and Dart/Flutter pub caches; Gradle caches and wrapper downloads; VS Code caches; Chrome, Edge and Brave caches. |
| **Project build junk** | Finds build outputs in your code folders: `node_modules`, Python venvs, Gradle/Android and Flutter `build`, `.dart_tool`, Rust/Maven `target`, .NET `bin`/`obj`, `.next`, `.turbo`, `.terraform` and more. Shows when each project was last touched, so stale projects can go first. |
| **Disk usage** | Shows what's taking up space on any drive or folder, and lets you click down into folders. This tab never deletes anything. |

## Run it

1. Download the latest zip from [Releases](https://github.com/m4roon3d/sweepkit/releases) (or the build artifact of the latest Actions run), unzip it, and run `Sweepkit.exe`.
2. If Windows says *"Windows protected your PC"*, click **More info**, then **Run anyway**. The exe isn't code-signed yet.
3. Keep the console window open while you use Sweepkit. Closing it quits the app.
4. To clean the items marked **admin**, right-click the exe and choose **Run as administrator**.

## Safety

- Nothing is deleted until you select items and confirm.
- Deletion is permanent (it skips the Recycle Bin), so it's limited to caches and build outputs that can be regenerated.
- A build folder is only matched when the project file that creates it is next to it (for example, `node_modules` only next to `package.json`, and `target` only next to `Cargo.toml`).
- Links and junctions are never followed or counted. CI checks that deleting a `node_modules` containing a junction leaves the junction's target untouched.
- Drive roots, your user folder and system folders are always refused.
- Files in use are skipped and counted in the summary.
- The server listens only on `127.0.0.1`, and every API call needs a random per-run token, so other websites can't use it.

## Build

Requires Go 1.24+.

```sh
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o Sweepkit.exe .
```

For local testing it also runs on Linux and macOS, with a reduced cache list (`go run .`).

## Releases

Every push to `main` runs a build and a smoke test on `windows-latest`, and uploads the zip as an artifact. Pushing a tag such as `v0.1.1` also publishes a GitHub Release with x64 and ARM64 zips.

## Roadmap

- Startup impact manager: measures startup apps, services and scheduled tasks
- "Why is my PC slow right now?" snapshot
- Performance history dashboard
- Duplicate photo finder
