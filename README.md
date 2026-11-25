# TFR Notifier

Watches the FAA's Temporary Flight Restriction feed and posts to a Telegram
channel when a TFR touches Colorado's Front Range — when it's issued, when it
goes active, when it changes, and when it ends.

Written in Go, orchestrated with [Temporal](https://temporal.io). Each TFR gets
its own workflow that lives exactly as long as the restriction does.

> **Unofficial.** This is not a source of flight-planning information. Always
> verify with [tfr.faa.gov](https://tfr.faa.gov) and a standard FAA briefing.

---

> ## ⚠️ You are on the `tutorial` branch
>
> **The Temporal layer has been removed on purpose.** This branch is the
> starting point for [TUTORIAL.md](TUTORIAL.md), which walks through rebuilding
> it. The rest of this README describes the finished service and is therefore
> partly ahead of what is actually here.
>
> **Gone from this branch** — you create these as you work through the tutorial:
>
> | Missing | Rebuilt in |
> |---|---|
> | `internal/activities` | Part 1 |
> | `internal/workflows` | Parts 2, 6, 8 |
> | `cmd/worker` | Part 3 |
> | `cmd/scheduler-setup` | Part 10 |
>
> So `make run-worker`, `make schedule` and `docker compose up worker` all fail
> until you have written those. That is expected, not a broken checkout.
>
> **What does work right now:**
>
> ```bash
> go test ./...              # every remaining package passes
> go run ./cmd/tfrcheck -v   # one-shot: fetch, filter, format, print
> ```
>
> `cmd/tfrcheck` exercises the whole domain layer — FAA client, XML parser,
> geometry filter, message formatter — without any Temporal. What it cannot do
> is remember what it already announced, wait days for a start time, or survive
> a restart. Those three gaps are what the tutorial fills in.
>
> The complete implementation lives on the `tfrBase` branch:
>
> ```bash
> git show tfrBase:cmd/worker/main.go              # read one file
> git diff tfrBase -- internal/workflows           # compare your work
> git checkout tfrBase                             # switch to the finished service
> ```
>
> Design notes for the Temporal layer are in `DESIGN.md` on `tfrBase`. They give
> away the answers to Parts 8, 9 and 11, which is why they are not on this branch.

---

## Quick start

You need Go 1.22+ and either Docker or the [Temporal CLI](https://docs.temporal.io/cli).

```bash
# 1. Resolve dependencies (this writes go.sum; nothing builds until you do it)
make deps

# 2. Check it builds and the tests pass
make test

# 3. Try it without a Telegram bot — messages are logged, not posted
temporal server start-dev          # in another terminal
make schedule                      # create the 5-minute polling schedule
make dry-run                       # run the worker in DRY_RUN mode
```

`make dry-run` needs no Telegram credentials. It hits the real FAA endpoint,
runs the real geometry filter, and logs the messages it *would* have sent. That
is the fastest way to see whether your region polygon is doing what you want.

To post for real, set up Telegram (below), then:

```bash
cp env.example .env
# fill in TELEGRAM_BOT_TOKEN and TELEGRAM_CHANNEL_ID
make env-check      # confirms .env is being picked up, without printing the token
make run-worker
```

The Makefile loads `.env` itself. `go run` does not read `.env` on its own, and
docker-compose's `env_file` only applies inside the container. Note that values
in `.env` beat variables set in your shell, so `FILTER_MODE=state make dry-run`
is silently ignored if `.env` sets `FILTER_MODE`. To override, put the variable
after the target, which beats both: `make dry-run FILTER_MODE=state`.

---

## Telegram setup

The target is a **channel**, not a group: only admins can post, and members can
react. That gives you a read-only feed with reactions, which is what you want.

1. **Create the bot.** Message [@BotFather](https://t.me/BotFather), send
   `/newbot`, follow the prompts. It gives you a token like
   `123456:ABC-DEF1234ghIkl-zyx57W2v1u123ew11`. That is `TELEGRAM_BOT_TOKEN`.

2. **Create the channel.** In Telegram: *New Channel*. Public or private both
   work.

3. **Add the bot as an admin.** Channel → *Administrators* → *Add Admin* →
   search for your bot by its `@username`. It needs **Post Messages**. Grant
   **Pin Messages** too, so it can pin the standing disclaimer.

4. **Enable reactions.** Channel → *Reactions* → turn them on and pick which
   emoji members may use. Without this, members can read but not react.

5. **Get the channel ID.**
   - *Public channel:* use `@yourchannelname` directly.
   - *Private channel:* post any message, forward it to
     [@userinfobot](https://t.me/userinfobot), and read off the id. It looks
     like `-1001234567890` — keep the leading `-100`.

   Either form works as `TELEGRAM_CHANNEL_ID`.

6. **Verify.** Start the worker. On startup it checks for a pinned message and,
   finding none, posts and pins the disclaimer. If that shows up in your
   channel, everything is wired correctly.

---

## Configuration

All configuration is environment variables. See `env.example`.

| Variable | Default | Meaning |
|---|---|---|
| `TELEGRAM_BOT_TOKEN` | — | From @BotFather. Required unless `DRY_RUN=true`. |
| `TELEGRAM_CHANNEL_ID` | — | `-100…` or `@name`. Required unless `DRY_RUN=true`. |
| `TEMPORAL_HOSTPORT` | `localhost:7233` | Temporal frontend address. |
| `TEMPORAL_NAMESPACE` | `default` | Temporal namespace. |
| `TEMPORAL_TASK_QUEUE` | `tfr-notifier` | Task queue for workers and workflows. |
| `POLL_INTERVAL` | `5m` | How often to poll the FAA. **Clamped to 5m minimum.** |
| `FILTER_MODE` | `front_range` | `front_range` (geometry) or `state` (state == CO). |
| `REGION_GEOJSON_PATH` | `configs/front_range.geojson` | The region polygon. |
| `REGION_BUFFER_NM` | `0` | Include TFRs within N NM of the region. |
| `REGION_LABEL` | by mode | Headline area name. Defaults to `Front Range` in `front_range` mode, `Colorado` in `state` mode. |
| `DRY_RUN` | `false` | Log messages instead of posting them. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. |

The poll interval floor is deliberate. `tfr.faa.gov` serves this data
unauthenticated and for free; polling harder than every five minutes gains you
nothing (the FAA updates on the order of minutes) and costs them bandwidth. A
lower value is clamped up with a warning rather than honoured.

### Tuning the region

`configs/front_range.geojson` is a single polygon running from north of Fort
Collins down to south of Pueblo, and from the foothills east past I-25. Edit the
coordinates to change coverage; it is re-read when the worker starts.

`REGION_BUFFER_NM` widens the net without editing the polygon. At `5`, a TFR
whose nearest edge comes within 5 NM of the region is reported. Useful if you
want a heads-up on things that are close but not quite overlapping.

---

## How it works

```
Temporal Schedule (every 5m)
        │
        ▼
  PollerWorkflow ──► FetchAndFilterTFRs   fetch list, fetch candidate details,
        │                                  run the geometry test
        │
        ├──► EnsureLifecycleWorkflow      SignalWithStart per matching TFR
        │                                  (starts it, or signals the running one)
        │
        └──► SignalRemovedTFRs            tell workflows whose NOTAM vanished

  TFRLifecycleWorkflow  (one per TFR, id = "tfr-<notam id>")
        post "New TFR"  ──►  root message
        wait for start  ──►  post "now ACTIVE"  (reply)
        wait for end / signals:
            timer     ──►  post "ended"      (reply)
            removed   ──►  post "cancelled"  (reply)
            sync      ──►  post "updated"    (reply), reset timers, keep waiting
```

### Deduplication

The workflow id is `tfr-` plus the NOTAM id with `/` replaced by `_`, so
`6/4614` becomes `tfr-6_4614`. Starting a lifecycle goes through
`SignalWithStartWorkflow`, which starts the workflow if no run with that id is
open and delivers the signal either way. There is no window in which two polls
could both start the same workflow, and no separate "is it running?" check that
could race.

A consequence worth knowing: every poll signals every matching TFR. The
lifecycle workflow compares the incoming fingerprint against its own and treats
a match as a no-op, so "modified" is simply "a sync whose fingerprint differs".
One mechanism covers dedupe, change detection and delivery.

### Filtering, and why `state == "CO"` isn't enough

The list endpoint's `state` field is where the NOTAM was **filed**, not
everywhere the restriction reaches. A fire TFR filed in Wyoming can extend well
into northern Colorado. Filtering on `state == "CO"` would silently drop it.

So `front_range` mode fetches geometry for Colorado **and every neighbouring
state** (WY, NE, KS, OK, NM, UT, AZ) plus anything filed under ZDV (Denver
Center), then decides on the geometry. A false positive costs one HTTP request;
a false negative is a missed TFR.

The overlap rule is *any* intersection, however small:

- **Circles are tested by distance, not by centre.** The geodesic distance from
  the centre to the nearest point of the region is compared against the radius
  (0 if the centre is inside). A circle centred outside whose radius reaches in
  **is** included. A centre-point-in-polygon check would get this wrong, and
  that is exactly the wildfire-over-the-border case.
- **Polygons use a real intersection test**: any edge crossing, or either shape
  containing the other. Arcs (`CWA`/`CCA`) are densified into vertices at parse
  time.

`state` mode is the simpler fallback: it matches on the filed state alone and
never fetches geometry. Useful if the region file is missing or you want to
sanity-check what the geometry filter is excluding.

### Idempotency

Two layers, because they protect against different things:

- **Durable (the real guarantee):** the workflow records each lifecycle step's
  Telegram message id in its own state. A step already in that map is never
  requested again, and the map survives worker restarts, replays and
  ContinueAsNew. This is what prevents double-posting.
- **Best-effort:** the Telegram client keeps an in-process map from idempotency
  key to message id, which absorbs activity retries within one worker's
  lifetime. It is *not* durable — a crash mid-activity, after Telegram accepted
  the message but before the result reached the workflow, can still duplicate a
  single message. Making that airtight needs an external store keyed by
  `workflowID:step`; for a notification feed the trade wasn't worth it.

### Determinism

Workflow code calls no clocks, does no I/O and generates no randomness. It uses
`workflow.Now`, `workflow.NewTimer` and `workflow.Sleep`, so a replay reproduces
the original decisions exactly.

One case is subtler than it looks: re-checking an amended TFR's geometry. The
test itself is pure, but the region polygon is read from a file at worker start,
so an operator editing `REGION_GEOJSON_PATH` and redeploying would change the
answer — and a replay of an older history would then diverge. It therefore runs
as an activity (`CheckRegionOverlap`), which records the result in history.

---

## Message format

```
🏈 New TFR — Front Range
Type: Security / Special Event
Where: Folsom Field, Boulder, CO
Area: 3 NM radius, surface to 3,000 ft AGL
NOTAM: 6/1234
Starts: Sat Oct 3, 11:00 AM MDT
Expected to end: Sat Oct 3, 5:30 PM MDT
🔗 Official FAA details
⚠️ Unofficial alert. Always verify at tfr.faa.gov.
```

Follow-ups thread as replies to that root message: `🟢 TFR now ACTIVE`,
`✏️ TFR updated`, `✅ TFR ended`, `❌ TFR cancelled`. If the root has been
deleted, the follow-up is posted unthreaded rather than lost.

**Times are Mountain Time only**, labelled `MDT` or `MST` correctly for the
date. Everything is held in UTC internally and converted once, at formatting.
A TFR with no end time says so explicitly — it never renders as a zero date.

**Emoji** come from a single table-driven function over the FAA `type` field and
description keywords: 🔥 wildfire (91.137 or "fire"), 🏈 sports/stadium,
🚀 space operations, 🛡️ security/VIP, 🛩️ air shows, ⛔ other hazards, ✈️ default.
Order matters — the FAA files air shows and sports under one type, and a
wildfire is technically a hazard.

---

## Testing

```bash
make test        # everything
make test-race   # the cache and dedupe map are touched concurrently
make cover
```

Fixtures live in `internal/faa/testdata/`:

- `detail_6_4614.xml` is a **real** captured FAA document (only the presentation
  HTML blob is abridged). It is the anchor — if the FAA changes its schema, the
  parser tests against this file should fail first.
- `list_sample.json` is a real excerpt of the list endpoint.
- Everything else is **synthetic**, clearly marked as such in an XML comment,
  and built to the real schema. They cover the wildfire, the stadium game, the
  DST boundary, the Wyoming bleed-through, the western-slope exclusion, a
  boundary-crossing polygon, an arc, and the distant-state negative.

Workflow tests use Temporal's `testsuite` with time skipping, so a three-week
wildfire or a five-day-advance game TFR runs in milliseconds.

---

## Operating

```bash
make schedule            # create or update the polling schedule
make schedule-trigger    # poll once, right now
make schedule-delete     # remove the schedule
go run ./cmd/scheduler-setup -pause
go run ./cmd/scheduler-setup -resume
```

Inspect a running TFR at `http://localhost:8233` (Temporal UI), or query one:

```bash
temporal workflow query --workflow-id tfr-6_4614 --type tfr-state
```

---

## Known limitations

- **Telegram idempotency is best-effort across restarts.** See above. A crash in
  a specific narrow window can duplicate one message.
- **Removal detection depends on visibility.** The poller finds running
  lifecycle workflows with a `ListWorkflow` query, which is eventually
  consistent. A TFR that briefly fails to appear is signalled on the next poll,
  so the effect is a delay, not a miss.
- **"Removed from the list" is inferred, not announced.** The FAA does not
  publish cancellations; a NOTAM simply stops appearing. If the list endpoint
  returns a truncated response, TFRs could be reported cancelled in error.
- **Altitudes are reported, not interpreted.** AGL and MSL are passed through as
  the NOTAM states them. No terrain model is consulted.
- **Coordinates are treated as WGS84.** Every observed document uses
  `codeDatum=WGE`; other datums are not converted.
- **Arc direction follows the AIXM 4.5 reading** that `codeType` describes the
  segment starting at that vertex. This is documented in `detail.go` and matched
  by a fixture, but arcs are rare enough in the live feed that it has not been
  verified against many real examples.
- **One region, one channel.** No multi-tenancy.
- **The FAA feed is the single point of failure.** If it is down or malformed,
  no notifications go out. Failures are logged and retried, not alerted on.

---

## Layout

```
cmd/worker              Temporal worker: workflows + activities
cmd/scheduler-setup     creates/updates the polling Schedule
internal/config         env var loading and validation
internal/faa            FAA client, XNOTAM XML parser, coordinate parsing, cache
internal/geo            region loading, distance and overlap tests
internal/filter         FILTER_MODE, candidate selection
internal/telegram       Bot API client, message formatting, emoji table
internal/activities     all side effects + the workflow contract
internal/workflows      PollerWorkflow and TFRLifecycleWorkflow
configs/                front_range.geojson
```
