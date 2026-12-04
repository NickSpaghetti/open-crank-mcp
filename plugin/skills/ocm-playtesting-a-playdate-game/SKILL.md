---
name: ocm-playtesting-a-playdate-game
description: How to drive a Playdate game through open-crank-mcp block tools, including the look/read/act/check loop, inbound block_event types, and how to confirm an input reached the game. Use when playtesting, debugging, or exploring a Playdate game in the Simulator.
---

# Playtesting a Playdate game

Tools are named bare here, such as `block_event` and `get_screenshot`. Your client may add a namespace prefix. Use whatever name your client exposes.

Every block-scoped tool accepts an optional `block_id`. Omit `block_id` when only one Simulator block is running. Pass `block_id` explicitly when multiple blocks are active.

## The loop

1. Look. Call `get_screenshot` for the current frame and `list_entities` for sprite positions.
2. Read. Call `get_game_state` for the game's internal state.
3. Act. Call `block_event` with `type: "button"`, `type: "crank"`, or `type: "input_reset"`.
4. Check. Call `get_game_state` again, and call `get_game_logs` if something looked wrong.

Step 2 determines how reliable the loop is. Without a state function, `get_game_state` returns nothing and you have to infer state from pixels. In a Lua game, defining a global `_playdate_mcp_state()` function exposes JSON state with zero imports. Say when state is missing rather than guessing.

## Inbound input events (`block_event`)

All input goes through one ordered tool, `block_event`.

| `type` | Fields | What it does | Use it for |
|---|---|---|---|
| `button` | `button`, `action: "press"`, optional `duration_ms` | Taps and releases (100ms default) | Menus, confirming, firing once |
| `button` | `button`, `action: "hold"` | Stays down until released (`duration_ms` ignored) | Walking, steering, charging |
| `button` | `button`, `action: "release"`, optional `duration_ms` | Forces the button up briefly, then returns control | Ending a hold |
| `crank` | `angle`, `delta`, `dock`, optional `duration_ms` | Overrides crank position and dock state | Aiming, turning, crank mechanics |
| `input_reset` | none | Drops every active button and crank override | Handing the game back |

`button` with `action: "press"` and a `duration_ms` holds for that duration and releases on its own. Use `action: "hold"` when a button must stay down across multiple tool calls, such as walking while taking screenshots. Pair every hold with `action: "release"` or `type: "input_reset"`.

`crank` with no `duration_ms` holds its angle indefinitely. Call `block_event` with `type: "input_reset"` to release a held crank.

## Two traps that mislead agents

A successful `block_event` means the in-game bridge received the command. It does not prove the game reacted. The reliable check is a counter or value in the game's state function read before and after the input.

PlaydateSimulator reports the crank as docked at rest. A game that ignores the crank while docked will ignore an `angle` unless you also pass `dock: "undocked"`.

## The two log tools

- `get_logs` returns the Simulator process stdout and stderr, including GTK warnings and startup failures.
- `get_game_logs` returns a Lua game's `print()` output and tracebacks captured to disk per entry. It does not apply to pure C games.

Use `get_game_logs` when the game misbehaved. Use `get_logs` when the Simulator process failed.

## Limits of this workflow

State these limits clearly instead of guessing.

- Tight timing windows. Tool calls run between frames, not on exact frames, so you cannot reliably hit a single-frame window.
- Game feel. Judging whether a jump feels floaty or crank sensitivity feels right requires a human player.
- Visual regressions. Screenshots show the current frame, and nothing compares frames across runs automatically.

## Further reading

- [Playtesting with an agent](https://github.com/NickSpaghetti/open-crank-mcp/blob/main/guides/playtesting-with-an-agent.md)
- [Exposing game state](https://github.com/NickSpaghetti/open-crank-mcp/blob/main/guides/exposing-game-state.md)
- [Reading the logs](https://github.com/NickSpaghetti/open-crank-mcp/blob/main/guides/reading-the-logs.md)
- [Troubleshooting](https://github.com/NickSpaghetti/open-crank-mcp/blob/main/guides/troubleshooting.md)
