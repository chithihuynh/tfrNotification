# Design notes

Written for whoever maintains this next. The README covers what it does and how
to run it; this covers *why* it is shaped the way it is, and which decisions are
load-bearing.

---

## The data source

Two endpoints, both unauthenticated:

- `GET https://tfr.faa.gov/tfrapi/exportTfrList` — a flat JSON array. Six keys
  per entry, verbatim: `notam_id`, `type`, `facility`, `state`, `description`,
  `creation_date`. A live response carried 101 entries.
- `GET https://tfr.faa.gov/download/detail_<id>.xml` — the NOTAM detail, where
  `<id>` is the NOTAM id with `/` replaced by `_`.

The HTML page at `tfr.faa.gov` is a JavaScript app and is not scraped.

The detail document is a trimmed AIXM 4.5 dialect the FAA calls
`XNOTAM-Update`. The structure that matters:

```
XNOTAM-Update > Group > Add > Not
  ├── NotUid              txtNameAcctFac, dateIndexYear, noSeqNo, dateIssued
  ├── dateEffective       UTC, no zone suffix: "2026-09-22T19:45:00"
  ├── dateExpire          MAY BE ABSENT — see below
  ├── AffLocGroup         txtNameCity, txtNameUSState (spelled out: "VIRGINIA")
  ├── codeFacility        ARTCC, e.g. ZDV
  └── TfrNot
      ├── codeType        the CFR cite: "91.137(a)(1)", "91.141", "99.7"
      └── TFRAreaGroup    (repeated, one per area)
          ├── aseTFRArea      vertical limits + ScheduleGroup
          ├── aseShapes/Abd   PRIMITIVE geometry (Avx)
          └── abdMergedArea   FAA's own densified boundary
```

### Three things the schema gets right that are easy to get wrong

**1. `aseShapes` vs `abdMergedArea`.** Both describe the same area. `aseShapes`
holds primitives — a `CIR` vertex is a centre plus `valRadiusArc`.
`abdMergedArea` holds the FAA's pre-densified boundary, where that same circle
arrives as a 37-point polygon.

We parse `aseShapes` preferentially and fall back to `abdMergedArea` only when
no primitives exist. This is load-bearing: the circle overlap test compares a
radius against a distance, and densifying first would degrade it to a polygon
test, losing the precision that the "centre outside, radius reaches in" case
depends on.

**2. `dateExpire` may be absent entirely.** Wildfire TFRs run "until further
notice". The parser represents this as `End *time.Time == nil`, never as the
zero time. A zero time would make every consumer read the TFR as having expired
in year 1 — the workflow would fire its end timer immediately and post "ended"
seconds after posting "new". `TFR.HasEnd()` exists so no caller has to remember
the distinction, and there are tests for both the absent and the empty-element
forms.

**3. Coordinates come in several formats.** The live capture uses decimal
degrees with a hemisphere suffix (`39.04813392N`, `077.75583333W`), but the
NOTAM text in the same document uses DDMMSS (`385753N0774521W`), and other
documents use DDMM. `ParseCoord` disambiguates by counting digits before the
decimal point: 1–3 is degrees, 4–5 is DDMM, 6–7 is DDMMSS, with any fraction
belonging to the finest unit present. That single rule covers every observed
form without needing to know whether it is parsing a latitude or a longitude.

---

## Geometry

### Why circles stay circles

The requirement is: include a TFR if *any* part of any shape overlaps the
region, however small. For a circle that means comparing the radius against the
distance from the centre to the nearest point of the region (0 if the centre is
inside). Concretely, a fire TFR centred near Cheyenne, Wyoming — about 23 NM
north of the region — with a 40 NM radius reaches into northern Colorado and
must be reported. A centre-point-in-polygon check excludes it.

This is why `faa.Shape` keeps `Center`/`RadiusNM` rather than a ring, and why
the parser prefers the primitive geometry. Both tests in
`geo_test.go` (`TestOverlapCircleCenterOutsideRadiusReachesIn`,
`TestOverlapWyomingBleedThrough`) exist to keep it that way.

### Distance without a full geodesic solve

Everything is in nautical miles, via a local equirectangular projection centred
on the point being measured: one degree of latitude is 60 NM *by definition*,
one degree of longitude is `60·cos(lat)`. Over the tens of nautical miles a TFR
spans, the error is far below the precision of the source data, and it makes
point-to-segment distance an ordinary planar projection rather than an
iterative solve.

### The one hand-rolled primitive

`orb` provides types, GeoJSON parsing, point-in-polygon and geodesic distance,
but exports no segment-intersection or polygon-boolean operation. Polygon
overlap needs one, so `segmentsIntersect` is written by hand — the standard
orientation test, including the collinear cases. Pulling in a full boolean-ops
dependency for a single predicate was not worth it. It is short enough to verify
by reading and has direct tests.

Polygon-vs-region overlap is then the textbook composition: any edge crossing,
or either shape containing the other. The containment half matters — a polygon
that swallows the entire region has no edge crossing at all.

### Buffer

`REGION_BUFFER_NM` is applied as a distance threshold rather than by actually
buffering the polygon: a shape overlaps if its distance to the region is `≤`
the buffer. For circles that is `distance ≤ radius + buffer`. This is exactly
equivalent to a true geometric buffer for the overlap question, and avoids
needing a polygon offset routine.

---

## Temporal

### Why one workflow per TFR

A TFR has a lifecycle with durable waits measured in hours to weeks, and it can
be amended or cancelled at any point. That is precisely what a Temporal workflow
is for: `workflow.NewTimer` for the start and end, a selector over timers and
signals for everything else, and durable state for the thread root and the
record of what has been posted. No database, no cron reconciliation loop, no
"did I already send this?" table.

### `SignalWithStartWorkflow` is the whole dedupe mechanism

The workflow id is derived from the NOTAM id (`6/4614` → `tfr-6_4614`), so it is
the natural dedupe key. The poller does not check whether a workflow is running
and then start it — that has a race. It calls `SignalWithStartWorkflow`, which
starts the workflow if no run with that id is open and delivers the signal
either way.

The consequence is that a freshly started workflow immediately receives a sync
signal identical to its own input. Rather than special-casing that, the workflow
drains pending syncs at startup and treats any sync whose fingerprint matches
its own as a no-op. So one mechanism gives dedupe, change detection and delivery,
and the "modified" case is just "a sync whose fingerprint differs".

The fingerprint hashes start, end, CFR cite, vertical limits and geometry, with
areas and shapes sorted so that a reordering in the source XML does not read as
a modification.

### Why the poller is a Schedule, not a long-running loop

A Schedule means the cadence is operator-visible and adjustable without a
deploy, each run is independently retryable, and failures show up in the
Schedule's run history. The cost is that the poller has no memory between runs,
so detecting *removals* needs the set of currently-running lifecycle workflows.
That comes from a `ListWorkflow` visibility query.

Visibility is eventually consistent, which is acceptable here: a workflow that
briefly fails to appear is simply signalled on the next poll, five minutes
later. The reconciliation failure is also soft — it is logged and reported in
the poll output, but does not fail the poll, because matches have already been
started by that point and failing would re-run the whole thing.

### Determinism, and the one subtle case

Workflow code calls no clock, does no I/O and generates no randomness.

The non-obvious case is re-checking an amended TFR's geometry. The test is pure
— no I/O, no time — so it looks safe to run inline. It is not: the region
polygon is loaded from a file at worker start, so an operator editing
`REGION_GEOJSON_PATH` and redeploying changes the answer, and a replay of an
older history would then diverge from what actually happened. It runs as the
`CheckRegionOverlap` activity so the result is recorded in history.

An earlier draft of this had it inline behind a package-level function variable.
That is a latent non-determinism bug and was removed.

### Two counters that behave differently

`syncCount` gates when to `ContinueAsNew` and **resets** on restart.
`updateCount` numbers the per-amendment idempotency keys
(`updated-1`, `updated-2`, …) and **never** resets — it is carried across
`ContinueAsNew`. If it reset, run N+1 would mint `updated-1` again, find it
already in `postedSteps`, and silently suppress a real amendment.

### Idempotency: two layers, different guarantees

The **durable** guarantee is workflow state: `postedSteps` maps each lifecycle
step to the Telegram message id it produced. A step already in that map is never
requested again. It survives restarts, replays and `ContinueAsNew`.

The **best-effort** layer is an in-process map in the Telegram client, which
absorbs activity retries within one worker's lifetime. It is not durable, and
the README says so plainly: a crash after Telegram accepted a message but before
the result reached the workflow can duplicate that one message. Closing that
needs an external store keyed by `workflowID:step`. For a notification feed, a
rare duplicate is a much smaller problem than the operational cost of another
stateful dependency.

---

## Things deliberately not done

- **No database.** Workflow state is the state. Adding one would mean two
  sources of truth to keep consistent.
- **No `github.com/go-telegram/bot`.** The Bot API surface used here is three
  methods (`sendMessage`, `getChat`, `pinChatMessage`). Calling them with
  `net/http` is less code than configuring a library, and it makes the 429
  `retry_after` handling explicit rather than hidden.
- **No concurrent fan-out in the poller.** A poll handles a handful of TFRs;
  sequential execution keeps histories small and obviously deterministic. If the
  Front Range ever sees dozens of simultaneous TFRs, `poller.go` is the place to
  add futures, and the comment there says so.
- **No terrain model.** AGL and MSL are passed through as the NOTAM states them.

---

## Where to be careful when changing things

- **Workflow type names and signal names are wire format.** They are recorded in
  running histories. `internal/activities/contract.go` says this; renaming one
  orphans every running execution.
- **`faa.Shape` is serialised into signals and workflow inputs.** Changing its
  JSON shape breaks in-flight workflows.
- **The arc convention is an assumption.** AIXM 4.5 says an `Avx`'s `codeType`
  describes the segment *starting* at that vertex, and that is what
  `shapesFromAvx` implements. Arcs are rare in the live feed, so this has not
  been checked against many real examples. If arc-shaped TFRs ever look wrong,
  start here.
- **`detail_6_4614.xml` is the real captured document.** Keep it that way. It is
  the only test that would catch an FAA schema change.
