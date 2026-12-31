# Benchmarks

These time explore itself, on one app and one Mac. How fast it goes through yours
depends on how long its screens take to settle.

## Walks

On an 18-core M5 Pro, median of eight runs of about 380 steps through Firefox:

| Simulators | Drawn | Cores left free | Time | Range | CPU time | Cores used, on average |
|---|---|---|---|---|---|---|
| 4 | yes | all | 5.6 s | 5.2 to 5.9 s | 34 s | 6.1 |
| 4 | `headless` | all | 4.4 s | 3.9 to 4.8 s | 20 s | 4.4 |
| 3 | `headless` | all | 5.6 s | 5.1 to 5.8 s | 18 s | 3.1 |
| 2 | `headless` | all | 7.6 s | 7.1 to 8.4 s | 15 s | 2.0 |
| 4 | `headless` | 4 | 6.4 s | 5.2 to 7.5 s | 22 s | 3.5 |
| 3 | `headless` | 4 | 7.4 s | 6.7 to 7.6 s | 21 s | 2.9 |
| 4 | yes | 4 | 8.2 s | 7.4 to 9.7 s | 27 s | 3.3 |

CPU time covers everything running in the simulators, loupe and explore. For the
last three rows, 14 high-priority threads kept 14 of the 18 cores busy. The other
four were for the whole Mac, and its other work took about one of them.

"Drawn" means the app's windows were showing, not that every screen reached the
display. In ten recorded replays of the list below with all cores free, 95 to 98%
of the steps did. In three with four cores free, 29 to 31% did: the app went
through every step, but iOS skipped most of the drawing. Don't compare a drawn
time with four cores to one from a tool that shows every screen.

Loupe booted the simulators in its slim mode. Two iOS services were also stopped
in each: `com.apple.managedappdistributiond`, which relaunched every ten seconds
in those boots, and `com.apple.diagnosticd`, which handles log messages. Each used
about one second of CPU time a run.

## Compare two setups

Every walk above chose its own presses. To time the same work somewhere else,
[record a walk and replay it](api.md#replaying-a-run).
[`walks/firefox.json`](../walks/firefox.json) is one of 376 presses for four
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
| yes | all | 5.8 s | 5.6 to 6.7 s | 34 s | 250 | 1 to 8 |
| `headless` | all | 4.8 s | 4.7 to 5.0 s | 21 s | 254 | 0 to 1 |
| yes | 4 | 8.6 s | 8.3 to 9.3 s | 29 s | 248 | 0 to 37 |
| `headless` | 4 | 7.1 s | 6.8 to 7.6 s | 24 s | 250 | 0 to 7 |

The clock starts when every simulator has reported its first screen, so launch
and warm-up are left out, and it stops at the last step.
[Counting screens](api.md#counting-screens) says what makes one different.

A replay can lose its place. Most misses above came from one settings button
that wasn't there, which took the next six presses with it. One of the drawn runs
with four cores lost 37 presses and took 8.5 s; the other seven lost 8 or fewer
and took 8.3 to 9.3 s. Check `missed` before you use a time.

The list was recorded as a longer walk of 440 presses. It ends where, on average,
its replays with four cores had made 376, so the four simulators finish at about
the same time. It was picked from several recordings for few misses and many
different screens. The recording left out Firefox's top sites, news stories and
surveys, which come from the network and change, and some buttons: the address
bar, search, Google Lens, importing browser data and Edit.
