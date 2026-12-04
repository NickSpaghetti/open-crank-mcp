# Playtesting with an agent

How to get reliable playtesting from an agent driving your game.

The tools are half of the setup. The other half is exposing clear game state and giving the agent a concrete goal.

## The loop

An agent playtests by repeating four steps.

1. Look. Call `get_screenshot` for the frame and `list_entities` for sprite positions.
2. Read. Call `get_game_state` for the game's internal state.
3. Act. Call `block_event` with `type: "button"`, `type: "crank"`, or `type: "input_reset"`.
4. Check. Call `get_game_state` again, and call `get_game_logs` if something failed.

Step 2 determines how accurate the agent is. Without a state function, the agent reads pixels and guesses. See [exposing-game-state.md](exposing-game-state.md).

## Input events

Every input goes through `block_event` in FIFO order.

| `type` | Fields | What it does | Use it for |
|---|---|---|---|
| `button` | `button`, `action: "press"`, optional `duration_ms` | Taps and releases (100ms default) | Menus, confirming, firing once |
| `button` | `button`, `action: "hold"` | Stays down until released (`duration_ms` ignored) | Walking, steering, charging a shot |
| `button` | `button`, `action: "release"`, optional `duration_ms` | Forces the button up briefly, then returns control | Ending a hold |
| `crank` | `angle`, `delta`, `dock`, optional `duration_ms` | Holds the crank angle until replaced or reset | Aiming and crank mechanics |
| `input_reset` | none | Drops every active button and crank override | Handing control back and releasing a held crank |

`button` with `action: "press"` and a `duration_ms` holds for that duration and releases on its own. Use `action: "hold"` when the hold must span several tool calls, such as walking while taking screenshots. Pair every hold with `action: "release"` or `type: "input_reset"`.

`crank` with no `duration_ms` holds its angle until another `crank` event or `input_reset` arrives.

`dock` defaults to leaving the dock state unchanged, and PlaydateSimulator reports the crank docked at rest. If your game ignores the crank while docked, pass `dock: "undocked"`.

### Holding two buttons at once

Each button tracks its own override. Send `block_event` with `type: "button"`, `button: "left"`, `action: "hold"`, followed by `button: "a"`, `action: "press"`. Release each button separately or send `type: "input_reset"` to clear all overrides at once.

### Delivery modes (`ack` and `queued`)

By default, `block_event` runs in `ack` mode and waits for the in-game bridge to confirm delivery before returning. For high-rate UI or script bursts, you can switch the daemon to `queued` mode via `open-crank-mcp api call server.event_mode '{"mode":"queued"}'`. Read methods (`get_screenshot`, `get_game_state`, and `list_entities`) drain any queued inputs before reading so they never observe a stale pre-input frame.

## Verifying an input landed

A successful `block_event` confirms the in-game bridge received the command. It does not confirm the game reacted.

Add a counter in your state function that increments in the button callback, then read state before and after the input. The fixture games track `a_down_count` and `a_up_count` for this check.

Without a counter, an unrewritten input call in a C game looks identical to a game that ignored the press. See [troubleshooting.md](troubleshooting.md).

## Save data

`read_save_data` and `write_save_data` access the running block's data directory so you can test save and load paths directly.

- `read_save_data` with no `filename` lists available files.
- `write_save_data` writes a JSON value to `filename`.

Common checks:

- Write a late-game save, launch or restart the block, and confirm the game restores it.
- Write a malformed save and confirm the game handles it without crashing.
- Play a turn, read the save back, and verify the written fields match game state.

## Writing the prompt

State these four things explicitly in your prompt.

**Name the state fields.** An agent that knows `lives` and `level` exist uses them immediately instead of spending turns discovering JSON keys.

**Define what a bug looks like.** "The score must never drop" is testable. "Make sure it works" is not.

**Give a stopping condition.** Pick a turn count, level, or target state so the agent stops on time.

**Tell the agent to read logs on failure.** Call `get_game_logs` after unexpected behavior. It captures Lua `print()` output and tracebacks.

Example prompt:

> Play until level 2 or 40 turns, whichever comes first. State has `score`, `lives`, `level`, and `phase`. After each input, confirm the state changed as expected. If the score drops or lives increase, stop and call `get_game_logs`. Report what you did and anything that failed.

## What this is bad at

- **Single-frame timing.** The agent acts between frames, not on exact frames.
- **Game feel.** Judging jump arcs or crank sensitivity needs a human player.
- **Visual regressions.** Screenshots show the current frame, and animated scenes change every tick.
