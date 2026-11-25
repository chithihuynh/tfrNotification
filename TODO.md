# TODO

Things flagged while working through `TUTORIAL.md` that are not done yet.
Tick with an `x` as you go.

---

## Concepts to revisit

Not code to change — things to come back to and check you can explain without
looking them up.

- [ ] **Idempotency, end to end** — Part 7

  Work through the whole path once more when the service is finished. The test
  is whether you can answer these without re-reading:

  1. Why is an activity **at-least-once** rather than exactly-once? Name the two
     network legs and say what is true of the world after each one fails.
     ([`internal/telegram/client.go:294`](internal/telegram/client.go#L294) is leg 1;
     `RespondActivityTaskCompleted` is leg 2.)
  2. There are **two defences**. For each: where does it live, what does it
     stop, and does it survive a worker restart?
     ([`postedSteps`](internal/workflows/lifecycle.go#L67) and
     [`client.sent`](internal/telegram/client.go#L75))
  3. Why can the durable map in workflow state **not** stop a Temporal retry?
     (Hint: how many `ActivityTaskScheduled` events does one `ExecuteActivity`
     produce, no matter how many attempts it takes?)
  4. Why does replay rebuild `postedSteps` correctly even though it is ordinary
     Go memory? What would break it?
  5. Why is the key **workflow id** and not **run id**? Which Part 11 operation
     makes the difference, and what else creates a new run?
  6. Why does `StepUpdated` need a qualifier when the other five steps do not —
     and why a **counter** rather than the content fingerprint?
     ([`postKey`](internal/workflows/lifecycle.go#L286))
  7. Why can a message id never appear in an idempotency key?
  8. Name the **gap neither defence closes**, and say why it was left open.

  The two bugs found while building this both had the same shape — a key that
  was not specific enough, failing silently as a message that never appeared:

  | key too coarse | what gets swallowed |
  |---|---|
  | `"updated"` | every amendment after the first |
  | `"ended"` (no workflow id) | every TFR's ending after the first |
  | `"updated:<fingerprint>"` | an amendment that reverts to an earlier state |

  Worth being able to state the general rule: a key must be exactly as specific
  as the thing it names. Coarser loses real events; finer (a timestamp, a random
  id, anything from outside workflow state) loses the deduplication itself.

- [ ] **What the removal guards actually catch** — Part 8

  Half-understood. The pieces are `filter.Apply`, `FetchAndFilterOutput`'s three
  fields, and the `switch` at the top of `ReconcileRemovals`. Come back and work
  out which bad inputs each one stops, and which get through.

  **First, get the three quantities straight.** They are not the same set, and
  the guards depend on how they nest:

  | field | is | size on a real poll |
  |---|---|---|
  | `ListSize` | every entry the FAA returned, before any filtering | ~95 |
  | `SeenIDs` | the NOTAM id of every entry, **matched or not** | ~95 |
  | `Matches` | only the TFRs overlapping the region | ~0–12 |

  `running lifecycle workflows ⊆ Matches ⊆ SeenIDs`, and `len(SeenIDs) ==
  ListSize`. Every guard is a consequence of that nesting, so if the nesting
  ever stops holding, the guards stop meaning anything.

  **Then work out, for each bad input, which guard catches it:**

  | what went wrong | caught by | ? |
  |---|---|---|
  | fetch errors for 2 min | the hard `return nil, err` in the poller | yes |
  | FAA returns `[]` | `ListSize == 0` | yes |
  | FAA returns 3 of 95, tracking 12 | `ListSize < len(running)` | yes |
  | FAA returns 3 of 95, tracking 2 | nothing | **no** |
  | your filter matches nothing | nothing is needed — `SeenIDs` is unfiltered | yes |
  | `SeenIDs` accidentally built from matches only | nothing | **no** |
  | visibility lists a workflow that just closed | the soft error per signal | yes |
  | visibility omits a workflow that just started | not reconciled this round | yes |

  The last row is the one to be sure about: missing from the *list* is safe,
  missing from the *feed* is what triggers a cancellation. Those are different
  absences and it is easy to conflate them.

  **The two rows marked no are worth sitting with.** Both are "the nesting
  broke" — a feed that under-reports, or a `SeenIDs` that stopped being
  unfiltered. Neither is detectable without memory of a previous poll, which a
  Schedule-driven poller does not have. Possible answers to weigh when you get
  there:

  - a minimum absolute list size, since the national TFR list is never tiny
  - require two consecutive polls to agree before cancelling anything
  - a Temporal search attribute recording the last-seen time per workflow, so
    "absent" becomes "absent for 30 minutes"

  **The questions to be able to answer:**

  - Why is `SeenIDs` every id rather than just the matches? What breaks if it
    is narrowed, and would any test currently catch that?
  - Why is a failed fetch hard but a failed reconcile soft?
  - Why does `ReconcileRemovals` return `Skipped` rather than an error?
  - What is the asymmetry being traded, in one sentence?

  Related: [[idempotency-end-to-end]] — both parts come down to the same habit
  of asking which direction an error points before deciding how to handle it.

- [ ] **The redundant sync signal** — Part 8

  Half-understood. **Observed once, on 2026-11-03**, against the dev server in
  `FILTER_MODE=state` with the live Pagosa Springs TFR 6/4198. The trace below
  is what it looks like; come back and make sure you can narrate it.

  ```
  INFO   waiting for the TFR to end    duration 96h57m35s
  DEBUG  NewTimer           TimerID 12 Duration 96h57m35s
  DEBUG  RequestCancelTimer TimerID 12
  DEBUG  sync carries no change        notam_id 6/4198
  INFO   waiting for the TFR to end    duration 96h57m35s
  DEBUG  NewTimer           TimerID 14 Duration 96h57m35s
  ```

  That is Part 6's loop turning over once, for nothing:

  1. `wait()` armed timer **12** for the end time, four days out.
  2. The startup sync arrived; the selector took the sync branch.
  3. `cancelTimer()` released timer 12 — the `defer` in `wait()` doing its job.
  4. The fingerprint matched, so `waitContinue`. Nothing posted.
  5. The loop went round, `wait()` ran again, armed timer **14** —
     *the same duration*.

  **Two timers created and one cancelled, to end up exactly where it started.**
  That is the whole price of a redundant sync: a few history events, no
  message. Cheap, and it happens on every poll for every tracked TFR.

  It also shows why the wait had to become rebuildable. Had that sync carried a
  real amendment, step 5 would have armed a timer for a *different* duration.
  The machinery that looks wasteful here is the same machinery that makes an
  amendment take effect.

  One more thing the same run showed — the announcement came out **before** the
  sync was read:

  ```
  INFO  announced TFR ... before_start false
  DEBUG sync carries no change
  ```

  So `drainSyncs` would have changed nothing: the pending snapshot was identical
  to the input. It is insurance for the slow-worker case, not something that
  fires every time.

  `SignalWithStartWorkflow` always delivers its signal — there is no "only if
  you started it" mode. So a workflow it starts receives a sync carrying the
  same snapshot it was just handed as input:

  ```go
  SignalWithStartWorkflow(ctx, "tfr-6_5408",
      SignalSync, snap,                 // delivered either way
      opts, LifecycleWorkflowType,
      LifecycleInput{Snapshot: snap},   // only used if it starts one
  )
  ```

  And it is not only at startup. Every poll signals every matching TFR, so
  roughly `12 TFRs × every 5 min × forever` syncs carry nothing new, against a
  handful of real amendments in a TFR's whole life.

  **What to do when you get there:**

  Step 1 is done — that is the trace above. Two left.

  1. ~~Run the worker with `DRY_RUN=true` and find the startup sync and the
     `"sync carries no change"` line that swallows it.~~ Done 2026-11-03.
  2. `temporal workflow show --workflow-id tfr-<id>` and count the
     `WorkflowExecutionSignaled` events against the `ActivityTaskScheduled`
     ones. That ratio is the cost.
  3. Comment out the fingerprint guard in `wait()` and watch "✏️ TFR updated"
     arrive every five minutes. Then put it back. Same break-it-on-purpose move
     as the reverted-amendment test.

  To reproduce the setup: `temporal server start-dev`, then
  `FILTER_MODE=state DRY_RUN=true go run ./cmd/worker`, then
  `temporal workflow start --task-queue tfr-notifier --type TFRPollerWorkflow
  --workflow-id poll-manual-1`. Run it twice — the second poll is the one where
  the lifecycle workflow already exists, so the sync has somewhere to land.

  **The questions to be able to answer:**

  - Why can the poller not just skip the signal when it knows it started the
    workflow? (What does it actually know, and when?)
    See [[the check-then-act race]] — the answer is the same shape.
  - Which is fresher, `in.Snapshot` or the pending sync, if two polls land in
    quick succession?
  - What does `drainSyncs` buy over letting the guard handle each one in turn?
  - Why is `TestWaitSyncIdenticalFingerprint` testing the most-travelled path
    in the service rather than an edge case?

  Related: [[idempotency-end-to-end]] above — both are about an operation that
  may legitimately happen twice, and about the difference between detecting
  sameness and naming an occurrence.

- [ ] **Versioning a change for runs already in flight** — Part 11

  Not covered by the tutorial's twelve parts. Flagged in Part 11, Piece 5e.

  Part 11's continue-as-new gate is a **new branch in workflow code**. A run that
  started before the deploy, and already has 500+ syncs (or a history where the
  server's hint was already `true`), replays with the new code. The new code
  reaches the limit at a point where the history says the run carried on. That
  is the Part 9 trap again: a nondeterminism error, and a workflow that is
  **stuck** retrying rather than failed.

  On the in-memory dev server the answer was "terminate the old lifecycle
  runs". In production that would re-announce every tracked TFR. Temporal's
  real tool is `workflow.GetVersion`
  ([`workflow/workflow.go:468`](/home/chi/go/pkg/mod/go.temporal.io/sdk@v1.29.1/workflow/workflow.go#L468)).
  It records a marker in history, so old runs replay down the old path and new
  runs take the new one.

  **What to do when you get there:**

  1. Reproduce it first. Run a lifecycle workflow on the pre-Part-11 code
     (`git stash` or a branch), send it more syncs than the limit (lower
     `continueAsNewAfterSyncs` temporarily), then start the new worker and watch
     the workflow task fail in `temporal workflow show`.
  2. Catch the same failure in a test: save that history with
     `temporal workflow show --output json` and replay it against the new code
     with `worker.NewWorkflowReplayer`
     ([`worker/worker.go:259`](/home/chi/go/pkg/mod/go.temporal.io/sdk@v1.29.1/worker/worker.go#L259)).
     Overlaps with Part 12.
  3. Wrap the gate in `track()` with `GetVersion` and check that the replay
     test now passes.

  **The questions to be able to answer:**

  - Which runs are at risk from this deploy, and which are always safe? Why
    does the answer depend on what the history contains, not on when the code
    changed?
  - Why does the failure leave the workflow stuck rather than failed? (Look at
    `WorkerOptions.WorkflowPanicPolicy` and its default,
    [`internal/worker.go:273`](/home/chi/go/pkg/mod/go.temporal.io/sdk@v1.29.1/internal/worker.go#L273).)
  - An old run pinned to the old path never continues. What happens to it
    eventually, and does that bring back the problem Part 11 solved?
  - Could you gate on `workflow.GetInfo(ctx).WorkflowStartTime` against a
    deploy date instead? Is that replay-safe? What does `GetVersion` do that it
    cannot?

  Related: [[the determinism trap]] (Part 9). Same rule, a different way to
  break it. There the code read worker-local state; here the code itself
  changed.

---

## Worth thinking about

- [x] **WAIT 1 ignores amendments** — `internal/workflows/lifecycle.go`

  The start wait (`startSel`) has branches for the start timer and `removedCh`,
  but **not `syncCh`**. So a `tfr-sync` signal arriving before the TFR starts
  sits in the mailbox until the workflow reaches WAIT 2.

  Seen in the log of `TestWaitSyncIdenticalFingerprint`: the signal was sent at
  simulated t=48h and not read until t=120h, after ACTIVE had already been
  posted.

  ```
  t=48h      Auto fire timer TimerID 0    ← the signal was sent
  t=120h     TFR became active
             sync carries no change        ← only read here, 72h later
  ```

  Harmless for an identical sync. Not harmless for an amendment that moves the
  **start time**: WAIT 1 fires on the original timer and posts
  "🟢 TFR now ACTIVE" days early, because it never learned the kickoff moved.

  Same shape as the Part 5 bug where `workflow.Sleep` ignored signals, one level
  up. Nothing in Parts 7–12 addresses it — this is a gap in the tutorial, not
  deliberate staging.

  **The fix**, now that `wait()` exists, replaces the whole WAIT 1 block —
  `startSel`, both flags, the early-return cancellation post:

  ```go
  for s.snapshot.TFR.Start.After(workflow.Now(ctx)) {
      result, err := s.wait(s.snapshot.TFR.Start)
      if err != nil {
          return err
      }
      if result == waitDone {
          return nil          // cancelled before it started
      }
      if result == waitTimer {
          break               // the start arrived
      }
      // waitContinue: an amendment may have MOVED the start time, so re-test
      // the loop condition rather than assuming we are now active.
  }
  // post ACTIVE
  ```

  One wait, two loops, three branches throughout. That is what the reference
  implementation does — see `git show tfrBase:internal/workflows/lifecycle.go`.

  One wrinkle: `wait()` logs `"waiting for the TFR to end"`, which is wrong when
  it is waiting for a start. Parameterise the message, or make it neutral.

  A test worth adding alongside it: amend the start time while pending, and
  assert ACTIVE is posted at the **new** start, not the original.

  **Done in Part 12**, test first: `TestLifecyclePostponedStart` failed on the
  old code (ACTIVE a day early, UPDATED three days late), then passed once the
  start-wait became the `wait()` loop above. The log wrinkle is fixed too:
  `wait()` takes a `waitingFor` of `"start"` or `"end"`. Also seen live in Part
  11 before the fix: `tfr-6_8989`, not yet started, had every sync sitting
  unread.

- [ ] **The start-wait has no hand-over** — `internal/workflows/lifecycle.go`

  Part 11's gate, `readyToContinue`, is only asked inside `track()`. Since the
  WAIT 1 fix, the start-wait reads every sync too, at about 6 events each (the
  start timer is cancelled and re-armed). So a TFR announced **about 30 days**
  before its start would reach the 51,200-event cap before it ever started.
  (Before the fix it was about 44 days: the signals were still written to
  history, just never read.)

  Left deliberately in Part 12 (Option A), because the fix reaches further than
  it looks. The start-wait would need its own gate, and the continued-run branch
  would then have to go back into the start-wait when the start is still in the
  future, instead of straight to `track()`. That reopens Part 11's resume logic.
  `postedSteps` already makes reaching ACTIVE a second time safe.

  A test worth writing first: a TFR announced well ahead, with
  `env.SetContinueAsNewSuggested(true)` during the start-wait. Assert that the
  run hands over, and that the continued run still posts ACTIVE at the start,
  exactly once.


- [ ] **Burn `iota` 0 in `waitResult`** — `internal/workflows/lifecycle.go`

  `iota` starts at 0, and 0 is `int`'s zero value. So any path that returns a
  `waitResult` without setting it — a bare `return`, a forgotten branch, a
  zero-valued struct field — hands back `waitTimer`, and the caller posts a
  false "TFR ended".

  Of the three outcomes that is the worst default. "Keep waiting" would be
  harmless and "we are finished" would merely be quiet; "the deadline arrived"
  lies to subscribers *and* completes the workflow, so nothing is left alive to
  correct it.

  ```go
  const (
      _ waitResult = iota   // 0 unused
      waitTimer             // 1
      waitContinue          // 2
      waitDone              // 3
  )
  ```

  The `_` line still counts toward `iota`, which is what shifts the rest. An
  accidental zero then matches no `case`, so a `switch` without a `default`
  takes no branch rather than silently choosing the dangerous one.

- [ ] **Decide where the activity/workflow name constants live**

  They are currently in `cmd/worker/main.go`, which no test or other package can
  import — so nothing can assert that the workflow's `"PostMessage"` string and
  the worker's registration agree. Part 8 moves them to
  `internal/activities/contract.go`, which also resolves the import cycle
  between `workflows` and `activities`. Fine to leave until then.

---

## Naming

- [ ] **`SeedIDs` → `SeenIDs`** — `internal/activities/activities.go:50, 69`

  Semantic, not cosmetic. It is every NOTAM id *seen* in this poll. "Seed" means
  something else, and Part 8's code reads "signal anything not in SeenIDs",
  which only makes sense with the right word. Also update
  `internal/activities/activities_test.go:40`.

  VS Code **F2** (Rename Symbol) does all sites at once.

- [ ] **`FingerPrint` → `Fingerprint`** — `internal/activities/activities.go:45, 76`

  One word, one capital. Also used in `activities_test.go:42` and
  `internal/workflows/lifecycle_test.go:403`.

---

## Cleanup

- [ ] **Remove the debug print** — `internal/activities/activities.go:38`

  ```go
  fmt.Printf("%+v\n", a)
  ```

  Inside `PostMessage`, so it fires on every message the service ever sends.
  It only prints pointer addresses anyway.

- [ ] **Doc comment should start with the identifier** — `internal/workflows/lifecycle.go`

  `// Removal is the payload…` on a type called `RemovedSignal`. Go doc comments
  begin with the name they document, because `go doc` renders them directly
  under it. `staticcheck` flags this as ST1021.

- [ ] **Comment typos** — `internal/workflows/lifecycle.go`
  - ~~line 55 `sigal` → `signal`~~ (the comment was deleted with the old
    start-wait in Part 12)
  - line 176 `has end time` → `has an end time`
  - line 189 `genuienly` → `genuinely`

- [ ] **Delete the scratch files when they stop being useful**
  - `internal/faa/scratch_test.go` — a scratchpad for poking at the parser
  - `pending.json` at the repo root, if you created one for a CLI test
  - the `startClock` / `gap` diagnostic `t.Logf` lines in
    `TestLifecycleRemovedAfterStart`, once you no longer need them

---

## Known gaps, deliberately left

Not bugs to fix now — they are what the remaining parts are for.

- [ ] **An amended TFR cannot reach a running workflow** — Part 6

  No sync signal exists, and the wait is not in a loop. A wildfire that gains an
  end time gets "cancelled" instead of "ended"; a TFR that *loses* its end time
  gets a false "ended" while still in force, and the workflow then completes so
  nothing is left to correct it.

- [ ] **A step can be posted twice** — Part 7

  Activities are at-least-once. Nothing records which lifecycle steps have
  already been published, so a retry can duplicate a message. The
  `IdempotencyKey` field on `PostMessageInput` is currently always `""`.

- [x] **History grows without bound** — Part 11

  A TFR amended daily for months accumulates events forever. Needs
  `ContinueAsNew`.

  Done: the lifecycle workflow hands over to a fresh run after 500 syncs, or
  when the server suggests it. Tested across a run boundary
  (`TestLifecycleContinueAsNew`) and seen live on 2026-11-24.

- [ ] **The region re-check is a replay hazard** — Part 9

  Re-testing an amended TFR's geometry looks pure, but the polygon is read from
  a file at worker start. Editing `REGION_GEOJSON_PATH` and redeploying would
  make a replay of an older history diverge. It has to be an activity.

---

## Done

- [x] `workflowID` was holding `WorkflowExecution.RunID` instead of `.ID`, so
      idempotency keys read `47bd5a37-…:new` rather than `tfr-6_4198:new`. Found
      by eye in a live dry run, Part 8. Harmless with one run per TFR; would have
      gone stale at every `ContinueAsNew` boundary in Part 11.

- [x] Fix arc parsing — a `CWA` `<Avx>` carries only an arc centre, no vertex of
      its own. Found by live data, NOTAM 6/5408. Fixture and regression test
      added; cherry-picked onto `tfrBase`.
- [x] `announcedWhilePending` → `announcedBeforeStart`, in code and tutorial.
- [x] Replace the uninterruptible `workflow.Sleep` in the start wait with a
      selector, so a TFR withdrawn before kickoff is not announced as active.
- [x] Tests for all four Part 5 paths, including removal after start with the
      end timer racing the signal.
