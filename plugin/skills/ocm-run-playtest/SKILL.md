---
name: ocm-run-playtest
description: Play a Playdate game in the Simulator toward a goal, checking after each input that the game actually changed, and report what happened. Run it when the user asks for a playtest, not to answer a question about the game.
---

# Run a play test

Use the goal and stopping condition the user gave. If they gave no stopping condition, pick one and state it up front, such as a turn count, a level reached, or a state value.

Call `block_list` or `get_status` first. If no Simulator block is running or `harness_reachable` is false, stop and say so. Use `block_create` with `source_dir` to start one.

Loop until you hit the stopping condition. Call `get_screenshot` and `get_game_state` to inspect the current frame, send one `block_event`, then call `get_game_state` or `get_screenshot` again to confirm the game reacted.

Follow these rules so the report stays useful.

- Verify every change. A successful `block_event` means the in-game bridge received the input, not that the game reacted. If the state did not change, report that instead of retrying blindly.
- Diagnose before retrying. On unexpected behavior, call `get_game_logs` first. It captures Lua `print()` output and tracebacks from the update function and button callbacks.
- Stop at the condition. Report what you did, what the game did, and anything that looked wrong, with the state values that prove it.

If you find a bug, report the shortest input sequence that reproduces it.

When you finish, call `block_event` with `type: "input_reset"` so no button or crank override stays active, or call `block_close` if the session is over.
