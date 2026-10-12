# TODO

Things flagged while working through `TUTORIAL.md` that are not done yet.
Tick with an `x` as you go.

---

## Worth thinking about

- [ ] **WAIT 1 ignores amendments** — `internal/workflows/lifecycle.go`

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
  - line 55 `sigal` → `signal`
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

- [ ] **History grows without bound** — Part 11

  A TFR amended daily for months accumulates events forever. Needs
  `ContinueAsNew`.

- [ ] **The region re-check is a replay hazard** — Part 9

  Re-testing an amended TFR's geometry looks pure, but the polygon is read from
  a file at worker start. Editing `REGION_GEOJSON_PATH` and redeploying would
  make a replay of an older history diverge. It has to be an activity.

---

## Done

- [x] Fix arc parsing — a `CWA` `<Avx>` carries only an arc centre, no vertex of
      its own. Found by live data, NOTAM 6/5408. Fixture and regression test
      added; cherry-picked onto `tfrBase`.
- [x] `announcedWhilePending` → `announcedBeforeStart`, in code and tutorial.
- [x] Replace the uninterruptible `workflow.Sleep` in the start wait with a
      selector, so a TFR withdrawn before kickoff is not announced as active.
- [x] Tests for all four Part 5 paths, including removal after start with the
      end timer racing the signal.
