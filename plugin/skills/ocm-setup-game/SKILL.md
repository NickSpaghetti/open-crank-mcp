---
name: ocm-setup-game
description: Build and launch a Playdate game as a Simulator block with zero-touch staged injection, stopping at the first step that fails. Run it when the user asks to set up or launch a game.
---

# Set up a game

Take the game directory the user named. If they did not name one, ask for the path first.

Run these steps in order and stop at the first failure.

1. Call `block_create` with `source_dir` set to that directory. The server copies the project into `~/.cache/open-crank/<projectName>/<hash>/src`, injects `mcp_harness.lua` or `mcp_harness.c` into the staged copy, builds the `.pdx`, and launches PlaydateSimulator. The user's source tree is never modified.

   Read `manual_steps` in the response before continuing. For non-standard C games, some wiring steps cannot run automatically, such as locating the `PlaydateAPI` pointer inside a custom update callback. If `manual_steps` is non-empty, report every remaining item and stop. A half-wired C build launches and ignores input.

   Report any compiler warnings or errors from `build_output` alongside the pass or fail result.

2. Call `get_status` with the returned `block_id` (or omit `block_id` if only one block is running). Require both `running: true` and `harness_reachable: true`.

If `harness_reachable` is false, the game is running without an active in-game bridge and later calls will time out after five seconds. This usually means `manual_steps` were left undone, or the game's update loop never runs. Do not proceed to playtesting until `harness_reachable` is true.

If `get_status` reports a `harness_warning`, the game has a manually copied `mcp_harness.lua` or `mcp_harness.c` inside its own source tree that does not match this server. Tell the user and offer to remove the old copy so staged injection takes over, or refresh it via `open-crank-mcp api call project.setup`.

Report what happened at each step, including compile warnings and the `block_id`.
