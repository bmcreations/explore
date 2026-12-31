---
name: explore
description: Walk an iOS or Android app on simulators and emulators automatically with the loupe extension "explore". Use to find crashes without writing tests, reach or screenshot every screen, map an app's navigation, or replay a recorded walk on a new build. Not for physical iPhones or Android phones.
---

# Explore an app

Explore presses controls in an app on an iOS simulator or Android emulator and reports each step. It is a loupe
extension: reach it through loupe, never on its own port.

## Making a call

Use the MCP tool if you have it, otherwise the CLI. Both take the same path and body.

- MCP: `call_extension` with `name: "explore"`, `path: "v1/runs"`, `method: "POST"`,
  `body: "<json as text>"`.
- CLI: `loupe ext call explore v1/runs -method POST -body '<json>'`. First
  `export LOUPE_SESSION=<one id for the whole task>`, or the run is refused. The JSON
  comes after a status line, a content type and a blank line; drop them with
  `sed '1,/^$/d'`.

Use one of the two for a whole task: they hold claims under different sessions, and
explore only runs on a device you hold.

If `list_extensions` (`loupe ext list`) doesn't show `explore`, ask the person before
installing it: `loupe ext add explore -url https://github.com/bmcreations/explore`.

## Before the first run

1. Boot and claim a simulator or emulator, and install a build for it: `boot`, `claim` and
   `install` in either tool. If someone else holds it, use another. Never force it.
2. The app needs `.loupe/explore.json` in its repo. Without it a run answers 422.
   Send `"project": "<full path of the repo>"` with every run: MCP doesn't pass on your
   folder. A person who can't add it to the repo can use
   `~/Library/Application Support/loupe/explore/apps/<bundle id or package>.json`; then leave
   `project` out, because a repo named there must have the file.

```json
{"packages": ["com.example.app"], "screens": ["Checkout"], "controllers": ["CheckoutView"], "controls": ["placeOrderButton"]}
```

`packages` are the bundle IDs or Android packages the file is for: list the debug and
release ones. Nothing is pressed on `screens`, matched by title or heading, by the
identifier of anything on it but a control, and on Android by activity class. A run with
`hook` on iOS goes by `controllers` instead, matched by view controller class. Write both:
a run is refused when the one it needs is missing. `controls` are single controls. An entry
matches any name containing it, case sensitive.

**Don't write an empty file to get past the 422.** Read the app's source for what spends
money, messages someone, deletes data or changes an account. Show the person the list and
which account and build will be used, and get a yes before the first run. Explore's
own word list is English only and misses a button saying "Confirm".

## Run

```json
{"target": "sim:<udid>", "package": "com.example.app", "project": "/path/to/repo", "steps": 200}
```

| Goal | Add |
|---|---|
| Find bugs | nothing. `fast` can hide them |
| Press two to four times as often | `"hook": true`. On Android the build must be debuggable |
| Cover many screens, iOS | `"hook": true, "fast": true` |
| Map only, no pictures needed, iOS | `"hook": true, "fast": true, "headless": true`. The screen is black |
| Screenshot each screen | `"holdOnNew": true` |
| Go faster | `"targets": [...]` instead of `target`, up to 8 devices of one platform that you hold |
| Another path | `"seed": 2` |

An emulator is `avd:<name>`. Don't tap the device while it runs. Unknown fields are refused.

## Follow it

`GET v1/runs/<id>/steps?after=<n>&limit=50` waits up to 25 s for a step past `n`. Always
send `limit`: both tools cut an answer at 64 KiB, which is about 90 steps. Go on from the
last step's `n` until `status` is `stopped` and `steps` is empty. If you only need the result,
poll `GET v1/runs/<id>`. `DELETE v1/runs/<id>` stops a run.

With `holdOnNew`, a step with `"held": true` waits for you, 10 s at most. Take the
screenshot, then `POST v1/runs/<id>/continue` with `{"step": <n>}`. `{"same": false}` means
the picture may be of another screen. Use a script: a turn per screen is too slow.

## Report

From `GET v1/runs/<id>`:

- `reason`: why it stopped. `nothing left to press` and `step budget` are normal ends.
- `boundaries` with `"boundary": "lost"`: the app crashed or hung after that press. Give
  `fromController` and `control.name`, and look for the report with `crashes`.
- `boundary: "prompt"` is a system prompt that was declined; `blocked` is a screen from the
  app file.
- `skipped`: what was never pressed, and why. Say so, since those screens are untested.
- `states`: how many different screens it found. It can't say how many the app has.

Then release the device with `release`.

## When it goes wrong

| You see | Do |
|---|---|
| 422, no app file | Check `project` and the file's `packages` first. If there is no file, write one, as above |
| 409 | Someone holds the device, or touched it. Use another or ask |
| `send X-Loupe-Agent and X-Loupe-Session` | Set `LOUPE_SESSION` |
| `the app opens on ..., which its app file blocks` | The first screen matches an entry. Narrow it |
| `the library can't run here: missing ...` | This iOS or Android version isn't supported. Report it, don't retry |
| JSON that ends early | Send a smaller `limit` |

All fields: https://github.com/bmcreations/explore/blob/main/docs/api.md
