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

`"fast": true` changes more. Animations finish at once, frames start without
waiting for the 60 Hz display, the keyboard never appears, web pages stay blank,
content blocking rules fail to compile and system logging is off. A coordinated
read or write of one file is granted at once, unless it is a read for uploading
or the app watches its own files. SwiftUI compares view values by their bytes. It covers more screens per minute, and it
can hide bugs that live in animation, keyboard layout, web content or file
coordination. Use the default to look for bugs and fast mode to map an app.

`"headless": true`, with `fast`, also stops the app's windows from being drawn
once the warm-up is over. The simulator's screen is black from then on, and so is
a screenshot of it. A picture the app takes of a view with
`drawViewHierarchy(in:afterScreenUpdates:)` comes out empty. Touches, layout and
the steps feed work as before.

On an 18-core M5 Pro, median of eight runs of 376 steps through Firefox:

| Simulators | Drawn | Time | CPU time | Cores in use, on average |
|---|---|---|---|---|
| 4 | yes | 9.2 s | 69 s | 7.7 |
| 4 | `headless` | 8.0 s | 53 s | 6.6 |
| 3 | `headless` | 8.7 s | 41 s | 4.8 |
| 2 | `headless` | 12.7 s | 42 s | 3.2 |

CPU time covers everything running in the simulators, loupe and explore. The Mac
had other work to do, and was not held to that many cores: with only four, expect
a run to take longer.

## Limits

- It relies on private UIKit and SwiftUI API. A new iOS can break it; a run then
  stops and names what is missing. Developed against iOS 27.2.
- SwiftUI screens are known by their hosting controller, whose name can cover
  several screens.
- A screen counts as settled when it has not changed for 10 ms, or 4 ms in fast
  mode. If a view on it is waiting to be laid out, that is 30 ms. What the app
  does later, such as showing a result from the network, can be missed. In four
  fast walks of Firefox, 2.3% of 1,520 screens changed again soon after that
  point.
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
- `wipe` empties the app's containers. The keychain survives it.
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
