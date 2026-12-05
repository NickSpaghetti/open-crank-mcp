# Getting started

Install and run your first playtest using a game that ships with this repo.

This guide uses native mode, which needs a local Playdate SDK install. Native mode opens a real Simulator window you can watch. See [container-mode.md](container-mode.md) if you want Docker instead.

## 1. Build the server

```
make go-build
```

That builds `./open-crank-mcp` in the repo root. Your MCP client runs that binary. A binary from the [releases page](https://github.com/NickSpaghetti/open-crank-mcp/releases) works the same way.

## 2. Check the SDK is found

```
make sdk-path
```

This prints the resolved SDK path and which source found it. If it prints nothing, install the Playdate SDK or set `PLAYDATE_SDK_PATH`. Detection prints nothing on success, so check once up front.

## 3. Make a copy of the example game

The repo ships a small Lua fixture with no in-game bridge files. Copy its `Source` directory somewhere writable.

```
mkdir -p /tmp/first-playtest
cp -r lua/test-fixture/Source /tmp/first-playtest/
```

## 4. Connect a client

Point your client at the binary from step 1. For Claude Code, add `.mcp.json`:

```json
{
  "mcpServers": {
    "open-crank-mcp": {
      "command": "/absolute/path/to/open-crank-mcp/open-crank-mcp"
    }
  }
}
```

Native mode takes no arguments. See [connecting.md](connecting.md) for Cursor and OpenCode.

Restart the client so it loads the server. On first use, `open-crank-mcp` connects to its background daemon and starts one if none is listening.

## 5. Build and launch a block

```
block_create  source_dir=/tmp/first-playtest
```

`block_create` copies the project into `~/.cache/open-crank/first-playtest/<hash>/src`, injects `mcp_harness.lua` into the staged copy, builds the `.pdx`, and opens PlaydateSimulator. Your `/tmp/first-playtest` directory stays untouched.

The response returns a `block_id`, `bundle_id`, and `data_dir`. Check that the in-game bridge answers before going further.

```
get_status
```

Expect `running: true` and `harness_reachable: true`. If `harness_reachable` is false, see [troubleshooting.md](troubleshooting.md).

## 6. Look at the screen

```
get_screenshot
```

Returns the current 400x240 frame as a PNG.

## 7. Send input events and check state

```
get_game_state
block_event  type=button  button=a  action=press
get_game_state
```

The fixture exposes button state and two counters, `a_down_count` and `a_up_count`. Both counters rise after the press, which confirms the input reached the game.

`type: "button"` with `action: "press"` and no `duration_ms` sends a 100ms tap and releases on its own. For a press that stays down across multiple tool calls, send `action: "hold"` and then `action: "release"`.

```
block_event  type=button  button=right  action=hold
get_screenshot
block_event  type=button  button=right  action=release
```

See [playtesting-with-an-agent.md](playtesting-with-an-agent.md) for crank overrides and `input_reset`.

## 8. Close the block

```
block_close
```

`block_close` stops the Simulator and removes the block from the daemon.

## What to do next

- Run `block_create` with `source_dir` on your own Lua, C, or hybrid game.
- `get_game_state` returns nothing until the game exposes state. See [exposing-game-state.md](exposing-game-state.md) for the zero-import Lua convention and C registration.
- See [playtesting-with-an-agent.md](playtesting-with-an-agent.md) for the playtest loop and prompt guidelines.
- Run `./open-crank-mcp events --json` in a second terminal to watch live `seq`-ordered lifecycle and log events while an agent plays.
