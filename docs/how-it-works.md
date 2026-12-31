# How it works, and its limits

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

## Where runs are kept

Explore remembers the last 20 runs until it restarts. Each is also written to
`runs/<id>.jsonl`, one step per line. That folder is in
`~/Library/Caches/loupe/ext/18456/explore/data/` when loupe installed explore,
where `loupe ext remove explore` deletes it, and in
`~/Library/Caches/loupe/explore/` when you run it from a clone.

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
- A view whose only gesture recogniser is a subclass of `UITapGestureRecognizer` is
  never pressed ([#2](https://github.com/bmcreations/explore/issues/2)).
