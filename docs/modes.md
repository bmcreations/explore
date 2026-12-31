# Modes

## From outside, or with the hook

Explore can reach the app in two ways.

**From outside**, the default. It reads the accessibility tree and sends touches, both
through loupe. Nothing is loaded into the app, so any build works, and links,
permissions and animations behave as they do for a person.

**With the hook**, `"hook": true`. Loupe loads a small library into the app at launch,
so the app needs no code change. The library makes the press inside the app and sees
when a transition ends, so there is no fixed wait after a press.

| | From outside | With the hook |
|---|---|---|
| Apps | any build | any build on iOS, debuggable ones on Android |
| Median press in the test app | 0.8 s on iOS, 0.9 s on Android | 0.45 s on iOS, or 0.02 s with `fast`; 0.23 s on Android |
| Knows a screen by | its title, or the identifiers in its bars; on Android also its activity | its view controller on iOS; the same as from outside on Android |
| Blocks screens by, in the [app file](app-file.md) | `screens` | `controllers` on iOS, `screens` on Android |
| Opening a URL | happens | answered "no" inside the app |
| Face ID | happens | answered "no" inside the app |
| `fast`, `headless`, `wipe` | no | on iOS |

On Android the hook also takes the SDK's build-tools and NDK, and a JDK. On iOS it is
written for UIKit and SwiftUI, on iOS 17 or later, and not tested with React Native,
Flutter or game engines.

Until 31 December 2026 every run used the hook. A request written before then needs
`"hook": true` to do what it did.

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

## Fast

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
keyboard layout, web content, sharing or file coordination. Leave it off to look for
bugs, and use it to map an app.

## Headless

`"headless": true`, with `fast`, also stops the app's windows from being drawn
once the warm-up is over. The simulator's screen is black from then on, and so is
a screenshot of it. Pictures the app draws with `UIGraphicsImageRenderer`, or
takes of a view, come out empty. Touches, layout and the steps feed work as
before.
