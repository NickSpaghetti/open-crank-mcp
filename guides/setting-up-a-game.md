# Setting up a game

Most games need no manual setup step.

When you call `block_create` or `build_game` with `source_dir`, the server stages your project into `~/.cache/open-crank/<projectName>/<hash>/src`, injects `mcp_harness.lua` or `mcp_harness.c` into the staged copy, compiles the `.pdx` in `~/.cache/open-crank/<projectName>/<hash>/build`, and rewrites compiler error paths back to your real `source_dir`.

## How staged builds work

- Your repository stays clean. No harness files, `CMakeLists.txt` edits, or C input rewrites touch `source_dir`.
- The `<hash>` comes from the canonical `source_dir` path. Repeated C builds reuse the warm CMake build directory in `<hash>/build`, and untouched files keep their timestamps.
- The server skips `.git`, `build`, `.open-crank`, `node_modules`, and `*.pdx` during sync, and removes staged files you deleted from `source_dir`.
- Each cache entry records `last_used` in `meta.json`. Prune entries older than seven days with `./open-crank-mcp cache clean`, or remove all entries with `./open-crank-mcp cache clean --all`.

## Language behavior

| Project type | Staged injection behavior |
|---|---|
| Lua | Copies `mcp_harness.lua` and appends `import "mcp_harness"` in staged `Source/main.lua`. Works with no manual steps. |
| Hybrid (C and Lua) | Uses the Lua bridge because the Lua VM drives the update loop. Works with no manual steps. |
| Standard C | Copies `mcp_harness.h` and `mcp_harness.c`, patches staged `CMakeLists.txt`, patches `eventHandler` and the update callback, and rewrites SDK input calls in staged `.c` files. |
| Non-standard C | If the scanner cannot locate `eventHandler` or a `PlaydateAPI*` pointer in the update callback, `block_create` and `build_game` report `manual_steps`. |

## Explicit wiring fallback for non-standard C

If your project already contains `Source/mcp_harness.lua`, `src/mcp_harness.c`, or a `CMakeLists.txt` reference to `mcp_harness.c`, staged injection skips patching and builds `source_dir` directly.

To wire a non-standard C project in place via the CLI:

```
open-crank-mcp api call project.setup '{"source_dir":"/path/to/game"}'
```

To reverse in-place wiring:

```
open-crank-mcp api call project.teardown '{"source_dir":"/path/to/game"}'
```

`project.teardown` leaves a project untouched if it finds hand-edited harness references or rewritten C input calls. See [harness-wiring.md](harness-wiring.md#why-teardown-refuses-to-do-a-partial-job).
