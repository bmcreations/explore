# API

There are three ways to make a call. All go through loupe and get the same answer.

| From | A call | Who holds the claim |
|---|---|---|
| CLI | `loupe ext call explore v1/runs -method POST -body '{...}'` | `LOUPE_SESSION`, which must be set, and `LOUPE_AGENT` (`cli` by default) |
| MCP | `call_extension` with `{"name": "explore", "path": "v1/runs", "method": "POST", "body": "{...}"}` | `loupe mcp`'s own session |
| HTTP | `POST https://<loupe>/api/ext/explore/v1/runs` with loupe's token as `Authorization: Bearer` | the `X-Loupe-Agent` and `X-Loupe-Session` headers, both needed |

The claim on each device must be yours or free. The CLI and the MCP tool print
the status and content type above the body, and cut a body at 64 KiB. Steps are
about 700 bytes each, so ask for them with `limit=50`, and fetch a long replay over
HTTP. Errors are `{"error": "..."}`.

| Call | What it does |
|---|---|
| `POST /v1/protections/preview` | What a run would leave alone, without starting one. See [Previewing protections](#previewing-protections). |
| `POST /v1/runs` | Starts a run. 201 with its status. 409 when a device is held by someone else, marked hands off, just touched by a person, or in another run, or when `digest` doesn't match. 422 when the app has no [app file](app-file.md). |
| `GET /v1/runs` | The last 20 runs, oldest first. |
| `GET /v1/runs/{id}` | One run's status. |
| `GET /v1/runs/{id}/steps?after=<n>&limit=<m>` | Steps past number `n`, at most `m` of them, or all without `limit`. Waits up to 25 s for one. `more` is true when `limit` left some out. |
| `GET /v1/runs/{id}/replay` | What a finished run pressed, as the body of a new run. See [Replaying a run](#replaying-a-run). |
| `POST /v1/runs/{id}/continue` | `{"step": n}` lets a held step go. |
| `DELETE /v1/runs/{id}` | Stops a run. |

## Starting a run

| Field | Default | |
|---|---|---|
| `target` or `targets` | | One device, or up to eight of one platform that share one map: `sim:<udid>` or `avd:<name>`. |
| `package` | | The app's bundle ID or Android package. It must be installed. |
| `project` | the folder `loupe ext call` runs in | The app's repo, to read its [app file](app-file.md#where-to-put-it) from. A full path, or with `loupe ext call` a relative one. 422 when you name one whose file is missing or is for other apps. |
| `hook` | false | Load a library into the app and work from inside it. On Android the app must be debuggable. See [Modes](modes.md#from-outside-or-with-the-hook). |
| `steps` | 400 | Step budget across all devices, at most 20000. Launches, relaunches and changes the app makes by itself don't count towards it. |
| `seconds` | 300 | Time limit from the moment every device is ready, at most 3600. |
| `warmupMs` | 3000 | From launch to the first look, at most 60000. |
| `seed` | 1 | Varies the order of presses. |
| `switches` | false | Press switches too. They can change saved settings. |
| `fast` | false | On a simulator with `hook`, skip animations, the keyboard and web pages. See [Modes](modes.md#fast). |
| `headless` | false | On a simulator with `hook` and `fast`, also stop drawing the app. Its screen stays black. |
| `wipe` | false | On a simulator with `hook`, empty the app's data before the first launch. |
| `holdOnNew` | false | Pause on each state seen for the first time. |
| `replay` | | Press exactly these, one list per device, instead of choosing. |
| `with` | | Other loupe extensions to load in the same launch. |
| `digest` | | From a [preview](#previewing-protections). The start answers 409, before it writes a log or claims a device, if the merged rules, the package or which list the run goes by has changed. |

## Previewing protections

`POST /v1/protections/preview` reads the app files and answers with what a run
would leave alone. It's read only: it starts nothing and claims no device.

```json
{"package": "com.example.app", "target": "sim:<udid>", "hook": true,
 "project": "/path/to/repo"}
```

`package`, `target` or `targets`, and `hook` mean what they do in a run. The devices
and `hook` decide which of `controllers` and `screens` it goes by. Send exactly one of
`project` or `draft`, an [app file](app-file.md) as an object that stands in for
the repo's file. Shipped and Mac files still apply.

```json
{"protections": {"controllers": [{"value": "PaymentViewController", "source": "project"}],
   "controls": [{"value": "Sign out", "source": "mac"}]},
 "digest": "<hex>"}
```

`protections` groups entries under `controllers`, `screens`, `controls`,
`appGroups` and `idleQueues`, leaving out empty groups. `source` is `shipped`,
`mac`, `project` or `draft`. A bad request answers 400, and app files a run would
refuse answer 422, with the same checks on `project`.

A run takes no `draft`. Save it unchanged as the repo's file and the `digest`
still matches.

## Status

```json
{"id": "20260102-150405-a1b2c3", "status": "stopped", "reason": "step budget",
 "package": "com.example.app", "targets": ["sim:<udid>"],
 "appFiles": ["/path/to/repo/.loupe/explore.json"],
 "steps": 201, "states": 41, "looks": 99, "controllers": 15, "timeouts": 2, "missed": 0,
 "elapsedMs": 90293, "skipped": [], "boundaries": []}
```

- `status` is `starting`, `running` or `stopped`, and `reason` says why it stopped.
- `appFiles` lists the files that said what to leave alone.
- `states` counts distinct pairs of a `controller`, as in the steps below, and
  reachable controls, known by their accessibility identifiers. Text, list
  contents and switch positions don't make a new one, except on a screen where no
  control has an identifier: there the controls are known by their labels.
- `looks` counts distinct screens with text and switch positions included, so it
  is usually the larger number. See [Counting screens](#counting-screens).
- `missed` counts the entries of a replay that were never pressed.
- `elapsedMs` runs from the moment every device is ready to the last step, so
  it leaves out the launch and the warm-up.
- `skipped` lists each control that was not pressed and why: `app file`, `text`
  (risky, or too long to read whole), `destructive`, `alert text` or `switch`, and
  on Android or without the hook also `alert`, `link`, `text field` or `web page`.
  On Android `cut off` is a row that only ever showed in part, at the edge of its
  list, where some of its text can be missing. `not found again` is a control the
  walk saw, left for later and gave up looking for.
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
  `relaunch`, `change` for something the app did by itself, or `dismiss` when a
  replay closed what covered the screen of its next entry.
- `controller` and `fromController` are view controller classes on iOS with the
  hook. Otherwise they are the screen's title or, if it has none, the identifiers
  in its bars, and on Android the activity comes first.
- `from` and `to` are state keys. They are the same from one run to the next for
  the same build, so a caller can store them.
- `new` is set the first time a run sees the state.
- `gone` means the control changed before the press and nothing was pressed. A
  replay tries that entry again.
- `missed` means a replay's control wasn't there, or was `gone` three times, and
  nothing was pressed.
- `timeout` means the screen was still moving after 1.5 s, or 5 s without the hook.
- `boundary` is `prompt` (the system or another app covered it), `blocked` (a
  controller or screen the app file names) or `lost` (the app crashed or stopped
  answering). The control that led there is on the step. It is not pressed again,
  except once after a first prompt.

## Capturing each new state

With `holdOnNew`, a step with `"held": true` stops that device until you
answer. Take your screenshot, then `POST /v1/runs/{id}/continue` with the step's
number. The answer is `{"same": true}` if the app still showed that state when
you released it, and `false` if it had moved on and the capture may be of
something else. A step held for 10 s ends the run.

## Replaying a run

Two walks of one app differ, because each chooses its presses as it goes. To
time two setups on the same work, record one walk and replay it on both.

`GET /v1/runs/{id}/replay` answers with the body of a new run: the package, the
options and what each device pressed. Add `targets`, one per list, and post it
to `/v1/runs`. An entry looks like this:

```json
{"action": "press", "on": "PrivacyViewController",
 "name": "UISwitch|showPreviews#1", "label": "showPreviews", "at": [340, 212.5]}
```

- `action` is `press`, `scroll` or `reset`. A reset goes back to the first screen
  and has no control.
- `on` is the `controller` and `name` the control on it. Explore finds the
  control by these two. The number after `#` tells apart controls on the screen
  that would otherwise have the same name.
- `label`, and `at`, the control's centre, are for other tools. `at` is in points
  on iOS with the hook, else in the device's pixels.

If something is presented over the entry's screen, such as a tip that appeared
late, the replay closes it first. A control that changes just before its press is
tried up to three times.

A control that isn't there gets half a second to turn up, or a quarter of a second
in fast mode. Then its entry is a step with `missed`, and so is each entry
straight after it whose control isn't there either, without another wait. One
miss can cause many: if the press would have opened a screen, everything on that
screen is missed too. Compare `missed` and `looks` before you compare times.

A replay takes no `steps` or `seed`. The app file, the risky words and
`switches` apply as in any run, and a control that led to a crash or a blocked
screen is missed from then on. The request can be up to 32 MiB. A run that
relaunched the app, or met a prompt, a crash or a blocked screen, can't be
replayed and answers 409. Runs are kept in memory, so fetch the replay before
explore restarts.

## Counting screens

`looks` is the number of different `sig` values among a run's steps. A `sig` is a
hash, taken once the screen has settled or when the step times out, of:

1. The class name of the view controller on top.
2. In view order, each view on the screen that has text of its own or is a control
   or a cell: its class name and text. For a control, also whether it is selected
   and enabled, and for a switch, whether it is on.
3. Inside SwiftUI views, each accessibility element on the screen: its label,
   whether it is selected, and the value of a toggle.

Positions, colours and pictures are not in it, so two screens that differ only in
those count as one. The same list scrolled to rows with other text is a different
screen, and so is one with a switch flipped.

That is with the hook on iOS. Otherwise a `sig` covers every node of the
accessibility tree that is on the screen: its depth, class, identifier, texts and
value, and whether it is checked, selected, focused or disabled. Don't compare
`looks` from the two kinds of run.
