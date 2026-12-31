# Recipes

The calls below are paths under explore. Send them whichever way suits you:

| From | How |
|---|---|
| A terminal | `loupe ext call explore <path> -method POST -body '<json>'` |
| An agent over MCP | `call_extension` with `name: "explore"`, `path`, `method`, `body` |
| Code | `https://localhost:18456/api/ext/explore/<path>`, see [API](api.md) |

All of them need the simulator or emulator booted, claimed by you and with the app
installed, as in the [quick start](../README.md#quick-start). For an emulator the target
is `avd:<name>`.

## Find crashes

```
POST v1/runs  {"target": "sim:<udid>", "package": "com.example.app", "steps": 1000, "seconds": 900}
```

Leave `hook` and `fast` off to test the app as people get it. `hook` gets through more
screens in the time, and `fast` more still, but `fast` hides bugs in animation, the
keyboard and web pages.
When the run has stopped, read `boundaries` in `GET v1/runs/<id>`. One with
`"boundary": "lost"` is a press after which the app crashed or stopped answering:
`fromController` is the screen and `control` is what was pressed. `loupe crashes
<target>` has the crash report. A hang leaves none.

Explore relaunches the app and goes on without pressing that control again. Change
`seed` to take another path through the app.

## Screenshot every screen

```
POST v1/runs  {"target": "sim:<udid>", "package": "com.example.app", "holdOnNew": true}
```

1. Ask for `GET v1/runs/<id>/steps?after=<n>&limit=50`, where `n` is the last step
   you have.
2. For each step with `"held": true`, take the picture:
   `loupe screenshot <target> -o <to>.png`. The step's `to` names the screen, and is
   the same from one run to the next of the same build.
3. Let it go on: `POST v1/runs/<id>/continue` with `{"step": <its n>}`. If the
   answer is `{"same": false}`, the app had moved on, so drop that picture.
4. Stop when `status` is `stopped` and no steps are left.

A step held for 10 s ends the run, so do this in a script, not by hand. `hook` and
`fast` work here, but `headless` gives black pictures.

## Map the app

On iOS, run with `"hook": true, "fast": true`. On Android, `hook` alone if the build is
debuggable. Read all the steps. Each `press` is an arrow from `from` to `to`,
labelled by `control.name`. `fromController` and `controller` name the two
screens: by view controller class with the hook on iOS, otherwise by title.

## Replay a walk on a new build

1. Finish a run on the old build, then save `GET v1/runs/<id>/replay`. It is usually
   too big for the CLI and MCP tool, which cut an answer at 64 KiB, so fetch it over
   HTTP:

   ```sh
   curl -sk https://localhost:18456/api/ext/explore/v1/runs/<id>/replay \
     -H "Authorization: Bearer $(cat ~/Library/Caches/loupe/token)" > walk.json
   ```

2. Install the new build and post the file with your device added:

   ```sh
   jq '.targets = ["sim:<udid>"]' walk.json |
     curl -sk -X POST https://localhost:18456/api/ext/explore/v1/runs \
       -H "Authorization: Bearer $(cat ~/Library/Caches/loupe/token)" \
       -H 'X-Loupe-Agent: cli' -H "X-Loupe-Session: $LOUPE_SESSION" -d @-
   ```

3. Read `missed`. Each is a control the old build had and this one didn't show. The
   first miss in a row is the one to look at, since those after it are often on a
   screen that never opened.

The file keeps the kind of run it was recorded with, since `hook` changes what screens
and controls are called on iOS. Content that comes from a network can cause a miss with nothing broken, so replay the
old build once first to see how many it has.
[Replaying a run](api.md#replaying-a-run) has the details.
