# Exposing game state

How to make `get_game_state` return structured game data.

`get_game_state` returns whatever your game reports. Without a state function it returns nothing, and the agent works from screenshots alone.

A screenshot shows a sprite moved. State tells the agent that the score went up, the level changed, and three lives remain.

## Lua (zero-import convention)

Define a global `_playdate_mcp_state()` function that returns a Lua table or a JSON string. No `import "mcp_harness"` is needed, so staged builds pick it up automatically and your production build ignores it.

```lua
function _playdate_mcp_state()
    return {
        score = game.score,
        lives = game.lives,
        level = game.level,
        paused = game.paused,
    }
end
```

If you have explicitly wired `mcp_harness.lua` into your project, `mcp.registerState(fn)` also works and takes precedence over `_playdate_mcp_state`. Both forms accept either a Lua table or a JSON string from `json.encode(...)`.

A complete example lives at [`lua/test-fixture/Source/main.lua`](../lua/test-fixture/Source/main.lua).

## C

Register a function returning a `const char *` when wiring `mcp_harness.h` into a C project.

```c
static char state_buf[512];

static const char *report_state(void)
{
    snprintf(state_buf, sizeof(state_buf),
             "{\"score\":%d,\"lives\":%d,\"level\":%d}",
             g_score, g_lives, g_level);
    return state_buf;
}

// in eventHandler, on kEventInit:
mcp_harness_register_state(report_state);
```

There is no JSON builder in the C API, so format the string directly. Use `mcp_json_escape_string` from [`c-harness/mcp_harness.h`](../c-harness/mcp_harness.h) for strings that may contain quotes or backslashes.

A complete example lives at [`c-harness/test/fixture-game/src/main.c`](../c-harness/test/fixture-game/src/main.c).

## Common failure modes

**Lua function throws or returns a non-table, non-JSON value.** If `_playdate_mcp_state` or `mcp.registerState` throws or returns an invalid JSON string, `get_game_state` succeeds and returns empty state. Check `get_game_logs` if state unexpectedly comes back empty.

**C returns invalid JSON or exceeds 4095 bytes.** The C bridge copies the returned string into a 4096-byte buffer and embeds it verbatim. Longer strings truncate mid-JSON, which breaks response parsing and causes a 5-second timeout. Keep state payloads compact.

## What to include

Small, stable fields work best because an agent reads state on every loop iteration.

Good fields:

- score, lives, level, ammo, currency
- game phase (`menu`, `playing`, `paused`, `game_over`)
- whether the player can currently act
- counters that increment when an input lands, such as shots fired

Skip per-frame tick counters or noisy fields already visible in screenshots.

## list_entities covers sprites

`list_entities` needs no registration. It returns sprites in the display list with position, bounds, tag, z-index, and visibility.

`list_entities` tells the agent where sprites are. `get_game_state` tells the agent what game rules apply.

The response includes a `complete` boolean.

| Game | Backed by | `complete` |
|---|---|---|
| Lua | `getAllSprites()` | `true` |
| C | `querySpritesInRect` over the screen | `false` |

The Playdate C API has no call to list every sprite. The C bridge queries a screen-sized collision rect, which omits decorative sprites without a collide rect. Check `complete` before assuming the list includes every sprite.

## Checking your work

Start a block with `block_create` and call `get_game_state`.

If it comes back empty or fails, check these items in order.

1. Does `get_status` report `running: true` and `harness_reachable: true`?
2. Is `_playdate_mcp_state` defined as a global function in Lua, or `mcp_harness_register_state` called on `kEventInit` in C?
3. In Lua, does the function return a table or valid `json.encode(...)` string without throwing?
4. In C, is the returned string valid JSON under 4096 bytes?

See [troubleshooting.md](troubleshooting.md) for more diagnostics.
