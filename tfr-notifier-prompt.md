# TFR Notifier — Claude Code Prompt

Paste everything below the line into Claude Code.

---

Build a TFR (Temporary Flight Restriction) notification service in Go that posts to a Telegram channel, orchestrated with Temporal.

## Goal
Notify members of a Telegram channel when a TFR is issued that touches Colorado's Front Range. Post updates when it becomes active, changes, and ends. Members can react to posts but cannot post themselves.

## Data source (do NOT scrape the HTML page — it's a JS app)
- List: GET https://tfr.faa.gov/tfrapi/exportTfrList (unauthenticated JSON; fields include notam_id, type, facility, state, description, creation_date). Inspect the real response first and write Go structs from it; don't guess field names.
- Detail: GET https://tfr.faa.gov/download/detail_<id>.xml, where <id> is the NOTAM id with "/" replaced by "_" (e.g. 6/7491 -> detail_6_7491.xml). Parse the effective start/end times (UTC), altitudes, and area geometry (circles with center+radius in NM, polygons, polyarcs; coordinates may be DMS strings like "39.7N"/"104.9W" that need converting to decimal degrees).
- Human-readable link for each TFR: https://tfr.faa.gov/tfr3/?page=detail_<id>
- Save a sample list response and a few detail XMLs as test fixtures before writing parsers.

## Temporal design
1. **PollerWorkflow**: run it on a Temporal Schedule every 5 minutes (configurable, never below 5m). Its activities fetch the list, fetch details for candidate TFRs, and filter them (see Filtering). For each matching TFR, it starts a TFRLifecycleWorkflow with WorkflowID = "tfr-" + normalized NOTAM id. Use a WorkflowIDReusePolicy / conflict policy so an already-running TFR isn't started twice; this is the dedupe mechanism. Also signal running TFR workflows whose NOTAM is no longer in the list ("removed").
2. **TFRLifecycleWorkflow** (one per TFR, lives exactly as long as the TFR):
   - Activity: fetch and parse the detail XML.
   - Activity: post a "New TFR" message. Store the returned Telegram message ID in workflow state as the thread root.
   - Durable timer (workflow.NewTimer / Sleep) until the effective start, then post "TFR now ACTIVE". If it's already active, skip this.
   - Wait on a selector: a timer until expiry OR a "removed" signal (cancelled early) OR a "modified" signal. On modification, re-fetch the detail, post an update, and reset the timers. If the modified TFR no longer overlaps the region, post a final "no longer affects the Front Range" reply and complete.
   - Post "TFR ended/cancelled", then complete.
   - Handle permanent TFRs or TFRs with no end time: stay open until the removed signal arrives.
   - Use ContinueAsNew if the history could grow large (long-lived TFRs with many modifications), and carry the thread root message ID across it.
3. Workflow code must be deterministic: all HTTP, time.Now, and randomness go in activities or workflow.Now. Give activities sensible retry policies. Telegram 429s should respect retry_after.
4. Make Telegram posting idempotent (e.g. record the message ID per workflow+step) so retries don't double-post.

## Filtering
- **Default: FILTER_MODE=front_range** (geometry-based). Keep FILTER_MODE=state (state == "CO") as a simpler fallback mode.
- Define the Front Range region as a polygon in a GeoJSON config file (REGION_GEOJSON_PATH): roughly Fort Collins to Pueblo, from the foothills east to about I-25 plus a margin.
- **Overlap rule:** include a TFR if any part of any of its shapes overlaps the region, even if most of the shape is outside. A shape fully outside is excluded, even if it's close.
- **Circles are checked by distance, not by center:** compare the distance from the circle's center to the nearest point of the region (0 if the center is inside) against the radius, using proper geodesic distance in nautical miles. A circle centered outside the region whose radius reaches into it MUST be included. Don't approximate this with a center-point-in-polygon check.
- Polygons and polyarcs: use a real polygon intersection test (densify arcs into points first).
- **Cross-border TFRs:** the list's `state` field is where the TFR is filed, not everywhere it reaches, so a TFR filed in Wyoming can extend into northern Colorado. Don't pre-filter by state == "CO". Instead, fetch geometry for candidate TFRs whose state is CO or a neighboring state (WY, NE, KS, OK, NM, UT, AZ), or whose facility is ZDV (Denver ARTCC), then run the geometry check. Cache parsed details by NOTAM id so each detail XML is fetched once rather than every poll (refetch only when the list entry changes).
- Optional REGION_BUFFER_NM (default 0): expand the region by N nautical miles before the check, for "close but not touching" alerts.
- Use a well-maintained Go geo library (e.g. github.com/paulmach/orb) rather than hand-rolling the geometry.

## Telegram
- Use the Bot API directly or a maintained Go library (e.g. github.com/go-telegram/bot). The bot token and channel ID come from env vars.
- Target a Telegram **channel**: only admins (the bot) can post, and members can react. Document the setup steps in the README: create the bot with @BotFather, create the channel, add the bot as admin with post permission, enable reactions in channel settings, and get the channel ID.
- Message format (HTML parse mode): leading category emoji, TFR type, location description, NOTAM id, altitude range, and a link to the official FAA detail page.
- **Times:** show all times in Mountain Time only (America/Denver; label MDT or MST correctly for the date, e.g. "Sat Oct 3, 11:00 AM MDT"). Keep UTC internally and convert only when formatting.
  - Start: always shown. If already in effect, say "In effect now (since <time> MT)".
  - End: if known, "Expected to end: <time> MT". If there's no end time, "End time: unknown — check the official FAA page for updates."
  - If a modification changes the end time, show the new end time in the update message.
- **Emoji by category:** pick a leading emoji from the FAA `type` field plus keyword matching on the description (case-insensitive):
  - 🔥 HAZARDS where the description mentions "fire" or 14 CFR 91.137
  - 🏈 sporting events / stadiums ("stadium", "sport", "game")
  - 🚀 SPACE OPERATIONS
  - 🛡️ SECURITY or VIP
  - 🛩️ AIR SHOWS / aerial demonstrations
  - ⛔ other HAZARDS
  - ✈️ default when nothing matches
  Keep the mapping in one table-driven function with unit tests, including the default case.
- **Reply threading:** post the "New TFR" message as the root. Post every follow-up for that TFR (active, updated, ended, cancelled) as a reply to it using reply_parameters with the stored root message ID. Store the root message ID in workflow state so it survives worker restarts. If the reply fails because the root message was deleted, post the follow-up as a normal message instead of failing the workflow.
- Example messages (match this style):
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
  ```
  🔥 New TFR — Front Range
  Type: Hazards (Wildfire, 91.137)
  Where: 15 NM W of Fort Collins, CO
  Area: 5 NM radius, surface to 12,000 ft MSL
  NOTAM: 6/5678
  Status: In effect now (since Tue Sep 22, 9:40 AM MDT)
  End time: unknown — check the official FAA page for updates.
  🔗 Official FAA details
  ⚠️ Unofficial alert. Always verify at tfr.faa.gov.
  ```
  Follow-ups (as replies): "🟢 TFR now ACTIVE — …", "✏️ TFR updated — … (what changed)", "✅ TFR ended — …", "❌ TFR cancelled — Removed from the FAA list before its scheduled end."
- On startup, if no pinned disclaimer exists, post and pin this message:
  "⚠️ Unofficial, automated service. This feed may be delayed, incomplete, or wrong. Do not use it for flight planning or navigation. Always verify TFRs with official sources: https://tfr.faa.gov and a standard FAA pilot briefing (1800wxbrief.com). SkyVector (https://skyvector.com) can be used as a visual cross-check."
- Append a one-line short disclaimer and the official link to every "New TFR" notification.

## Project layout & ops
- Go modules. Suggested layout: cmd/worker, cmd/scheduler-setup, internal/faa (client+parsers), internal/geo, internal/telegram, internal/workflows, internal/activities.
- Config via env vars: TELEGRAM_BOT_TOKEN, TELEGRAM_CHANNEL_ID, TEMPORAL_HOSTPORT, TEMPORAL_NAMESPACE, POLL_INTERVAL (default 5m; do not go below 5m to stay polite to the FAA server), FILTER_MODE (default front_range), REGION_GEOJSON_PATH, REGION_BUFFER_NM (default 0).
- docker-compose with the Temporal dev server (or instructions for `temporal server start-dev`) and the worker.
- Tests: parser tests on fixtures, filter tests, and workflow tests using Temporal's testsuite with mocked activities and time skipping. Cover new → active → expired, early cancellation, modification, a duplicate poll, and an already-active TFR.
- A DRY_RUN mode that logs messages instead of posting them.
- README covering setup, running locally, and the known limitations.

## Test scenarios TODO
Build these as fixture-based tests. Make the fixtures synthetic, but follow the real FAA detail XML structure from the saved samples, and label them clearly as synthetic in a comment. Use Temporal's testsuite with time skipping for the workflow tests.

- [ ] **Fixture: wildfire TFR that just appeared**
  - Type HAZARDS, 14 CFR 91.137, e.g. "15NM W of Fort Collins, CO" (circle around ~40.60N, 105.35W, 5 NM radius, surface to 12,000 ft MSL).
  - creation_date = today, effective immediately, no end time ("until further notice").
- [ ] **Test (wildfire): parser** reads a missing end time as "permanent until removed" rather than erroring or defaulting to zero.
- [ ] **Test (wildfire): filter** includes it in both state and front_range modes.
- [ ] **Test (wildfire): message** shows "In effect now (since … MDT)" and "End time: unknown — …", with the 🔥 emoji.
- [ ] **Test (wildfire): workflow happy path**
  - Poller picks it up, and the lifecycle workflow posts "New TFR" and "Active" right away, with no wait timer.
  - The workflow stays open indefinitely (skip time forward by weeks and assert it's still running).
- [ ] **Test (wildfire): modification** — a "modified" signal with a new radius (fire grew) posts an update message as a reply to the root.
- [ ] **Test (wildfire): removal** — a "removed" signal posts "ended/cancelled" and the workflow completes.
- [ ] **Test (wildfire): duplicate polls** — polling the same list 3 times starts only one workflow and posts "New TFR" only once.

- [ ] **Fixture: pre-scheduled football game TFR**
  - Type SECURITY/SPECIAL, e.g. a game at Folsom Field, Boulder (~40.009N, 105.267W).
  - 3 NM radius, surface to 3,000 ft AGL.
  - Created 5 days before kickoff, effective 1 hour before kickoff to 1 hour after the scheduled end.
- [ ] **Test (football): time conversion** — the parser gets correct UTC times, and the message shows Mountain Time only, labeled MDT/MST correctly. Include one fixture that crosses the DST change in early November.
- [ ] **Test (football): workflow timing**
  - Posts "New TFR" immediately.
  - Posts nothing else until time skips to the effective start, then posts "Active".
  - Posts "Ended" at the expiry time.
  - Assert the order of messages and the (simulated) times they were posted.
- [ ] **Test (football): threading** — "Active" and "Ended" are sent as replies to the "New TFR" message ID, including after a simulated worker restart and after ContinueAsNew.
- [ ] **Test (football): early removal** — the TFR drops from the list before kickoff (game cancelled), so the workflow posts "cancelled" and never posts "Active".
- [ ] **Test (football): worker restart** — replay the workflow history mid-sleep and confirm there are no determinism errors or double posts.

- [ ] **Geometry tests**
  - Fully inside the Front Range: included.
  - **Partial overlap, center outside:** a circle centered just outside the region boundary whose radius reaches inside it is included.
  - Fully outside but close (e.g. 2 NM from the edge): excluded with REGION_BUFFER_NM=0, included with REGION_BUFFER_NM=5.
  - **Wyoming bleed-through:** a TFR filed with state = WY (e.g. centered near Cheyenne) whose circle crosses into northern Colorado inside the region is included in front_range mode and excluded in state mode.
  - Polygon TFR that crosses the region boundary: included.
- [ ] **Test: emoji** — wildfire fixture gets 🔥, football fixture gets 🏈, and an unknown type gets ✈️.
- [ ] **Test: threading fallback** — if the reply fails because the root message was deleted, the follow-up is posted as a normal message and the workflow keeps going.

- [ ] **Negative fixtures**
  - A TFR in a distant state (e.g. Florida): never fetched for details and never posted.
  - A Colorado TFR outside the Front Range (e.g. near Grand Junction): included in state mode, excluded in front_range mode.

## How to work
Start by fetching the real FAA list and one detail XML and saving them as fixtures. Then propose the plan and the data model before writing code. Build it incrementally: parser → geometry filter → Telegram client (formatting, emoji, threading) → workflows → schedule. Run the tests at each step.
