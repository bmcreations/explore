# How it works, and its limits

The Go program chooses what to press and decides when to stop. It reaches a device
only through loupe's HTTP API and, with the hook, the connection its library opens
back to it.

- **From outside** it reads the accessibility tree and sends touches through loupe. It
  has to ask again to see whether a screen has settled.
- **With the hook** a library in the app sends what is on screen, makes the press as a
  touch event, and sees when a transition ends. That is what makes it quick.
  - `ios/` is Objective-C, loaded with `DYLD_INSERT_LIBRARIES`. It lists what a
    finger could press itself, and also sees SwiftUI updates end.
  - `android/` is Java, started by a JVMTI agent, which Android allows only in a
    debuggable build. It sends the same tree that loupe reads, so an app has the
    same screens and controls with the hook and without. It covers views and
    Compose.

[Modes](modes.md) compares the two.

## Who has the device

A press by the library never passes loupe's own check on who may drive a
device, so explore makes that check itself, four times a second, in every run. A run
stops when the claim is released or changes hands, the device is marked hands off, loupe
reports an error, or a person touched it in the last two seconds. It never keeps
a released claim: loupe can't renew only if a claim is still held, so a release
that lands in the middle of a check can bring the claim back for a moment before
explore drops it.

With the hook a press can still land in the quarter second between two checks;
from outside loupe refuses it. When loupe is slow to answer, no press goes out once
the last good check is a second old.

## Where runs are kept

Explore remembers the last 20 runs until it restarts. Each is also written to
`runs/<id>.jsonl`, one step per line. That folder is in
`~/Library/Caches/loupe/ext/18456/explore/data/` when loupe installed explore,
where `loupe ext remove explore` deletes it, and in
`~/Library/Caches/loupe/explore/` when you run it from a clone.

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
- A view whose only gesture recogniser is a subclass of `UITapGestureRecognizer` is
  never pressed ([#2](https://github.com/bmcreations/explore/issues/2)).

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
- `wipe`, which needs the hook on iOS, empties the app's containers, except for the
  shaders iOS compiled for the app. The keychain survives it.
- Two runs with the same seed can differ, since the app's own timing decides
  part of the path.
