# API

Call it through loupe at `https://<loupe>/api/ext/explore/`, with loupe's token
and the `X-Loupe-Agent` and `X-Loupe-Session` that hold the simulators' claims.
Errors are `{"error": "..."}`.

| Call | What it does |
|---|---|
| `POST /v1/runs` | Starts a run. 201 with its status. 409 when a simulator is held by someone else, marked hands off, just touched by a person, or in another run. 422 when the app has no app file. |
| `GET /v1/runs` | The last 20 runs, oldest first. |
| `GET /v1/runs/{id}` | One run's status. |
| `GET /v1/runs/{id}/steps?after=<n>` | Steps past number `n`. Waits up to 25 s for one. |
| `POST /v1/runs/{id}/continue` | `{"step": n}` lets a held step go. |
| `DELETE /v1/runs/{id}` | Stops a run. |

## Starting a run

| Field | Default | |
|---|---|---|
| `target` or `targets` | | One simulator, or up to eight that share one map: `sim:<udid>`. |
| `package` | | The app's bundle ID. It must be installed. |
| `steps` | 400 | Step budget across all simulators, at most 20000. Launches, relaunches and changes the app makes by itself don't count towards it. |
| `seconds` | 300 | Time limit from the moment every simulator is ready, at most 3600. |
| `warmupMs` | 3000 | From launch to the first look, at most 60000. |
| `seed` | 1 | Varies the order of presses. |
| `switches` | false | Press switches too. They can change saved settings. |
| `fast` | false | Skip animations, the keyboard and web pages. See the README. |
| `headless` | false | With `fast`, also stop drawing the app. Its screen stays black. |
| `wipe` | false | Empty the app's data before the first launch. |
| `holdOnNew` | false | Pause on each state seen for the first time. |
| `with` | | Other loupe extensions to load in the same launch. |

## Status

```json
{"id": "20260102-150405-a1b2c3", "status": "stopped", "reason": "step budget",
 "package": "com.example.app", "targets": ["sim:<udid>"],
 "steps": 201, "states": 41, "looks": 99, "controllers": 15, "timeouts": 2,
 "elapsedMs": 90293, "skipped": [], "boundaries": []}
```

- `status` is `starting`, `running` or `stopped`, and `reason` says why it stopped.
- `states` counts distinct pairs of view controller and reachable controls, known
  by their accessibility identifiers. Text, list contents and switch positions
  don't make a new one, except on a screen where no control has an identifier:
  there the controls are known by their labels.
- `looks` counts distinct screens with text and switch positions included, so it
  is usually the larger number.
- `elapsedMs` runs from the moment every simulator is ready to the last step, so
  it leaves out the launch and the warm-up.
- `skipped` lists each control that was not pressed and why: `app file`, `text`
  (risky, or too long to read whole), `destructive`, `alert text` or `switch`.
- `boundaries` repeats the steps that met one.

## Steps

```json
{"n": 12, "target": "sim:<udid>", "atMs": 5210, "action": "press",
 "control": {"name": "UITableViewCell|Privacy#1", "kind": "view", "...": ""},
 "from": "9c1f…", "fromController": "SettingsViewController",
 "to": "41aa…", "controller": "PrivacyViewController",
 "sig": "77e0…", "new": true, "settleMs": 48.2}
```

- `action` is `launch`, `press`, `scroll`, `reset` (back to the first screen),
  `relaunch`, or `change` for something the app did by itself.
- `from` and `to` are state keys. They are the same from one run to the next for
  the same build, so a caller can store them.
- `new` is set the first time a run sees the state.
- `gone` means the control changed before the press and nothing was pressed.
- `timeout` means the screen was still moving after 1.5 s.
- `boundary` is `prompt` (iOS covered the app), `blocked` (a controller the app
  file names) or `lost` (the app crashed or stopped answering). The control that
  led there is on the step. It is not pressed again, except once after a first
  prompt.

## Capturing each new state

With `holdOnNew`, a step with `"held": true` stops that simulator until you
answer. Take your screenshot, then `POST /v1/runs/{id}/continue` with the step's
number. The answer is `{"same": true}` if the app still showed that state when
you released it, and `false` if it had moved on and the capture may be of
something else. A step held for 10 s ends the run.
