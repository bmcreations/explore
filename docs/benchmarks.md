# Benchmarks

These time explore itself, on one app and one Mac. How fast it goes through yours
depends on how long its screens take to settle. All of them are on iOS; there are none
for Android yet.

## Walks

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
| yes | all | 5.7 s | 5.5 to 6.3 s | 27 s | 250 | 7 to 8 |
| `headless` | all | 4.6 s | 4.4 to 5.3 s | 18 s | 254 | 0 to 7 |
| yes | 4 | 8.7 s | 8.0 to 9.3 s | 28 s | 249 | 1 to 8 |
| `headless` | 4 | 6.5 s | 6.2 to 7.5 s | 22 s | 251 | 0 to 7 |

The clock starts when every simulator has reported its first screen, so launch
and warm-up are left out, and it stops at the last step.
[Counting screens](api.md#counting-screens) says what makes one different.

A replay can lose its place. Most misses above came from one settings button
that wasn't there, which took the next six presses with it. Check `missed` before
you use a time.

The list was recorded as a longer walk of 440 presses. It ends where, on average,
its replays with four cores had made 376, so the four simulators finish at about
the same time. It was picked from several recordings for few misses and many
different screens. The recording left out Firefox's top sites, news stories and
surveys, which come from the network and change, and some buttons: the address
bar, search, Google Lens, importing browser data and Edit.
