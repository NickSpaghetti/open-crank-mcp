# Troubleshooting

Symptoms first, in the order they tend to bite. Each entry says what you see,
what causes it, and what to do. The background is in
[`docs/GOTCHAS.md`](../docs/GOTCHAS.md).

## Every tool times out after five seconds

`get_status` reports `harness_reachable: false`. Screenshots, state and input all
hang and then fail.

The harness is not answering. In order of likelihood:

1. **The game was launched from a pre-built `.pdx` with no bridge.** Pass `source_dir` to `block_create` so the server stages and injects `mcp_harness.lua` or `mcp_harness.c` automatically.
2. **The game crashed on startup.** Check `get_game_logs` for a traceback. A game
   that dies before its first frame never starts polling.
3. **A C project reported `manual_steps`.** Read `manual_steps` in the `block_create` or `build_game` response and wire the remaining hook.
4. **Two Simulators are running.** See below.

## get_game_state returns nothing

The tool succeeds and the state is empty.

Your game has no state function (`_playdate_mcp_state` in Lua, `mcp.registerState`, or `mcp_harness_register_state` in C), or the function threw an error. There is no default state. See
[exposing-game-state.md](exposing-game-state.md).

## block_event does nothing in a C game

The tool reports success and the game does not react.

C games read input through wrapper functions. `pd->system` is write-protected in
the real Simulator, so an override only takes effect if the code calls
`mcp_get_button_state` and friends instead of `pd->system->getButtonState`.

Staged builds rewrite those calls automatically inside `~/.cache/open-crank/<projectName>/<hash>/src`. When the scanner cannot rewrite a call, `block_create` and `build_game` report it in `manual_steps` with the file, line, and wrapper to use.

Two shapes it declines to rewrite: a receiver it cannot reach, like
`api()->pd->system->getButtonState(...)`, and spacing it does not accept, like
`pd -> system -> getCrankAngle()`.

## get_game_logs is empty, or complains about game_logs.json

The game has a stale manual copy of `mcp_harness.lua` inside its source tree that writes `game_logs.json` instead of `game_logs.jsonl`.

Delete the manual copy so staged builds inject the current version, or refresh it via `open-crank-mcp api call project.setup`.

## get_status reports a harness_warning

The game has a manual copy of `mcp_harness.lua` or `mcp_harness.c` inside its source tree that differs from this server's embedded copy.

Delete the manual copy so staged builds inject the current version, or refresh it via `open-crank-mcp api call project.setup`.

## Two Simulators answer at once

Responses look inconsistent. State does not match the screenshot.

The background daemon owns blocks across MCP disconnects, so reconnecting reattaches to the same running Simulator. Two Simulators can still collide if you launched one manually outside the daemon, or started two daemons on different sockets against the same bundle ID.

```
pkill -9 -f 'bin/PlaydateSimulato[r]'                                        # native, Linux and macOS
taskkill /F /IM PlaydateSimulator.exe                                        # native, Windows
docker compose exec simulator-shared pkill -9 -f 'bin/PlaydateSimulato[r]'   # shared container
```

The bracket is not a typo. `pkill -f` matches every process's whole command
line, including the shell running the `pkill`. Without it you kill your own
shell instead, silently, and you conclude the Simulator was never running.

`-9` is required. The Simulator ignores `SIGTERM`, which is why
`block_close` uses `SIGKILL` too. Natively, this also kills a Simulator you
started by hand.

## The Simulator will not start at all

Not "starts and quits". On Linux it never starts, usually with exit status 127
before any of Panic's own code runs. That is a missing shared library.

```
open-crank-mcp -doctor
```

The `shared libraries` line names what is unresolved. On Arch the whole list is
one package, `webkit2gtk-4.1`. The Debian and Ubuntu list is under
[Linux](../README.md#linux) in the README.

On macOS the check can only confirm the binary exists. The dynamic loader there
resolves lazily and reports at launch, so use `-doctor -doctor-launch` to actually
start it and read what it says.

## The Simulator exits immediately, headless

It reports `dsp: No such audio device` and stops before doing anything.

The Simulator treats SDL initialisation as fatal and will not start without an
audio driver. A CI runner or a server over SSH has none.

```
SDL_AUDIODRIVER=dummy
```

The container image already sets this. A desktop with real audio needs none of
it.

## cmake fails on a stale CMakeCache.txt

You built the same game in both container and native mode. cmake records
absolute paths, and the container sees your game at `/your-game` while a native
run sees its real path.

`build_game` detects this failure, clears the cache, says so in its output, and
reconfigures. The message is expected.

## No SDK found, or the wrong one

```
make sdk-path          # from a checkout
open-crank-mcp -doctor # from the binary alone
```

Either prints the SDK it resolved, which of the three sources found it, and every
candidate it considered. Detection is silent when it succeeds, so this is the
first thing to reach for. `-doctor` is the one to use if you installed this as an
editor plugin, since there is no Makefile there. It adds the shared-library and
`pdc` checks, and exits 0 either way, so read the text rather than the status.

Resolution order is `PLAYDATE_SDK_PATH`, then `SDKRoot` in `~/.Playdate/config`,
then the per-OS default location.

## macOS: the game loads and never runs

A first-run dialog is open behind the Simulator window, and the game is waiting
on a click that never comes. `Loading: <game>.pdx/` appears on stdout, so the
launch looks fine.

`open-crank-mcp -doctor` warns about this before you hit it, on any Mac where the
Simulator appears never to have run, meaning
`~/Library/Preferences/date.play.simulator.plist` does not exist. A deleted plist
reads the same way.

Dismiss it once by hand. The documented setting does not suppress it, and the
symptoms differ between C and Lua games, which makes it easy to misdiagnose.
See the macOS entry in [`docs/GOTCHAS.md`](../docs/GOTCHAS.md).

## Still stuck

`get_status` first. It reports whether the Simulator is running, its bundle ID,
and whether the harness answers, which separates "nothing is running" from
"running but not wired".

Then `get_logs` for the Simulator's own output, and `get_game_logs` for your
game's. [reading-the-logs.md](reading-the-logs.md) explains which carries what.
