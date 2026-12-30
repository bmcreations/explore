# explore

A [loupe](https://github.com/bmcreations/loupe) extension that walks an iOS app
on simulators by itself. It presses controls nobody has pressed yet, reports
every step and the screen it led to, and stops at a step or time budget, a
crash that keeps coming back, or the moment someone else takes the simulator.

One run can use up to eight simulators. They share one map of the app, so each
control is tried first on only one of them. After that, any of them may press it
again to get somewhere new.

Simulators only. There is no iPhone or Android support.

## How it works

- `ios/` is a small Objective-C library. Loupe loads it into the app at launch
  with `DYLD_INSERT_LIBRARIES`, so the app needs no code change. It waits for
  the app to settle, lists what a finger could press, and sends the press as a
  touch event inside the app.
- The Go program chooses what to press and decides when to stop. It reaches the
  simulator only through loupe's HTTP API and the connection the library opens
  back to it.

Working inside the app is what makes it quick. The library sees when
transitions and SwiftUI updates end, so there is no fixed sleep after a press
and no accessibility dump from another process.

## Install

It needs loupe, Xcode with an iOS simulator runtime, and Go on an Apple silicon Mac.

```sh
loupe ext add explore -url https://github.com/bmcreations/explore
```

To run it from a clone instead: `go build -o explore . && ./explore`. It
registers with the loupe on this Mac, and builds the library the first time a
run needs it.

## Tell it what to leave alone

A run is refused until the app has a file naming the places explore must not
press. Write `~/Library/Caches/loupe/explore/apps/<bundle id>.json`:

```json
{
  "controllers": ["Checkout", "DeleteAccount"],
  "controls": ["placeOrderButton"],
  "appGroups": ["group.com.example.app"]
}
```

- `controllers`: view controllers on which nothing is pressed. An entry matches
  any class name containing it. When one appears, explore goes back to the
  app's first screen, relaunching if that isn't enough, and does not press the
  control that led there again. Write `[]` if there are
  none.
- `controls`: controls never pressed. An entry matches any class name, text or
  accessibility identifier containing it, on the control or on anything inside
  it.
- `appGroups`: containers that `wipe` empties along with the app's own.

Files shipped in [`apps/`](apps) are merged with yours, so your file can add to
one and can't loosen it.

**Use a build and an account you can afford to lose.** Explore also refuses
controls whose text looks risky (pay, send, delete, sign out and similar),
controls with too much text to read whole, buttons iOS draws in red, and switches
unless you ask for them. That word list
is English only and can't know that a button saying "Confirm" costs money. Your
file is the real guard. Explore can't tell a debug build from any other.

## Run

Boot and claim a simulator through loupe with the app installed, then:

```sh
curl -sk -X POST https://localhost:18456/api/ext/explore/v1/runs \
  -H "Authorization: Bearer $(cat ~/Library/Caches/loupe/token)" \
  -H 'X-Loupe-Agent: me' -H 'X-Loupe-Session: walk-1' \
  -d '{"target":"sim:<udid>","package":"com.example.app","steps":200}'
```

[docs/api.md](docs/api.md) has every field, the steps feed and how to pause on
each new state to take a screenshot. Each run is also written to
`runs/<id>.jsonl`, one step per line. That folder is in
`~/Library/Caches/loupe/ext/18456/explore/data/` when loupe installed explore,
where `loupe ext remove explore` deletes it, and in
`~/Library/Caches/loupe/explore/` when you run it from a clone.

## Who has the simulator

A press inside the app never passes loupe's own check on who may drive a
device, so explore makes that check itself, four times a second. A run stops when
the claim is released or changes hands, the device is marked hands off, loupe
reports an error, or a person touched it in the last two seconds. It never keeps
a released claim: loupe can't renew only if a claim is still held, so a release
that lands in the middle of a check can bring the claim back for a moment before
explore drops it.

A press can still land in the quarter second between two checks. When loupe is
slow to answer, no press goes out once the last good check is a second old.

## What it changes in the app

In every run, opening a URL, Face ID and passcode checks and asking for
notifications are answered "no" inside the app, and changing the app icon does
nothing. Other iOS prompts are declined through loupe, and only while iOS itself
is in front, so a button in your app that reads like a prompt's is left alone.

`"fast": true` changes more:

- Animations finish at once and frames start without waiting for the 60 Hz
  display.
- The keyboard never appears, and its layout is not computed.
- Web pages stay blank. WebKit's content, rendering and networking processes
  never start. The web views' cookie store and site data read as empty, and
  setting or clearing them reports success and does nothing. Scripts the app
  runs in a page fail, and content blocking rules fail to compile.
- The share sheet and the photo picker open empty.
- System logging is off.
- A coordinated read or write of one file is granted at once, unless it is a
  read for uploading or the app watches its own files.
- SwiftUI compares view values by their bytes, and a Swift conformance lookup
  that is certain to fail is answered from an index.
- On a screen the walk has seen before, it remembers which controls a finger can
  reach. It still checks the control it is about to press.

It covers more screens per minute, and it can hide bugs that live in animation,
keyboard layout, web content, sharing or file coordination. Use the default to
look for bugs and fast mode to map an app.

`"headless": true`, with `fast`, also stops the app's windows from being drawn
once the warm-up is over. The simulator's screen is black from then on, and so is
a screenshot of it. Pictures the app draws with `UIGraphicsImageRenderer`, or
takes of a view, come out empty. Touches, layout and the steps feed work as
before.

On an 18-core M5 Pro, median of eight runs of about 380 steps through Firefox:

| Simulators | Drawn | Cores left free | Time | Range | CPU time | Cores used, on average |
|---|---|---|---|---|---|---|
| 4 | yes | all | 6.7 s | 6.1 to 7.7 s | 42 s | 6.5 |
| 4 | `headless` | all | 5.8 s | 5.6 to 7.2 s | 26 s | 4.4 |
| 3 | `headless` | all | 7.3 s | 6.9 to 9.5 s | 24 s | 3.3 |
| 2 | `headless` | all | 11.0 s | 9.8 to 12.5 s | 24 s | 2.2 |
| 4 | `headless` | 4 | 8.7 s | 7.7 to 11.5 s | 26 s | 3.0 |
| 3 | `headless` | 4 | 9.2 s | 8.4 to 11.1 s | 25 s | 2.6 |
| 4 | yes | 4 | 15.7 s | 14.1 to 21.9 s | 39 s | 2.5 |

CPU time covers everything running in the simulators, loupe and explore. For the
last three rows, 14 high-priority threads kept 14 of the 18 cores busy. The other
four were for the whole Mac. Its other work took about one of them during the
`headless` rows and about two during the drawn one, which was measured later.

## Compare two setups

Every walk above chose its own presses. To time the same work somewhere else,
[record a walk and replay it](docs/api.md#replaying-a-run).
[`walks/firefox.json`](walks/firefox.json) is one of 376 presses for four
simulators, recorded on Firefox 162.1 (commit `0d5a887`, the `Fennec` scheme
built with `-O`) and iOS 27.2 on the iPhone 17e. Add your simulators and send it:

```sh
jq '.targets = ["sim:<udid>", "sim:<udid>", "sim:<udid>", "sim:<udid>"]' walks/firefox.json |
  curl -sk -X POST https://localhost:18456/api/ext/explore/v1/runs \
    -H "Authorization: Bearer $(cat ~/Library/Caches/loupe/token)" \
    -H 'X-Loupe-Agent: me' -H 'X-Loupe-Session: walk-1' -d @-
```

Median of eight replays on the same Mac:

| Drawn | Cores left free | Time | Range | CPU time | Different screens | Missed presses |
|---|---|---|---|---|---|---|
| yes | all | 8.1 s | 7.5 to 8.4 s | 47 s | 239 | 1 to 7 |
| yes | 4 | 17.4 s | 14.2 to 22.1 s | 40 s | 240 | 0 to 7 |
| `headless` | 4 | 12.0 s | 10.1 to 13.5 s | 27 s | 240 | 0 to 7 |

The clock starts when every simulator has reported its first screen, so launch
and warm-up are left out, and it stops at the last step.
[Counting screens](docs/api.md#counting-screens) says what makes one different.

With four cores, these replays took longer than the walks above that chose their
presses. One possible reason is that a simulator that finishes its list early
can't take over another's presses. A replay can also lose its place. In one more replay, a press that went missing took 58 others
with it, so check `missed` before you use a time. The list leaves out Firefox's
top sites and news stories, which it downloads and which change.

## Limits

- It relies on private UIKit and SwiftUI API. A new iOS can break it; a run then
  stops and names what is missing. Developed against iOS 27.2.
- SwiftUI screens are known by their hosting controller, whose name can cover
  several screens.
- A screen counts as settled when it has not changed for 10 ms, or 4 ms in fast
  mode. If a view on it is waiting to be laid out, that is 30 ms. What the app
  does later, such as showing a result from the network, can be missed. In four
  fast walks of Firefox, 2.7% of 1,520 screens looked different a second later.
- A control that takes longer than 1.5 s to settle is reported with `timeout`
  and the walk goes on.
- A prompt that closes by itself just as explore declines it leaves that tap to
  the app, where it could press a button with the same words (OK, Cancel, Close,
  Not Now).
- An iOS prompt that arrives late can be recorded against the control pressed
  after the one that caused it. That control gets one more try.
- A control that was on a screen once can go away. When nothing else there is
  left to press, the walk looks for it five times where it was, or up to 30 times
  if that part of the screen is scrolled away, and then stops going back for it.
  It still presses the control if it comes into view.
- `wipe` empties the app's containers, except for the shaders iOS compiled for
  the app. The keychain survives it.
- Two runs with the same seed can differ, since the app's own timing decides
  part of the path.

## Test

```sh
go test ./...
```

The tests run the walker against a fake loupe and a fake app. `TestLive` drives
[`testapp/`](testapp), which has a blocked page, risky buttons, prompts and a
crash, on a real simulator; its comment says how to run it.

Apache-2.0. See [LICENSE](LICENSE).
