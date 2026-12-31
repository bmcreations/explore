# explore

A [loupe](https://github.com/bmcreations/loupe) extension that walks an app by
itself, on iOS simulators and Android emulators. It presses controls nobody has
pressed yet, reports every step and the screen it led to, and stops at a step or
time budget, a crash that keeps coming back, or the moment someone else takes the
device.

One run can use up to eight devices. They share one map of the app, so each
control is tried first on only one of them. After that, any of them may press it
again to get somewhere new.

It doesn't drive iPhones or Android phones.

## How it works

A Go program chooses what to press and decides when to stop. It can reach the app
in two ways:

- **From outside**, the default, on iOS and Android. It reads the accessibility
  tree and sends touches, both through loupe's HTTP API. Nothing is loaded into
  the app, so any build works, and links, permissions and animations behave as
  they do for a person.
- **With the hook**, `"hook": true`, on either. Loupe loads a small library into
  the app at launch, so the app needs no code change. The library sends what is on
  screen and makes the press as a touch event inside the app. It sees when a
  transition ends, so there is no fixed wait after a press.
  - `ios/` is Objective-C, loaded with `DYLD_INSERT_LIBRARIES`. It lists what a
    finger could press itself, and also sees SwiftUI updates end.
  - `android/` is Java, started by a JVMTI agent, which Android allows only in a
    debuggable build. It sends the same tree that loupe reads, so an app has the
    same screens and controls with the hook and without. It covers views and
    Compose.

| | From outside | With the hook |
|---|---|---|
| Apps | any build | any build on iOS, debuggable ones on Android |
| Median press in the test app | 0.8 s on iOS, 0.9 s on Android | 0.45 s on iOS, or 0.02 s with `fast`; 0.23 s on Android |
| Knows a screen by | its title, or the identifiers in its bars; on Android also its activity | its view controller on iOS; the same as from outside on Android |
| Opening a URL | happens | answered "no" inside the app |
| Face ID | happens | answered "no" inside the app |
| `fast`, `headless`, `wipe` | no | on iOS |

Until 31 December 2026 every run used the hook. A request written before then needs
`"hook": true` to do what it did.

## Install

It needs loupe and Go on an Apple silicon Mac, with Xcode and an iOS simulator
runtime for iOS, or the Android SDK and an emulator for Android.

```sh
loupe ext add explore -url https://github.com/bmcreations/explore
```

To run it from a clone instead: `go build -o explore . && ./explore`. It
registers with the loupe on this Mac, and builds a platform's library the first
time a run there asks for the hook. For Android that also takes the SDK's
build-tools and NDK, and a JDK.

## Tell it what to leave alone

A run is refused until the app has a file naming the places explore must not
press. Write `~/Library/Caches/loupe/explore/apps/<bundle id or package>.json`:

```json
{
  "screens": ["Checkout", "Delete account"],
  "controllers": ["Checkout", "DeleteAccount"],
  "controls": ["placeOrderButton"],
  "appGroups": ["group.com.example.app"]
}
```

- `screens`: screens on which nothing is pressed, for every run on Android and for
  runs from outside on iOS. An entry matches a screen that has it in the title or
  a heading, in the identifier of anything on it but a control, or on Android in
  the class name of the activity. With the hook it can also name a fragment. When
  one appears, explore leaves it and does not press the control that led there
  again. Write `[]` if there are none.
- `controllers`: the same for a run with the hook on iOS, matched against the class
  names of the view controllers. A run needs whichever of the two it goes by, and
  is refused if that one is missing.
- `controls`: controls never pressed. An entry matches any class name, text or
  accessibility identifier containing it, on the control or on anything inside
  it.
- `appGroups`: containers that `wipe` empties along with the app's own.
- `idleQueues`: dispatch queues that never run in fast mode, each entry the start
  of a queue's label. Name a queue only if nothing waits for its work, such as one
  that writes a log file: the app hangs if it waits on one. Firefox's file names
  its log writer.

Files shipped in [`apps/`](apps) are merged with yours, so your file can add to
one and can't loosen it.

**Use a build and an account you can afford to lose.** Explore also refuses
controls whose text looks risky (pay, send, delete, sign out and similar),
controls with too much text to read whole, and switches unless you ask for them.
With the hook on iOS it refuses buttons drawn in red. Elsewhere a red button looks
like any other, so in an alert it presses only what backs out, such as Cancel, or
an only button; it also refuses links, web pages and text fields. The word list
is English only and can't know that a button saying "Confirm" costs money. Your
file is the real guard. Explore can't tell a debug build from any other.

## Run

Boot and claim a simulator or an emulator through loupe with the app installed,
then:

```sh
curl -sk -X POST https://localhost:18456/api/ext/explore/v1/runs \
  -H "Authorization: Bearer $(cat ~/Library/Caches/loupe/token)" \
  -H 'X-Loupe-Agent: me' -H 'X-Loupe-Session: walk-1' \
  -d '{"target":"sim:<udid>","package":"com.example.app","steps":200}'
```

An emulator is `"target":"avd:<name>"`. Add `"hook":true` to work from inside
the app.

[docs/api.md](docs/api.md) has every field, the steps feed and how to pause on
each new state to take a screenshot. Each run is also written to
`runs/<id>.jsonl`, one step per line. That folder is in
`~/Library/Caches/loupe/ext/18456/explore/data/` when loupe installed explore,
where `loupe ext remove explore` deletes it, and in
`~/Library/Caches/loupe/explore/` when you run it from a clone.

## Who has the device

A press by the library never passes loupe's own check on who may drive a
device, so explore makes that check itself, four times a second, in every run. A run stops when
the claim is released or changes hands, the device is marked hands off, loupe
reports an error, or a person touched it in the last two seconds. It never keeps
a released claim: loupe can't renew only if a claim is still held, so a release
that lands in the middle of a check can bring the claim back for a moment before
explore drops it.

With the hook a press can still land in the quarter second between two checks;
from outside loupe refuses it. When loupe is
slow to answer, no press goes out once the last good check is a second old.

## What it changes in the app

From outside, nothing. Permission prompts are declined through loupe, and when a
control opens another app, explore starts yours again.

With the hook on iOS, opening a URL, Face ID and passcode checks and asking for
notifications are answered "no" inside the app, and changing the app icon does
nothing. Other iOS prompts are declined through loupe, and only while iOS itself
is in front, so a button in your app that reads like a prompt's is left alone.

With the hook on Android, starting an activity of another app does nothing: a web
address, the share sheet, a file picker. An activity started for a result gets
"cancelled". Permission prompts come up and are declined through loupe.

`"fast": true`, with the hook on iOS, changes more:

- Animations finish at once and frames start without waiting for the 60 Hz
  display.
- After the warm-up, calls to UIKit's push, pop, present and dismiss methods run
  as if the app had asked for no animation, so a custom transition is skipped too.
  A subclass that runs its own without calling UIKit's method keeps it. The new
  screen is drawn without the frames on the way to it.
- After the warm-up, iOS draws one frame for each step, once the screen has
  settled. The next step's frame waits up to 0.2 s for that one to be drawn.
- An animation that repeats forever, such as a spinner, stands still if it starts
  after the warm-up.
- A picture that `UIImage(named:)` takes from the app's asset catalog, and whose
  longer side is more than 1.5 times the width of the screen in pixels, is
  replaced by a smaller copy in sRGB. The first run makes the copies. They
  stay on the Mac in `pictures/`, next to `runs/`, and take about 190 MB for
  Firefox.
- The queues in the app file's `idleQueues` never run. What the app puts on them
  stays in its memory until it quits.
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

On an 18-core M5 Pro, median of eight runs of about 380 steps through Firefox,
all with the hook and `fast`:

| Simulators | Drawn | Cores left free | Time | Range | CPU time | Cores used, on average |
|---|---|---|---|---|---|---|
| 4 | yes | all | 5.3 s | 4.7 to 5.7 s | 24 s | 4.5 |
| 4 | `headless` | all | 4.4 s | 4.1 to 5.2 s | 18 s | 4.0 |
| 3 | `headless` | all | 5.5 s | 5.0 to 6.0 s | 16 s | 2.8 |
| 2 | `headless` | all | 7.7 s | 7.2 to 8.6 s | 14 s | 1.9 |
| 4 | yes | 4 | 7.6 s | 7.2 to 8.7 s | 25 s | 3.3 |
| 4 | `headless` | 4 | 6.1 s | 5.8 to 6.8 s | 21 s | 3.4 |
| 3 | `headless` | 4 | 7.2 s | 6.3 to 7.6 s | 20 s | 2.8 |

CPU time covers everything running in the simulators, loupe and explore. For the
last three rows, 14 high-priority threads kept 14 of the 18 cores busy. The other
four were for the whole Mac, and its other work took about one of them.

In the drawn runs, every step's screen reached the simulator's display. To check,
a patched copy of explore drew the step's number on each screen as a barcode, and
a separate program read it back from the display's memory. It found every number
in all 16 runs here, and in the 16 drawn replays below. The drawn times include
drawing the barcode. The `headless` runs had none.

Loupe booted the simulators in its slim mode. Two iOS services were also stopped
in each: `com.apple.managedappdistributiond`, which relaunched every ten seconds
in those boots, and `com.apple.diagnosticd`, which handles log messages. Each used
about one second of CPU time a run.

## Compare two setups

Every walk above chose its own presses. To time the same work somewhere else,
[record a walk and replay it](docs/api.md#replaying-a-run).
[`walks/firefox.json`](walks/firefox.json) is one of 376 presses for four
simulators, recorded on Firefox 162.1 (commit `0d5a887`, the `Fennec` scheme
built with `-O`) and iOS 27.2 on the iPhone 17e. It replaces an earlier list, so
times from that one don't compare. Add your simulators and send it:

```sh
jq '.targets = ["sim:<udid>", "sim:<udid>", "sim:<udid>", "sim:<udid>"]' walks/firefox.json |
  curl -sk -X POST https://localhost:18456/api/ext/explore/v1/runs \
    -H "Authorization: Bearer $(cat ~/Library/Caches/loupe/token)" \
    -H 'X-Loupe-Agent: me' -H 'X-Loupe-Session: walk-1' -d @-
```

Median of eight replays on the same Mac:

| Drawn | Cores left free | Time | Range | CPU time | Different screens | Missed presses |
|---|---|---|---|---|---|---|
| yes | all | 5.7 s | 5.5 to 6.3 s | 27 s | 250 | 7 to 8 |
| `headless` | all | 4.6 s | 4.4 to 5.3 s | 18 s | 254 | 0 to 7 |
| yes | 4 | 8.7 s | 8.0 to 9.3 s | 28 s | 249 | 1 to 8 |
| `headless` | 4 | 6.5 s | 6.2 to 7.5 s | 22 s | 251 | 0 to 7 |

The clock starts when every simulator has reported its first screen, so launch
and warm-up are left out, and it stops at the last step.
[Counting screens](docs/api.md#counting-screens) says what makes one different.

A replay can lose its place. Most misses above came from one settings button
that wasn't there, which took the next six presses with it. Check `missed` before
you use a time.

The list was recorded as a longer walk of 440 presses. It ends where, on average,
its replays with four cores had made 376, so the four simulators finish at about
the same time. It was picked from several recordings for few misses and many
different screens. The recording left out Firefox's top sites, news stories and
surveys, which come from the network and change, and some buttons: the address
bar, search, Google Lens, importing browser data and Edit.

## Limits

From outside:

- The tree has no view controllers and doesn't say what is a red button. Two
  screens with the same title, or with no title and the same bars, count as one.
- A view laid over the screen without being a screen of its own isn't named in the
  tree. Your `screens` can't match it, so name its buttons in `controls`.
- A touch goes to a point, chosen from a tree up to a quarter of a second old. A
  control that changes its meaning in that time gets pressed anyway.
- Lists are scrolled down, not sideways or back up.
- On iOS a web page is recognised by being a titled group with links in it. A page
  without links looks like part of the app.
- After three presses in a row that change nothing, explore takes the screen to be
  covered and starts the app again. Each of those controls gets one more try.

With the hook on iOS:

- It relies on private UIKit and SwiftUI API. A new iOS can break it; a run then
  stops and names what is missing. Developed against iOS 27.2.
- SwiftUI screens are known by their hosting controller, whose name can cover
  several screens.
- A screen counts as settled when it has not changed for 10 ms, or 4 ms in fast
  mode. If a view on it is waiting to be laid out, that is 30 ms. What the app
  does later, such as showing a result from the network, can be missed. In four
  fast walks of Firefox, 2.7% of 1,520 screens looked different a second later.
- A control that takes longer than 1.5 s to settle is reported with `timeout`
  and the walk goes on. From outside that is 5 s.
- A prompt that closes by itself just as explore declines it leaves that tap to
  the app, where it could press a button with the same words (OK, Cancel, Close,
  Not Now).

With the hook on Android:

- It uses private Android API, which a new Android can take away. A run then stops
  and names what is missing. Developed against Android 16.
- What the app does after a screen has settled can be missed, as on iOS.

Both ways:

- A control left for later that doesn't show again in enough visits is given up and
  listed in `skipped` as `not found again`. With the hook on iOS the walk doesn't
  scroll back down a list on purpose for the rows it left there, so a long list can
  end up with some of them.
- On Android a row that its list's top or bottom edge cuts off is not pressed while
  it shows less text than the whole rows around it, since the missing text may be
  what says what it does. A card cut off at the side is pressed.
- A prompt that arrives late can be recorded against the control pressed
  after the one that caused it. That control gets one more try.
- A control that was on a screen once can go away. When nothing else there is
  left to press, the walk looks for it five times where it was, or up to 30 times
  if that part of the screen is scrolled away, and then stops going back for it.
  It still presses the control if it comes into view.
- `wipe`, which needs the hook, empties the app's containers, except for the
  shaders iOS compiled for the app. The keychain survives it.
- Two runs with the same seed can differ, since the app's own timing decides
  part of the path.

## Test

```sh
go test ./...
```

The tests run the walker against a fake loupe and a fake app. `TestLive` drives
[`testapp/`](testapp), an iOS and an Android app with a blocked page, risky
buttons, prompts and a crash, on a real simulator or emulator; its comment says
how to run it.

Apache-2.0. See [LICENSE](LICENSE).
