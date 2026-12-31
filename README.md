# explore

Point explore at an app in an iOS simulator or an Android emulator and it presses
its way through the screens by itself. You get back every screen it reached, what it
pressed to get there, and any press that crashed the app. There are no test scripts to
write and nothing to add to the app.

It is an extension for [loupe](https://github.com/bmcreations/loupe), which runs
the devices. You can start a run from a terminal, from a coding agent over
MCP, or over HTTP.

## What to use it for

| You want to | How |
|---|---|
| Find crashes nobody wrote a test for | [Run it and read `boundaries`](docs/recipes.md#find-crashes) |
| Get a screenshot of every screen | [Pause on each new screen](docs/recipes.md#screenshot-every-screen) |
| Map which screen leads to which | [Follow the steps](docs/recipes.md#map-the-app) |
| See whether a change broke a path | [Replay a recorded walk](docs/recipes.md#replay-a-walk-on-a-new-build) |

## Before you start

- An Apple silicon Mac with Go, and Xcode with an iOS simulator runtime for iOS, or
  the Android SDK and an emulator for Android.
- [Loupe](https://github.com/bmcreations/loupe#quick-start), running.
- Your app built for the simulator or the emulator.
- **A build and an account you can afford to lose.** Explore presses real buttons.

It doesn't drive iPhones or Android phones.

## Quick start

**1. Install it.**

```sh
loupe ext add explore -url https://github.com/bmcreations/explore
```

**2. Say what it must not press.** A run is refused until your app has this file.
Put it in the app's repo, at `.loupe/explore.json`:

```json
{
  "packages": ["com.example.app"],
  "screens": ["Checkout", "Delete account"],
  "controls": ["placeOrderButton"]
}
```

`packages` are the bundle IDs or Android packages it is for, such as your debug and
release builds. `screens` are screens where nothing is pressed, by title, and
`controls` are single buttons or rows. Part of a name is enough, and case counts.
Explore already avoids text such as "pay", "send" and "delete", in English only, so
your file is the real guard. [Protect your app](docs/app-file.md) shows how to find
the names, and where to put the file if it can't go in the repo.

**3. Start a run** from the app's repo, so explore finds the file.
`loupe targets` lists your devices.

```sh
export LOUPE_SESSION=my-first-walk       # the same for every command
DEVICE=sim:<udid>                        # or avd:<name>

loupe boot $DEVICE
loupe install $DEVICE path/to/MyApp.app      # or an .apk
loupe ext call explore v1/runs -method POST \
  -body '{"target":"'$DEVICE'","package":"com.example.app","steps":200}'
```

From anywhere else, add `"project": "/path/to/repo"` to the body.

The answer has the run's `id`, and `appFiles` names the files it read. Watch it
press in loupe's viewer; touching the device yourself stops the run.

**4. Read the result**, then let the device go.

```sh
loupe ext call explore v1/runs/<id>
loupe release $DEVICE
```

```json
{"status": "stopped", "reason": "step budget", "steps": 201, "states": 41,
 "controllers": 15, "skipped": [], "boundaries": []}
```

`states` counts different screens, told apart by their controls. `skipped` lists
what it left alone and why, and `boundaries` lists the presses that crashed the
app, raised a system prompt or met a screen you blocked.

## Use it with a coding agent

An agent with [`loupe mcp`](https://github.com/bmcreations/loupe/blob/main/docs/mcp.md)
already has what it needs: `call_extension` takes the same calls. An agent with
only a shell uses `loupe ext call`.

[`skills/explore/SKILL.md`](skills/explore/SKILL.md) teaches it both, including
to ask you before it decides what is safe to press. For Claude Code:

```sh
curl -fsSL --create-dirs -o ~/.claude/skills/explore/SKILL.md \
  https://raw.githubusercontent.com/bmcreations/explore/main/skills/explore/SKILL.md
```

For another agent, put the file wherever it reads instructions. Then ask:

> Use explore to walk this app for 300 steps and tell me what crashed.

## Choose a mode

| Mode | Use it to | What it needs or costs |
|---|---|---|
| default | look for bugs in the app as people get it | the slowest: most of a second a press |
| `"hook": true` | press two to four times as often | loads a library into the app; a debuggable build on Android |
| `"hook": true, "fast": true` | cover many screens quickly | iOS only. No animations, keyboard or web pages, so it hides bugs in them |
| `"hook": true, "fast": true, "headless": true` | map or replay with few cores | the same, and the screen is black |

Name several devices of one platform in `targets`, up to eight, and they share one
map, so each control is tried first on only one of them. Four simulators made about
380 steps through Firefox in 5.3 s, in fast mode on an 18-core M5 Pro
([benchmarks](docs/benchmarks.md)).
[What each mode changes in the app](docs/modes.md) has the full list.

## Docs

- [Protect your app](docs/app-file.md): what to block and how to find its name.
- [Recipes](docs/recipes.md): crashes, screenshots, maps and replays.
- [Modes](docs/modes.md): what explore changes in the app while it runs.
- [API](docs/api.md): every call and field.
- [How it works, and its limits](docs/how-it-works.md): read this when a result
  looks wrong.
- [Benchmarks](docs/benchmarks.md): times, and how to compare two setups.

## Work on explore

```sh
go build -o explore . && ./explore     # runs a clone; registers with this Mac's loupe
go test ./...
```

The tests run against a fake loupe and a fake app. `TestLive` drives
[`testapp/`](testapp), an iOS and an Android app with a blocked page, risky buttons,
prompts and a crash, on a real simulator or emulator; its comment says how to run
it. A clone builds a platform's library the first time a run there asks for the hook.

Apache-2.0. See [LICENSE](LICENSE).
