# Modes

Explore changes some of the app's behaviour while it runs, so that a walk stays in
the app and gets on with it.

## In every run

In every run, opening a URL, Face ID and passcode checks and asking for
notifications are answered "no" inside the app, and changing the app icon does
nothing. Other iOS prompts are declined through loupe, and only while iOS itself
is in front, so a button in your app that reads like a prompt's is left alone.

## Fast

`"fast": true` changes more:

- Animations finish at once and frames start without waiting for the 60 Hz
  display.
- After the warm-up, calls to UIKit's push, pop, present and dismiss methods run
  as if the app had asked for no animation, so a custom transition is skipped too.
  A subclass that runs its own without calling UIKit's method keeps it. The new
  screen is drawn without the frames on the way to it. With too few cores free, a
  screen can be replaced before iOS puts it on the display.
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

## Headless

`"headless": true`, with `fast`, also stops the app's windows from being drawn
once the warm-up is over. The simulator's screen is black from then on, and so is
a screenshot of it. Pictures the app draws with `UIGraphicsImageRenderer`, or
takes of a view, come out empty. Touches, layout and the steps feed work as
before.
