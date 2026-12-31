# Protect your app

Explore presses whatever it finds, so it won't start until you have said what it
must leave alone. Write
`~/Library/Application Support/loupe/explore/apps/<bundle id>.json`:

```json
{
  "controllers": ["Checkout", "DeleteAccount"],
  "controls": ["placeOrderButton"],
  "appGroups": ["group.com.example.app"]
}
```

| Field | What it does | An entry matches |
|---|---|---|
| `controllers` | Nothing is pressed on these screens. Required; `[]` means there are none. | Any view controller whose class name contains it. |
| `controls` | These are never pressed. | A control when its class name, text or accessibility identifier, or that of anything inside it, contains it. |
| `appGroups` | `wipe` empties these containers along with the app's own. | The exact group. |

Matching is case sensitive. When a blocked screen appears, explore goes back to the
app's first screen, relaunching if that isn't enough, and doesn't press the
control that led there again.

## What to block

Block anything that spends money, sends something to another person, deletes data
or changes an account, even on a test account. Then block what would end a run
early or waste it, such as signing out or a screen that opens the camera.

## Finding the names

- **UIKit:** the class name of the view controller. `Checkout` covers
  `CheckoutViewController`.
- **SwiftUI:** the screen's hosting controller, whose class name usually contains
  the name of the view it was made with. `Checkout` covers a host of
  `CheckoutView`. A screen pushed inside one `NavigationStack` can share its host
  with others, so block the button that leads to it with `controls`.
- **From a run:** each [step](api.md#steps) has the `controller` it ended on and the
  control it pressed. Make a short run, read those, and add to the file.

## What explore avoids by itself

- Controls whose text or identifier contains a risky word: delete, remove, erase,
  wipe, clear, reset, deactivate, log out, sign out, pay, send, buy, purchase,
  check out, order, donate, tip, subscribe, withdraw, transfer or publish.
- Controls with too much text to read whole, and buttons iOS draws in red.
- Any button but Cancel and the like on an alert whose message has a risky word.
- Switches, unless you set `switches`.

The word list is English only and can't know that a button saying "Confirm" costs
money. Your file is the real guard. Explore can't tell a debug build from any other.

A run's `skipped` lists every control it left alone and why.

## Files that ship with explore

Files in [`apps/`](../apps) are merged with yours, so your file can add to one and
can't loosen it.

## Keep it with your app

To review the file with your code and share it with your team, keep it in the app's
repo and link to it. From the repo:

```sh
dir="$HOME/Library/Application Support/loupe/explore/apps"
mkdir -p "$dir" && ln -s "$PWD/explore.json" "$dir/com.example.app.json"
```

Files in `~/Library/Caches/loupe/explore/apps/`, where explore first kept them, are
still read. Move them, because macOS may empty that folder.
