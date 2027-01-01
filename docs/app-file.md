# Protect your app

Explore presses whatever it finds, so it won't start until you have said what it
must leave alone. In the app's repo, write `.loupe/explore.json`:

```json
{
  "packages": ["com.example.app", "com.example.app.debug"],
  "screens": ["Checkout", "Delete account"],
  "controllers": ["Checkout", "DeleteAccount"],
  "controls": ["placeOrderButton"],
  "appGroups": ["group.com.example.app"]
}
```

| Field | What it does | An entry matches |
|---|---|---|
| `packages` | The apps the file is for. Needed in a repo. | The exact bundle ID or Android package. |
| `screens` | Nothing is pressed on these screens. For every run on Android, and runs [from outside](modes.md#from-outside-or-with-the-hook) on iOS. | A screen with it in the title or a heading, or in the identifier of anything on it but a control. On Android also in the class name of the activity, or with the hook of a fragment. |
| `controllers` | The same, for a run with the hook on iOS. | Any view controller whose class name contains it. |
| `controls` | These are never pressed. | A control when its class name, text or accessibility identifier, or that of anything inside it, contains it. |
| `appGroups` | `wipe` empties these containers along with the app's own. | The exact group. |
| `idleQueues` | These dispatch queues never run in [fast mode](modes.md#fast). | A queue whose label starts with it. |

A run needs whichever of `screens` and `controllers` it goes by, in every file it reads,
and is refused without it. Write `[]` if there are none, and both if you use both kinds
of run.

Name a queue in `idleQueues` only if nothing waits for its work, such as one that writes
a log file: the app hangs if it waits on one.

Matching is case sensitive. When a blocked screen appears, explore leaves it, and
doesn't press the control that led there again.

## Where to put it

| Place | When explore reads it |
|---|---|
| `.loupe/explore.json` in the app's repo | For a run started with `loupe ext call` in the repo or a folder inside it, or one that names the repo in `project`. |
| `~/Library/Application Support/loupe/explore/apps/<bundle id or package>.json` | For every run of that app on this Mac. The name says which app, so it needs no `packages`. |
| [`apps/`](../apps) in explore | For every run. These ship with explore. |

Keep it in the repo so that it is reviewed with the code and your team shares it.
Explore looks in the folder first and then in each one above it, up to the top of the
repo, and uses the nearest that lists the app. A repo with several apps can keep one
`.loupe/explore.json` in each app's folder.

To start a run from somewhere else, name the repo:

```sh
loupe ext call explore v1/runs -method POST \
  -body '{"target":"sim:<udid>","package":"com.example.app","project":"/path/to/repo"}'
```

A `project` whose file is missing or doesn't list the app is refused. Over MCP and
plain HTTP, always send `project` as a full path, since loupe doesn't know which
folder you are in.

Files from all three places are merged, so one can add to another and can't loosen it.
**If the app has a file in more than one place, a run that misses the repo's still
starts, with fewer blocks.** Check `appFiles` in the run's status, which lists the
files it read.

Files in `~/Library/Caches/loupe/explore/apps/`, where explore first kept them, are
still read. Move them, because macOS may empty that folder.

## What to block

Block anything that spends money, sends something to another person, deletes data
or changes an account, even on a test account. Then block what would end a run
early or waste it, such as signing out or a screen that opens the camera.

## Finding the names

For `screens`, use the title you see at the top. A screen without one needs the
accessibility identifier of something on it that isn't a control, or on Android the name
of its activity. A view laid over a screen without being one itself can't be matched, so
name its buttons in `controls`.

For `controllers`:

- **UIKit:** the class name of the view controller. `Checkout` covers
  `CheckoutViewController`.
- **SwiftUI:** the screen's hosting controller, whose class name usually contains
  the name of the view it was made with. `Checkout` covers a host of
  `CheckoutView`. A screen pushed inside one `NavigationStack` can share its host
  with others, so block the button that leads to it with `controls`.

You can also read them from a run. Each [step](api.md#steps) has the `controller` it
ended on, which is what that kind of run knows the screen by, and the control it pressed.
Make a short run, read those, and add to the file.

## What explore avoids by itself

- Controls whose text or identifier contains a risky word: delete, remove, erase,
  wipe, clear, reset, deactivate, log out, sign out, pay, send, buy, purchase,
  check out, order, donate, tip, subscribe, withdraw, transfer or publish.
- Controls with too much text to read whole.
- Any button but Cancel and the like on an alert whose message has a risky word.
- Switches, and rows that flip the switch or option button in them, unless you set
  `switches`.
- With the hook on iOS, buttons drawn in red. Elsewhere a red button looks like any
  other, so in an alert explore presses only what backs out, such as Cancel, or an only
  button. It also leaves links, web pages and text fields alone.

The word list is English only and can't know that a button saying "Confirm" costs
money. Your file is the real guard. Explore can't tell a debug build from any other.

A run's `skipped` lists every control it left alone and why.
