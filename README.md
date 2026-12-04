<div align="center">

[![CI](https://img.shields.io/github/actions/workflow/status/NickSpaghetti/open-crank-mcp/ci.yml?style=flat-square&label=CI)](https://github.com/NickSpaghetti/open-crank-mcp/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/NickSpaghetti/open-crank-mcp?style=flat-square&label=RELEASE)](https://github.com/NickSpaghetti/open-crank-mcp/releases)
[![License](https://img.shields.io/github/license/NickSpaghetti/open-crank-mcp?style=flat-square&label=LICENSE)](LICENSE)
[![Stars](https://img.shields.io/github/stars/NickSpaghetti/open-crank-mcp?style=flat-square&label=STARS)](https://github.com/NickSpaghetti/open-crank-mcp/stargazers)
[![Forks](https://img.shields.io/github/forks/NickSpaghetti/open-crank-mcp?style=flat-square&label=FORKS)](https://github.com/NickSpaghetti/open-crank-mcp/forks)
[![Issues](https://img.shields.io/github/issues/NickSpaghetti/open-crank-mcp?style=flat-square&label=ISSUES)](https://github.com/NickSpaghetti/open-crank-mcp/issues)

![](plugin/assets/icons/dim/open-crank-mcp-dim-128.png#gh-light-mode-only)
![](plugin/assets/icons/sunlight/open-crank-mcp-sunlight-128.png#gh-dark-mode-only)

# open-crank-mcp

An MCP server for the Playdate Simulator. Lets an AI agent see the screen,
press buttons, turn the crank, and read game state and logs, so it can
playtest and debug a game instead of only reading source code.

Works with Lua, C, or a mix of both.

</div>

## Guides

Start with [getting started](guides/getting-started.md). It runs install to
first playtest against a game that ships with this repo, and every step in it
has been executed.

**Running the server**

| Guide | What it covers |
|---|---|
| [as a plugin](guides/plugin.md) | Your editor installs the server: no clone, no `make`, no path to write down. Claude Code and Cursor install it as a plugin; OpenCode gets a generated config. Native mode only: Linux, macOS and Windows x64. |
| [container mode](guides/container-mode.md) | Docker, carrying its own SDK, headless. The default. |
| [native mode](guides/native-mode.md) | Your own SDK, a real Simulator window, no container and no bind mounts. |
| [connecting a client](guides/connecting.md) | Pointing Claude Code, OpenCode or Cursor at either mode. |
| [shared session](guides/shared-session.md) | One long-lived container an agent drives and you watch at the same time, over VNC, with audio. Optional. |

**Wiring up a game**

| Guide | What it covers |
|---|---|
| [setting up a game](guides/setting-up-a-game.md) | Zero-touch staged builds under `~/.cache/open-crank/<projectName>/<hash>` for Lua, C, and hybrid games, plus the fallback for non-standard C layouts. |
| [wiring it by hand](guides/harness-wiring.md) | What staged injection does under the hood, for when a C game leaves a `manual_steps` entry. |
| [exposing game state](guides/exposing-game-state.md) | `get_game_state` returns nothing until your game defines `_playdate_mcp_state()` in Lua or registers a C state function. |

**Using it**

| Guide | What it covers |
|---|---|
| [playtesting with an agent](guides/playtesting-with-an-agent.md) | The loop, the input model, and what to put in a prompt. |
| [reading the logs](guides/reading-the-logs.md) | Three channels carry output and only two are readable. Which one you want depends on whether your game is Lua or C. |
| [troubleshooting](guides/troubleshooting.md) | Symptoms first. Start here when a tool times out or does nothing. |

Why things work the way they do is in [`docs/`](docs/), starting with
[GOTCHAS.md](docs/GOTCHAS.md). The plan and checkpoints are in
[`docs/ROADMAP.md`](docs/ROADMAP.md).

## Two ways to run it

The server does the same job either way. What differs is where the Simulator
lives.

**Container mode** builds an image that carries its own SDK and runs the
Simulator headlessly inside it. Nothing is installed on your machine but Docker.
This is the default.

**Native mode** runs the server directly against a Playdate SDK you installed
yourself, with no container at all. The Simulator is an ordinary window on your
desktop, with your audio, and no bind mounts or root-owned build output.

Container mode if you want it reproducible or you are on a machine that cannot
run the Simulator. Native mode if you already have the SDK and want to watch a
game while an agent plays it. Both are supported; neither is a migration path to
the other.

## Status

Checkpoints 1-11 done. Both modes work: the harnesses, the Go server, all the MCP
tools, the container profiles, and native SDK detection with per-OS paths.

Native mode works on Linux and Windows. On macOS the server builds, finds the SDK
and starts the Simulator, but a fresh Simulator blocks games behind a first-run
dialog (see [GOTCHAS.md](docs/GOTCHAS.md)), so a full playtest there is not
claimed. Windows is experimental.

The project is at `0.1.3-rc`, held in `plugin/plugin.json`. Pushing a `v*` tag
publishes binaries for `linux/amd64`, `darwin/amd64`, `darwin/arm64` and
`windows/amd64`, so the
[releases page](https://github.com/NickSpaghetti/open-crank-mcp/releases) is the
ordinary route and building from source is a choice.

The editor plugin follows [Agent Plugins](https://agent-plugins.org) 1.0.0 and
carries five skills, so Claude Code and Cursor both install the server and the
guidance for driving it. See [installing as a plugin](guides/plugin.md). OpenCode
gets a generated config instead, because its v1 plugin API cannot register a
server.

See [`docs/ROADMAP.md`](docs/ROADMAP.md) for what is built and what is left.

## Requirements

**Container mode**

- Docker
- A Playdate account, to accept the [Playdate SDK license](https://play.date/dev/sdk-license/). The image fetches the SDK itself, see below.

**Native mode**

- The Playdate SDK, installed by you. No environment variable is required.
- A release binary, or Go to build one.
- A C toolchain and `cmake`, but only for building C games. A Lua-only game needs
  neither.
- On Linux, the shared libraries the Simulator needs.

What that means per OS is under [Native requirements](#native-requirements).

## Native requirements

What a stock machine already has, and what you install.

### macOS

| Need | On a stock Mac | For what |
|---|---|---|
| Playdate SDK | install it | everything |
| Go 1.26.5 or newer | install it | `make go-build`, if not using a release binary |
| `cmake` | install it | C games only |
| Xcode Command Line Tools | `xcode-select --install` | C games only |
| `jq` | already there, from macOS 15 | `make plugin-upstream-check` |
| `bash`, `sort`, `curl`, `git`, `make` | already there | the scripts and checks |

The SDK needs no environment variable. Detection checks three places in order:

1. `SDKRoot` in `~/.Playdate/config`, the file the SDK's own installer writes
2. `~/Developer/PlaydateSDK`, where that installer puts the SDK
3. `~/PlaydateSDK`

The config file comes first, ahead of both default paths, so an SDK moved after
installation is still found through the key its installer maintains.

Set `PLAYDATE_SDK_PATH` if yours is somewhere else. `make sdk-path` prints what
resolved and which source found it.

Nothing here uses Rosetta. Panic ships the macOS SDK as a universal binary.
`lipo -archs` on its `pdc` and its Simulator both report `x86_64 arm64`, so the
Simulator runs native on Apple Silicon. Only
[container mode](guides/container-mode.md) emulates, and that is the Linux SDK
inside the image, not this one.

No extra shared libraries. The Simulator is a self-contained `.app` bundle.

The system `bash` is 3.2 and Apple is not going to move it. Scripts in `scripts/`
have to stay 3.2 compatible. No `mapfile`, no associative arrays. Nothing to
install, just a constraint when editing them.

Docker is not needed for native mode. It is only for
[container mode](guides/container-mode.md).

### Linux

| Need | For what |
|---|---|
| Playdate SDK | everything |
| Go 1.26.5 or newer | `make go-build`, if not using a release binary |
| `cmake` and `build-essential` | C games only |
| The Simulator's shared libraries | the Simulator |

On Debian or Ubuntu the libraries are:

```
libwebkit2gtk-4.1-0 libjavascriptcoregtk-4.1-0 libgtk-3-0 libnotify4 libnss3
libxss1 libxtst6 at-spi2-core libsecret-1-0 libpulse0
```

On Arch it is one package, `webkit2gtk-4.1` from `extra`.

Detection checks `SDKRoot` in `~/.Playdate/config`, then `~/PlaydateSDK`, which
is where Panic's instructions extract the tarball.

### Windows

Experimental.

| Need | For what |
|---|---|
| Windows Playdate SDK | everything |
| Go 1.26.5 or newer | building from source, if not using a release binary |
| Visual Studio Build Tools, **Desktop development with C++** workload | C games only |
| CMake 3.19 or newer | C games only. Found on `PATH`, or the copy bundled with Visual Studio through `vswhere`. |

The Windows installer writes no `~/.Playdate/config`, so detection checks
`%USERPROFILE%\Documents\PlaydateSDK` (the installer's default), then
`%LOCALAPPDATA%\Programs\PlaydateSDK`, then `~\PlaydateSDK`. Windows on ARM64 is
not supported.

To run the Windows tests against your SDK:

```
powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\test-windows-native.ps1
```

## Building

**Container mode**

```
make build
```

The `Dockerfile` downloads the Playdate SDK from Panic's own download server
(`download.panic.com`) at build time, pinned to a version via the
`PLAYDATE_SDK_VERSION` build arg. This repo never bundles or redistributes
SDK files. Only the Dockerfile, which fetches them on your machine under
your own acceptance of Panic's SDK license.

**Don't publish a built image** to Docker Hub, GHCR, or anywhere else. That
would redistribute Panic's SDK to everyone who pulls it, which the
[Playdate SDK License](https://play.date/dev/sdk-license/) doesn't allow.
Build locally. Don't push the image anywhere.

**Native mode**

```
make go-build
```

Produces `./open-crank-mcp`. Skip this if you are using a release binary. This repo never touches the SDK in this mode: you
installed it, under your own acceptance of Panic's licence, and the server only
reads the path. The redistribution question is structurally absent rather than
mitigated.

Check what it found before wiring anything up:

```
make sdk-path
```

That prints the SDK, which of the three sources located it, and every candidate
it considered. It is the first thing to reach for if detection picks the wrong
SDK or none.

## Tools

Fifteen MCP tools backed by a persistent background daemon that owns `playdate.simulator` blocks. Every schema, exactly as a client receives it, is in [docs/mcp-schema.json](docs/mcp-schema.json).

Every block-scoped tool takes an optional `block_id`. Omit `block_id` when one block is running. Pass `block_id` when multiple blocks run side by side.

| Tool | What it does |
|---|---|
| `block_create` | Creates a `playdate.simulator` block. Pass `source_dir` to stage into `~/.cache/open-crank/<projectName>/<hash>`, inject `mcp_harness.lua` or `mcp_harness.c`, build, and launch without modifying your repo. Pass `pdx_path` to launch an existing `.pdx`. |
| `block_list` | Lists all active simulator blocks owned by the daemon. |
| `block_describe` | Returns a block's details and self-describing API (methods, inbound events, and outbound events). |
| `block_close` | Stops the Simulator and removes the block. |
| `block_event` | Sends an ordered inbound input event to a block. Accepts `type: "button"` (`action`: `press`, `hold`, or `release`), `type: "crank"` (`angle`, `delta`, `dock`, `duration_ms`), or `type: "input_reset"`. |
| `build_game` | Stages (unless already wired) and builds a Lua, C, or hybrid game into a `.pdx`. Rewrites compiler error paths back to `source_dir`. |
| `get_status` | Reports whether the Simulator is running, its bundle ID, and whether the in-game bridge answers. |
| `restart_simulator` | Stops and relaunches the block's Simulator with the same `.pdx`. |
| `get_screenshot` | Returns the current 400x240 screen as a PNG. |
| `get_game_state` | Calls the game's state function (`_playdate_mcp_state` in Lua, `mcp.registerState`, or `mcp_harness_register_state` in C) and returns JSON. |
| `list_entities` | Lists sprites in the display list with position, bounds, tag, z-index, and visibility. Complete for Lua; for C only sprites with a collision rect appear, so check `complete`. |
| `get_logs` | Returns the Simulator process stdout and stderr. |
| `get_game_logs` | Returns a Lua game's `print()` output and tracebacks written to disk per entry. Not applicable to pure C games. |
| `read_save_data` | Reads a JSON save file from the game's data directory. Omit `filename` to list available files. |
| `write_save_data` | Writes a JSON value to a save file in the game's data directory. |

The server also exposes two MCP resources (`playdate://blocks` and `playdate://help`) and bridges daemon outbound events (`started`, `stopped`, `exited`, `game_log`, `sim_output`, `harness_connected`, `harness_version_drift`) to MCP notifications.

The two log tools are not interchangeable. See [guides/reading-the-logs.md](guides/reading-the-logs.md).

### CLI subcommands

The same binary also talks to the daemon from the command line, auto-starting the daemon on demand.

| Command | Does |
|---|---|
| `open-crank-mcp api list` | Prints every server method, block method, inbound event, and outbound event from `help.all`. |
| `open-crank-mcp api describe <name>` | Prints the JSON Schema for one method or event. |
| `open-crank-mcp api call <method> [json]` | Invokes a method on the daemon and prints the JSON response. |
| `open-crank-mcp events [--json] [-b id]` | Streams live `seq`-ordered server and block events. |
| `open-crank-mcp cache list` | Lists staged build cache entries under `~/.cache/open-crank`. |
| `open-crank-mcp cache clean [--all]` | Prunes staged cache entries older than seven days (from `meta.json`), or all entries with `--all`. |

## Rough edges

Known limitations, one line each, with a link to the fix. Anything stated in full here
would be a second copy of what
[guides/troubleshooting.md](guides/troubleshooting.md) already says, and two copies of
one fact drift.

**Both modes**

- The background daemon supervises Simulator blocks across MCP disconnects, so reconnecting reattaches to the same block. Launching a second Simulator manually outside the daemon for the same bundle ID still collides on `command.json`. See [Two Simulators answer at once](guides/troubleshooting.md#two-simulators-answer-at-once).

**Container mode only**

- The game directory is fixed when the container starts, so switching games means
  `make down` and a new `GAME_DIR`. See
  [Three constraints that come with the container](guides/container-mode.md#three-constraints-that-come-with-the-container).
- Build output is written as root, because the container runs as root. Same section as
  above.
- The image is always `linux/amd64`, since Panic ships no ARM64 Linux SDK, so an Apple
  Silicon Mac or arm64 Linux host runs it under emulation and needs Rosetta or qemu
  binfmt enabled. Same section as above.
- Audio is silent until you raise the Playdate's volume slider in the VNC view. A fresh
  Simulator starts at zero, and the slider is the only volume control. See
  [Volume](guides/container-mode.md#volume).

**Native mode only**

- Running headless needs `SDL_AUDIODRIVER=dummy`, or the Simulator exits before doing
  anything. See
  [The Simulator exits immediately, headless](guides/troubleshooting.md#the-simulator-exits-immediately-headless).
- Building the same game in both modes hits a stale `CMakeCache.txt`, which `build_game`
  detects and clears itself. See
  [cmake fails on a stale CMakeCache.txt](guides/troubleshooting.md#cmake-fails-on-a-stale-cmakecachetxt).
- SDK detection is silent when it succeeds, so a wrong or missing SDK needs
  `make sdk-path` to diagnose. See
  [No SDK found, or the wrong one](guides/troubleshooting.md#no-sdk-found-or-the-wrong-one).

## Local development

Every command is a make target, and Docker and Go cover almost everything. The
split is not container versus host, though. `go-build`, `go-build-cross`,
`go-test`, `no-regex`, `test-shared-unit` and `mutation-test` all run on this
machine and need no container at all. The `-native` targets and `sdk-path` go
further and need a Playdate SDK installed here. Each row's "Needs" column below
says which is which.

### Containers

| Command | Does |
|---|---|
| `make build` | Builds the image. Fetches the Playdate SDK, pinned by `PLAYDATE_SDK_VERSION`. |
| `make up` | Headless container under Xvfb, idle. MCP clients don't need it: each starts its own with `docker compose run`. |
| `make up-visual` | Linux, native X11 window and host audio. |
| `make up-visual-wsl` | Windows 11 through WSL2, using WSLg's display and audio. |
| `make up-vnc` | Browser fallback, any OS. Occupies the terminal. |
| `make up-shared` | Persistent shared session, detached, for an agent and a human at once. Needs `GAME_DIR`. |
| `make down` | Stops every profile, including the shared one. |
| `make shell` | A bash prompt in the image. |

Note that only `up-vnc` and `up-shared` publish ports, and only on `127.0.0.1`
unless you set `BIND_ADDR`.

### Running a game in the shared container

`up-shared` gives you a container with a display in it. These put a game inside:

| Command | Does |
|---|---|
| `make shared-load` | Builds and launches the mounted game, once. Stops any Simulator already running first. |
| `make shared-watch` | Watches the game's `Source`, rebuilds on save, and reloads in place with the Simulator's own `Ctrl-R`. |

```
GAME_DIR=/absolute/path/to/your-game make up-shared
make shared-load
```

### Tests and checks

`make test` runs the five host-only checks first, so a broken parser or a Go typo
fails in seconds instead of after several container boots. The order is
`no-regex`, `check-doc-links`, `go-test`, `test-shared-unit`, `mutation-test`,
then everything that needs Docker. It skips `shared-check` and
`test-shared-types` only because `test-shared-browser` already runs both.
`go-build-cross`, `sdk-path`, the `-native` targets, `mutation-test-diff` and the
weekly upstream checks are not part of it.

| Command | Needs | Covers |
|---|---|---|
| `make go-build` / `go-test` | Go | The server, tools and harness IPC. `go-build` also emits `./open-crank-mcp`, which is what a native client runs. |
| `make go-build-cross` | Go | Builds and vets for linux, darwin and windows, so a platform-specific construct outside a build-tag file fails here rather than on someone else's machine. |
| `scripts/test-windows-native.ps1` | Windows, Go, Playdate SDK | Runs Windows Go tests and vet, then builds and drives C/Lua fixtures through MCP and the Windows Simulator. |
| `make no-regex` | git, grep | Fails if any Go file imports `regexp`. There is no allowlist. Patterns are replaced by `internal/scan`, which reads source a byte at a time and knows a comment from code; see the note above the target for why. Grep on the command line is fine. |
| `make test-shared-unit` | awk, bash | The volume-slider parser and the window geometry formula, against synthetic pixel columns. No container. |
| `make mutation-test` | Go | Mutates the code and checks the tests notice, so a line that runs without being asserted on doesn't pass for covered. Thresholds in `.gremlins.yaml`. |
| `make mutation-test-scan` / `mutation-test-rest` | Go | The same run split in two, which is what CI uses. `internal/scan` is byte-loop code where a flipped comparison hangs the loop instead of failing it, and gremlins sizes its per-mutant timeout from the scope's own baseline. Split out, a hang there costs 3s instead of 60s. `make mutation-test` locally still does the whole module. |
| `make mutation-test-diff` | Go, git | Mutates only the lines that changed against `MUTATION_DIFF_REF`. Seconds instead of minutes, which is what the pre-commit hook runs. Not a substitute for the full run: a change can weaken a test for code it does not touch. |
| `make hooks` | git | Points `core.hooksPath` at `.githooks`, enabling the pre-commit hook. Bypass one commit with `--no-verify`. |
| `make check-doc-links` | bash, grep | Every relative Markdown link and heading anchor in the docs resolves. No network: external URLs are not fetched, so a dead third-party link never blocks a commit. The pre-commit hook runs it on every commit, including Markdown-only ones. |
| `make plugin-check` | Go | The plugin manifests: versions agree, and they satisfy the vendored Agent Plugins 1.0.0 schemas plus the rules a schema cannot express. Offline. `go test ./...` already runs it. |
| `make plugin-upstream-check` | curl, jq | Notices the vendored schemas being edited or a newer spec version being published. Runs weekly, not per-PR. |
| `make sdk-pin-check` | curl | Notices `PLAYDATE_SDK_VERSION` falling behind what Panic ships. Runs weekly, not per-PR. |
| `make playwright-version-check` | make, sed | `PLAYWRIGHT_IMAGE` and the `@playwright/test` version in `tests/browser` agree. |
| `make mcp-schema` | Go | Regenerates `docs/mcp-schema.json` from the running server. Run it after changing a tool's name, description or input/output types, and commit the result. The diff is how a change to what every client is served gets reviewed. |
| `make mcp-schema-check` | Go | Fails if that file no longer matches what the server serves, and if any schema is one a client would reject (a bare `true`, a nullable input union, a closed set with no `enum`). `go test ./...` already runs it. |
| `make mcp-auto-test` | Docker | Specmatic's MCP auto-test against the real tool surface over HTTP: it generates inputs from each tool's own declared schema, mutates them, and checks the server rejects what it should. No spec file, so nothing to keep in sync. See the script for what it covers and what it cannot. |
| `make test-c-harness` | Docker | The C harness, compiled and exercised against the SDK. |
| `make smoke-check` | Docker | The SDK is where the image expects it and the Simulator starts. |
| `make sdk-contract-check` | Docker | The MCP tools driving a real Simulator, so an SDK release that changes behaviour shows up here. |
| `make shared-check` | Docker | The VNC workspace: pages served, window manager config, where the slider was found, and that clicking it works. |
| `make test-shared-types` | Docker | Typechecks the browser tests with `tsgo`, the Go port of `tsc`. |
| `make test-shared-browser` | Docker | Browser behaviour of the VNC pages, via Playwright in its own container. Runs the typecheck and `shared-check` first. |
| `make sdk-path` | A host SDK | Prints the resolved SDK, which source found it, and every candidate considered. The first thing to run when detection surprises you. |
| `make smoke-check-native` | A host SDK | Same subject as `smoke-check`, no container: libraries resolve, `pdc` runs, the Simulator starts. |
| `make sdk-contract-check-native` | A host SDK | Same subject as `sdk-contract-check`, no container. Sets `OPEN_CRANK_SDK_CONTRACT`, which is what those tests skip without. |

### Flags

`-doctor` is the flag to reach for when something is wrong.

| Flag | Default | What it does |
|---|---|---|
| `-daemon` | off | Runs as the persistent block daemon listening on the local IPC socket. Auto-started by MCP and CLI clients when none is running. |
| `-daemon-idle <dur>` | `0` | With `-daemon`, exits after this duration with zero clients and zero blocks. Auto-started daemons use `10s`. |
| `-event-mode <mode>` | `ack` | With `-daemon`, sets inbound `block.event` delivery to `ack` (wait for harness response) or `queued` (FIFO queue with drain before reads). |
| `-cache-clean` | off | Prunes staged build cache entries older than seven days (from `meta.json`) and exits. |
| `-cache-clean-all` | off | Removes all staged build cache entries and exits. |
| `-doctor` | off | Checks the environment and prints a report, then exits: the resolved SDK and every candidate considered, whether the Simulator's shared libraries resolve, what `pdc --version` says, where a game's data directory would be looked for, and on macOS whether the Simulator appears never to have run. Exits 0 even when it finds problems; severity is in the text. |
| `-doctor-launch` | off | With `-doctor`, also starts the Simulator and checks whether it stays up. Off by default because it opens a window on your desktop. |
| `-print-config <client>` | off | Prints the MCP config block for `opencode`, `claude`, or `cursor` and exits. |
| `-version` | off | Prints the version and exits. |
| `-http <addr>` | unset (stdio) | Serves MCP over Streamable HTTP on a loopback address instead of stdio, for contract-testing tools. Loopback addresses only. |

### Environment variables

Native mode first, since none of it is required:

| Variable | Default | Applies to |
|---|---|---|
| `PLAYDATE_SDK_PATH` | detected | Both modes. Overrides SDK detection. |
| `OPEN_CRANK_SOCKET` | platform default | Both modes. Overrides the daemon Unix socket path. |
| `OPEN_CRANK_CACHE_DIR` | `~/.cache/open-crank` | Both modes. Overrides the staged build cache root. |
| `OPEN_CRANK_SIMULATOR_BIN` | detected | Native. Overrides the Simulator executable outright. |
| `OPEN_CRANK_DATA_ROOT` | detected | Native. Overrides the parent of the per-game data directory. |
| `OPEN_CRANK_SDK_CONTRACT` | unset | Opts the SDK contract tests in. |

Container mode:

| Variable | Default | Applies to |
|---|---|---|
| `PLAYDATE_SDK_VERSION` | `3.1.2` | `build`, and every target that builds |
| `GAME_DIR` | required | `up-shared`. Must be absolute. |
| `SIM_ZOOM` | `1` | `up-vnc`, `up-shared`. Simulator zoom level. |
| `VNC_GEOMETRY` | `1280x800` | `up-vnc`, `up-shared`. Workspace size. |
| `BIND_ADDR` | `127.0.0.1` | Host address for the published ports |
| `VNC_PORT` | `6080` | `up-vnc`, `up-shared`. |
| `AUDIO_PORT` | `8000` | `up-vnc`, `up-shared`. The MP3 stream. |
| `SHARED_DATA_DIR` | `./.shared-data` | `up-shared`. Where the Simulator's sandboxed Data directory is mounted, so `game_logs.jsonl` is readable from the host. |
| `SOURCE_DIR` / `PDX_PATH` | `/your-game/Source`, `/your-game/your-game.pdx` | `shared-watch`, if your project isn't laid out that way |
| `PLAYWRIGHT_IMAGE` | pinned to `@playwright/test` | `test-shared-types`, `test-shared-browser` |
| `SHARED_URL` | `http://localhost:6080` | The browser tests, when the container isn't on localhost |

## Tests

`make test` runs everything. The table above says what each command covers.
[`docs/TESTING.md`](docs/TESTING.md) says why each one exists.


## License

This project's own code is MIT (see `LICENSE`). The Playdate SDK is
licensed separately by Panic, Inc., see the
[Playdate SDK License](https://play.date/dev/sdk-license/). Not affiliated
with or endorsed by Panic.
