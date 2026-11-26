# Building the TFR Notifier's Temporal layer

You have a working domain layer: it fetches the FAA's TFR feed, parses the XML,
decides which restrictions touch your region, and formats a Telegram message.
Run it:

```bash
go run ./cmd/tfrcheck -v
```

That command does everything except the part that matters. This tutorial builds
the part that matters.

## Contents

Tick the boxes as you go — edit this file and put an `x` between the brackets.
See [Tracking your progress](#tracking-your-progress) below for two other ways
to know where you are.

**Background** — read once before starting

- [ ] [Why this problem needs Temporal](#why-this-problem-needs-temporal)
- [ ] [Part 0 — Concepts and setup](#part-0--concepts-and-setup)
  - [The server is not the worker](#the-server-is-not-the-worker)
  - [Why this separation is the whole point](#why-this-separation-is-the-whole-point)
  - [Where the pieces live in this project](#where-the-pieces-live-in-this-project)
  - [Setup](#setup)

**[Part 0.5 — The Go you'll need](#part-05--the-go-youll-need)** — skim now, come back as needed

- [ ] [Packages, and why `internal/` is special](#packages-and-why-internal-is-special)
- [ ] [The three kinds of import, and finding them](#the-three-kinds-of-import-and-finding-them)
- [ ] [Exported means capitalised](#exported-means-capitalised)
- [ ] [Structs and struct tags](#structs-and-struct-tags)
- [ ] [Methods and pointer receivers](#methods-and-pointer-receivers)
- [ ] [Pointers, `nil`, and zero values](#pointers-nil-and-zero-values)
- [x] [Multiple returns, and errors](#multiple-returns-and-errors)
- [x] [Interfaces](#interfaces)
- [x] [`context.Context`](#contextcontext)
- [ ] [`defer`](#defer)
- [ ] [Slices and maps](#slices-and-maps)
- [x] [Named types, `const` blocks and `iota`](#named-types-const-blocks-and-iota)
- [ ] [Goroutines, channels and `select`](#goroutines-channels-and-select)
- [ ] [Struct embedding](#struct-embedding)
- [ ] [Tests](#tests)
- [ ] [Things that will bite you](#things-that-will-bite-you)

**Make it run** — by the end of Part 5 you have a working service

- [x] [Part 1 — Your first activity](#part-1--your-first-activity)
- [x] [Part 2 — Your first workflow](#part-2--your-first-workflow)
  - [The determinism rule, concretely](#the-determinism-rule-concretely)
- [x] [Part 3 — The worker](#part-3--the-worker)
- [x] [Part 4 — Durable timers](#part-4--durable-timers)
- [x] [Part 5 — Signals](#part-5--signals)
  - [Waiting for whichever comes first](#waiting-for-whichever-comes-first)
  - [The shape of what changed](#the-shape-of-what-changed)
  - [Future vs Selector](#future-vs-selector)
  - [Why the callbacks take a parameter](#why-the-callbacks-take-a-parameter)
  - [Where this sits in the whole flow](#where-this-sits-in-the-whole-flow)
  - [WAIT 1 and WAIT 2 in the code](#wait-1-and-wait-2-in-the-code)
  - [A timer is not a signal](#a-timer-is-not-a-signal)
  - [The difference between the two waits](#the-difference-between-the-two-waits)
  - [Where the removal signal comes from](#where-the-removal-signal-comes-from)

**Make it correct** — the four bugs I actually shipped

- [x] [Part 6 — The bug that ate my "ended" message](#part-6--the-bug-that-ate-my-ended-message)
  - [Why Part 5 is not enough](#why-part-5-is-not-enough)
  - [Why a new signal alone will not fix it](#why-a-new-signal-alone-will-not-fix-it)
  - [The bug](#the-bug)
  - [How the loop sees an amendment](#how-the-loop-sees-an-amendment)
  - [What this part actually changed](#what-this-part-actually-changed)
  - [Check your work](#check-your-work-1)
- [x] [Part 7 — Idempotency](#part-7--idempotency)
  - [The window](#the-window)
  - [Two defences, two different windows](#two-defences-two-different-windows)
  - [Step: the vocabulary both defences need](#step-the-vocabulary-both-defences-need)
  - [One post method](#one-post-method)
  - [Defence B: a durable map](#defence-b-a-durable-map)
  - [Defence A: the idempotency key](#defence-a-the-idempotency-key)
  - [Naming a repeatable step](#naming-a-repeatable-step)
  - [Threading](#threading)
  - [The gap neither defence closes](#the-gap-neither-defence-closes)
  - [Check your work](#check-your-work-2)
- [x] [Part 8 — The poller, and dedupe without a race](#part-8--the-poller-and-dedupe-without-a-race)
  - [The contract file](#the-contract-file)
  - [EnsureLifecycle](#ensurelifecycle)
  - [The redundant signal](#the-redundant-signal)
  - [Detecting removals](#detecting-removals)
  - [Two ways this view can lie](#two-ways-this-view-can-lie)
  - [Exercise](#exercise-1)
  - [Check your work](#check-your-work-3)
  - [Run it for real](#run-it-for-real)
- [x] [Part 9 — The determinism trap](#part-9--the-determinism-trap)
  - [What replay actually checks](#what-replay-actually-checks)
  - [Why the polygon is different from the TFR](#why-the-polygon-is-different-from-the-tfr)
  - [Config is innocent; the `if` arms it](#config-is-innocent-the-if-arms-it)
  - [The one exception: `RegionLabel`](#the-one-exception-regionlabel)
  - [CheckRegion](#checkregion)
  - [What actually crosses the boundary](#what-actually-crosses-the-boundary)
  - [Calling it from wait()](#calling-it-from-wait)
  - [Four ordering decisions](#four-ordering-decisions)
  - [Testing it](#testing-it)
  - [Check your work](#check-your-work-4)

**Make it production-shaped**

- [x] [Part 10 — Schedules](#part-10--schedules)
  - [Why not a loop](#why-not-a-loop)
  - [The ids](#the-ids)
  - [cmd/scheduler-setup](#cmdscheduler-setup)
  - [Creating the schedule](#creating-the-schedule)
  - [Create-or-update](#create-or-update)
  - [Trigger and delete](#trigger-and-delete)
  - [Run it for real](#run-it-for-real-1)
  - [Check your work](#check-your-work-5)
- [x] [Part 11 — ContinueAsNew](#part-11--continueasnew)
  - [Why the lifecycle workflow](#why-the-lifecycle-workflow)
  - [Sorting the state](#sorting-the-state)
  - [The counter bug](#the-counter-bug)
  - [The note](#the-note)
  - [Resuming where the last run stopped](#resuming-where-the-last-run-stopped)
  - [The gate](#the-gate)
  - [Runs already in flight](#runs-already-in-flight)
  - [Who still finds it](#who-still-finds-it)
  - [Testing across a run boundary](#testing-across-a-run-boundary)
  - [Run it for real](#run-it-for-real-2)
  - [Check your work](#check-your-work-6)
- [x] [Part 12 — Testing, and time travel](#part-12--testing-and-time-travel)
  - [What you already have](#what-you-already-have)
  - [Test first: a postponed start](#test-first-a-postponed-start)
  - [Fixing the start-wait](#fixing-the-start-wait)
  - [The doormat](#the-doormat)
  - [The count](#the-count)
  - [Time travel: the replayer](#time-travel-the-replayer)
  - [Check your work](#check-your-work-7)

**Reference**

- [Tracking your progress](#tracking-your-progress)
- [What to do when it breaks](#what-to-do-when-it-breaks)
- [Stretch work](#stretch-work)
- [The short version](#the-short-version)

---

## Tracking your progress

Three ways, and they answer different questions.

**Where am I in this document?** VS Code's **Outline** panel (in the Explorer
sidebar, bottom section) lists every heading and highlights the one you are
currently inside as you scroll. The **breadcrumb bar** at the top of the editor
shows the same thing in one line. `Ctrl+Shift+O` opens a searchable heading
jump-list — type `part 6` and hit enter.

**How much have I done?** The checkboxes in the contents above. Edit the file
and put an `x` in the brackets. VS Code's Markdown preview (`Ctrl+Shift+V`)
renders them as real checkboxes.

**What state is my code in?** This is the useful one. Commit after each part:

```bash
git add -A && git commit -m "Part 3: worker"
```

Then `git log --oneline` is a progress log tied to actual working code, and you
can always get back to a part that worked:

```bash
git log --oneline
# a1b2c3d Part 4: durable timers
# e4f5g6h Part 3: worker
# ...

git diff HEAD~1          # what did I change in the last part?
git stash                # park a mess without losing it
```

It also makes comparing against the reference meaningful at each step:

```bash
git diff tfrBase -- internal/workflows
```

---

**Prerequisites:** comfortable with Go. No Temporal experience assumed.

**Time:** the twelve parts are independent checkpoints. Parts 1–5 give you
something that runs; 6–9 make it correct; 10–12 make it production-shaped.

---

## Why this problem needs Temporal

Look at what `tfrcheck` cannot do.

A TFR for Saturday's game is issued on Monday. You want four messages: one now,
one when it goes active on Saturday morning, one if the times change, one when
it ends. Those are spread across five days.

The obvious approaches all break:

- **A cron job that re-polls.** Now you need a database to remember which TFRs
  you already announced, which ones you told people went active, and what the
  times were last time so you can detect a change. You are writing a state
  machine by hand, in SQL, and every bug is a duplicate message or a silent miss.
- **`time.Sleep` in a goroutine.** Works until the process restarts. Deploy on
  Friday and Saturday's message never arrives.
- **A job queue with a delay.** Better, but a TFR whose start time is amended
  needs the pending job cancelled and rescheduled, and now you are tracking job
  ids in a database again.

The shape of the problem is: **a long-lived process, per TFR, that sleeps for
days, reacts to external events, and survives restarts.** That is what a
Temporal workflow is.

The trade is that workflow code must be **deterministic**, and that constraint
drives most of the design decisions below.

---

## Part 0 — Concepts and setup

Four terms, then you can start.

**Activity** — a function that does something to the outside world. HTTP calls,
database writes, sending a message. Activities can fail and are retried. They
are ordinary Go functions; nothing is special about them except that Temporal
records their results.

**Workflow** — a function that decides *which* activities to run and *when*.
Workflow code does no I/O itself. It is replayed from history after a crash, so
it must produce the same decisions given the same inputs. That is the
determinism constraint, and it is the one rule you must internalise.

**Worker** — a process that hosts your workflow and activity code and polls
Temporal for work to do. Your `cmd/worker` binary.

**Task queue** — a named channel between the server and your workers. Workflows
and activities are dispatched to a queue; workers subscribe to it.

### The server is not the worker

This trips up nearly everyone, so be clear on it before going further. They are
two separate processes, in two separate terminals, and one of them is yours.

```
┌──────────────────────────┐         ┌───────────────────────────┐
│  temporal server         │         │  cmd/worker               │
│  start-dev               │◄───────►│  (the code YOU write)     │
│                          │  gRPC   │                           │
│  • event histories       │  :7233  │  TFRLifecycleWorkflow     │
│  • timers                │         │  PostMessage activity     │
│  • task queues           │         │  ...                      │
└──────────────────────────┘         └───────────────────────────┘
      stores state                       runs your functions
   (like a database)                   (like your app server)
```

`temporal server start-dev` starts **only the server**. Think of it as starting
Postgres: it stores state and hands out work, but it has no idea your Go project
exists and it never runs a line of your code.

A **worker** is your own binary. It dials the server, announces "I handle the
`tfr-notifier` task queue", and from then on executes whatever workflow and
activity functions get dispatched to it. When it starts you'll see:

```json
{"msg":"Started Worker","TaskQueue":"tfr-notifier","WorkerID":"54718@laptop@"}
```

### Why this separation is the whole point

Here is the thing worth actually trying once you finish Part 3.

**You can start a workflow with no worker running.** The server accepts it,
writes `WorkflowExecutionStarted` into history, and puts a task on the queue.
Then nothing happens — the task waits. Start a worker an hour later and the
workflow runs as though nothing was wrong.

That is not a quirk, it is the durability model:

- the **server** holds all the state
- **workers are stateless and disposable**

So you can kill every worker, deploy new code, and bring them back, and
in-flight workflows resume mid-sleep. It is also why a five-day
`workflow.Sleep` costs nothing: no process is parked for five days, the server
simply has a timer and there is no task for any worker to pick up until it fires.

Try this after Part 3 — it makes the model concrete:

1. start a workflow, let the worker begin it
2. Ctrl+C the worker
3. watch the workflow sit in the UI as **Running** with a pending task
4. restart the worker and watch it carry on

### Where the pieces live in this project

| Piece | What it is | Where |
|---|---|---|
| Server | `temporal server start-dev` | its own terminal |
| Web UI | http://localhost:8233 | browser |
| Worker | a Go binary you write | `cmd/worker` (Part 3) |
| Scheduler setup | a one-shot Go binary | `cmd/scheduler-setup` (Part 10) |
| CLI | `temporal workflow ...` | talks to the server, not the worker |

The `temporal` CLI always talks to the **server**. Starting a workflow from the
CLI does not require a worker to be up — it only requires one eventually, for
anything to actually happen.

The key mental model: **Temporal stores an event history, not your variables.**
When a worker picks up a workflow after a restart, it re-runs your function from
line one, feeding previously-recorded activity results back in instead of
re-executing them. Your local variables get rebuilt by that replay. This is why
`time.Now()` is banned — it would return something different on replay and your
code would take a different branch than history says it took.

### Setup

```bash
# Temporal dev server, leave running in its own terminal
temporal server start-dev
```

UI at http://localhost:8233. You will use it constantly — it shows the event
history of every workflow, which is the single best debugging tool here.

Make sure the SDK is available:

```bash
go get go.temporal.io/sdk@v1.29.1
```

> If you ran `go mod tidy` after stripping the Temporal code, it removed those
> dependencies. The `go get` above puts them back.

Create the two packages you will fill in:

```bash
mkdir -p internal/activities internal/workflows
```

---

## Part 0.5 — The Go you'll need

If you've done a Go tour but haven't written much, this section covers the
patterns that show up constantly below. Every example is real code from this
repo. Skim it now; come back when something looks unfamiliar.

### Packages, and why `internal/` is special

A Go package is a directory. The first line of every file declares which package
it belongs to, and it must match across the directory:

```go
package faa
```

You import by full module path, not relative path. The module name is in
`go.mod` — ours is `github.com/chithihuynh/tfrNotification`, so:

```go
import "github.com/chithihuynh/tfrNotification/internal/faa"
```

**That is a name, not a URL.** Go never fetches it. The first line of `go.mod`
declares that the directory holding it *is* that name, so the import resolves by
plain string substitution to a local path:

```
module github.com/chithihuynh/tfrNotification     ← go.mod, line 1
       └──────────── names this directory ────────┘

import "github.com/chithihuynh/tfrNotification/internal/faa"
        └───────────── module name ──────────────┘└── subdir ─┘
                       ↓                              ↓
        /home/chi/src/tfrNotification        +  /internal/faa
```

No network, no GitHub, works offline, and works fine if the repo is private —
Go was never going to look. Prove it:

```bash
go list -m
# github.com/chithihuynh/tfrNotification

go list -f '{{.Dir}}' github.com/chithihuynh/tfrNotification/internal/faa
# /home/chi/src/tfrNotification/internal/faa
```

Two consequences worth internalising:

- **Your current directory is irrelevant.** Imports resolve from the module root
  — wherever `go.mod` lives. `cd internal/faa` and that same import string still
  means the same package.
- **Go has no relative imports.** `import "./telegram"` and `import "../faa"` are
  not legal. Every import is a full module path, always.

So why the URL shape? Module names share one global namespace, and a domain you
control cannot collide with anyone else's. It also doubles as a fetch address
for *other people's* modules: when Go sees `github.com/paulmach/orb` and it is
not yours, it downloads from there. Same syntax, different resolution — the
`go.mod` line is what short-circuits the fetch for your own code.

You could rename the module to `tfrnotifier` and write
`import "tfrnotifier/internal/faa"`. It would compile forever, offline. The
`github.com/` prefix is convention, kept because it costs nothing and means
publishing later just works.

Then you use it as `faa.ParseDetail(...)` — the last path element is the name.

**You import a package, never a file.** The import path stops at `faa`, not
`faa/detail`, because `detail.go` is not an importable thing — it is one file
inside the `faa` package:

```
internal/faa/
  client.go     ← package faa
  coords.go     ← package faa
  detail.go     ← package faa
  model.go      ← package faa
```

All four declare `package faa`, so Go merges them into a single namespace. Code
in `detail.go` calls a function defined in `coords.go` with no import and no
qualifier, as though they were the same file:

```go
// in detail.go
lat, err := ParseCoord(v.GeoLat)   // defined in coords.go
```

And that one import gives you everything exported from all of them —
`faa.ParseDetail`, `faa.ParseCoord`, `faa.NewClient`, `faa.TFR`.

File names are organisation for humans, nothing more. Paste all four into one
`faa.go` and the compiler behaves identically.

This differs from most languages: Python has `from pkg.module import x`,
JavaScript has `import {x} from './file.js'`, Java wants one public class per
file. Go draws the boundary at the **directory**.

Making `detail` importable on its own would mean giving it its own directory and
package clause (`internal/faa/detail/`, `package detail`). That is a real design
decision rather than a formality — a separate package can no longer see `faa`'s
unexported helpers, and you open the door to an import cycle if `faa` ever needs
`detail` back.

`internal/` is enforced by the compiler: nothing outside this module can import
those packages. It's how you say "this is ours, not API." Code in `cmd/` is the
opposite — each subdirectory is a `package main` with a `func main()`, which is
how you get a runnable binary. `go run ./cmd/tfrcheck` runs that one.

**Import cycles are illegal.** Package A cannot import B if B imports A. You'll
hit this in Part 1: `workflows` needs activity names, and `activities` needs the
workflow's name and signal names. The fix is to put the shared contract in one
package and have the dependency point one way. I put it in `activities`, in a
file called `contract.go`, so `workflows` imports `activities` and never the
reverse.

### The three kinds of import, and finding them

Import paths come in three flavours, told apart by the **first path element**:

```go
import (
    "context"                                                   // no dot → stdlib
    "net/http"                                                  // "net", no dot → stdlib

    "go.temporal.io/sdk/workflow"                               // dot → external
    "github.com/paulmach/orb"                                   // dot → external

    "github.com/chithihuynh/tfrNotification/internal/telegram"  // your module
)
```

**No dot in the first element means the standard library.** It ships with Go,
lives in your Go installation, and never appears in `go.mod` — which is why
`go.mod` lists only orb, testify and temporal while `context`, `fmt`, `time` and
`strings` are simply there.

The three groups separated by blank lines are convention: stdlib, external,
local. `goimports` maintains it for you on save.

To find where anything actually lives:

```bash
go env GOROOT                          # where the standard library is
go list -f '{{.Dir}}' context          # the directory of any package
go doc context.WithTimeout             # docs for one symbol
go doc -src context.WithTimeout        # its source
```

In VS Code the Go extension runs `gopls`, so navigation works on every import
including the standard library and dependencies:

| Key | Does |
|---|---|
| **F12** / **Ctrl+Click** | Go to definition — works on the import path itself |
| **Alt+F12** | Peek definition inline |
| **Shift+F12** | Find all references |
| **Ctrl+T** | Search symbols across the workspace and its dependencies |
| hover | Signature, docs, and which package it came from |

Ctrl+Click on `"context"` and you land in `$GOROOT/src/context/context.go` —
the real standard library source. It is readable Go and worth browsing.

### Exported means capitalised

```go
func ParseDetail(...)   // exported: other packages can call it
func parseArea(...)     // unexported: only visible inside package faa
```

Same for struct fields, types, constants. There's no `public`/`private`
keyword — it's purely the first letter. This bites when serialising: **JSON and
Temporal can only see exported fields.** A lowercase field silently won't
round-trip.

### Structs and struct tags

A struct groups **fields** — not variables; fields belong to a struct. Each line
has three parts:

```go
type ListEntry struct {
    NotamID  string `json:"notam_id"`
//  ↑        ↑       ↑
//  field    type    tag
    Type     string `json:"type"`
    Facility string `json:"facility"`
}
```

Those backticks are a **raw string literal** attached to the field. The compiler
does not interpret it — to Go it is just a string sitting there. Libraries read
it at runtime through reflection. The convention inside is `key:"value"` pairs.

`json:"notam_id"` tells `encoding/json` to call this field `notam_id` when
serialising. Compare:

```go
// no tags                    // with tags
type T struct {               type T struct {
    NotamID string                NotamID string `json:"notam_id"`
}                             }

{"NotamID":"6/4614"}          {"notam_id":"6/4614"}
```

Go field names are capitalised CamelCase; JSON usually is not. The tag bridges
the two — and here it is mandatory, because the FAA sends `notam_id`. Without
the tag, `NotamID` silently stays `""` forever.

This matters twice over for Temporal: **activity inputs and outputs get
serialised to JSON and stored in history**, so these tags decide what your
history looks like and become part of your wire format. Always use a struct
rather than loose parameters, so you can add a field later without breaking
workflows already running against the old shape.

Options you will see:

```go
End *time.Time `json:"end,omitempty"`    // omit the key entirely when nil/zero
Secret string  `json:"-"`                // never serialise
Name string    `json:"name" xml:"Name"`  // several libraries, space-separated
```

`omitempty` is on `faa.TFR.End` so a TFR with no end time produces no `end` key
at all, rather than a misleading zero date.

That only works because `End` is a **pointer**, and the two are connected.
`omitempty` treats as empty: `false`, `0`, `""`, a nil pointer, or an empty
array/slice/map. **A struct is never empty to it**, so on a plain `time.Time`
the option does nothing at all:

```go
End time.Time  `json:"end,omitempty"`   // omitempty is ignored
// always emits {"end":"0001-01-01T00:00:00Z"}

End *time.Time `json:"end,omitempty"`   // works
// nil → {}                             key absent entirely
// set → {"end":"2026-10-03T23:30:00Z"}
```

Since this struct is serialised into Temporal's workflow history, that is the
difference between history that records "no end time" and history that records
"ended in year 1". See [Pointers, `nil`, and zero
values](#pointers-nil-and-zero-values) for why that distinction sinks the
workflow.

Two traps:

- **Only exported fields serialise.** A lowercase field is invisible to
  `encoding/json` and to Temporal, tag or not:

  ```go
  type Bad struct {
      text string `json:"text"`   // never appears in output. ever.
  }
  ```

- **Typos are silent.** `jsonn:"text"` compiles and does nothing; the field
  quietly falls back to `Text`. `go vet` catches malformed tags, which is one
  good reason to run it.

### Methods and pointer receivers

A method is a function with a receiver before the name:

```go
func (a *Activities) PostMessage(ctx context.Context, in PostMessageInput) (*PostMessageOutput, error)
//   ^^^^^^^^^^^^^^ receiver
```

```go
func (a *Activities) PostMessage(ctx context.Context, in PostMessageInput) (*PostMessageOutput, error)
//   └─ receiver ─┘  └─ name ──┘ └────────── parameters ──────────────┘  └───── returns ─────┘
```

**The receiver is a parameter in a special position.** Go will show you this — a
*method expression* strips the sugar off:

```go
f := (*Activities).PostMessage
// f has type func(*Activities, context.Context, PostMessageInput) (*PostMessageOutput, error)

f(acts, ctx, in)       // identical to acts.PostMessage(ctx, in)
```

So why the special position? Three things you only get from a receiver: the
function is attached to the type (another type can have its own `PostMessage`
with no collision); only methods satisfy **interfaces**; and it carries
dependencies without them appearing in the signature.

That last one drives the design. The split is:

| | Holds | Set |
|---|---|---|
| Receiver `a` | long-lived dependencies — Telegram client, config, cache | once, at startup |
| Parameter `in` | per-call data — message text, reply-to id | every call |
| Parameter `ctx` | per-call control — should I still be doing this | every call |

Where it pays off is Part 3:

```go
w.RegisterActivityWithOptions(acts.PostMessage, activity.RegisterOptions{Name: "PostMessage"})
```

`acts.PostMessage` with no parentheses is a **method value** — the receiver is
baked in, so what Temporal receives is exactly
`func(context.Context, PostMessageInput) (*PostMessageOutput, error)`, the shape
it requires. Your Telegram client rode along inside `acts` without ever
appearing in the signature. Without a receiver you would need a package-level
global or a closure. It is also why swapping `telegram.Client` for
`telegram.DryRunClient` in `main()` changes every activity's behaviour without
touching a single activity function.

`*Activities` is a **pointer receiver**. `(a Activities)` without the `*` would
copy the struct on every call. Rule of thumb: use a pointer receiver unless you
have a specific reason not to, and don't mix the two on one type.

### Pointers, `nil`, and zero values

Every Go type has a **zero value** you get when you don't set anything: `0` for
numbers, `""` for strings, `nil` for pointers/slices/maps, and for a struct,
every field zeroed. There's no "undefined."

That creates a real design problem this codebase hits head-on. A TFR may have no
end time — wildfires run "until further notice." If you model it as:

```go
End time.Time   // BAD
```

then "no end time" is indistinguishable from the zero time, which is
January 1, year 1. Every consumer would read the TFR as having expired two
thousand years ago. The workflow would fire its end timer instantly and post
"ended" seconds after "new."

So it's a pointer, where `nil` genuinely means absent:

```go
End *time.Time `json:"end,omitempty"`

func (t *TFR) HasEnd() bool { return t.End != nil && !t.End.IsZero() }
```

`*time.Time` reads as "pointer to a time." `*t.End` dereferences it to get the
value. **Dereferencing a nil pointer panics**, so always check first — that's
what `HasEnd()` is for.

Use a pointer for "optional." Use the value type when zero is a legitimate value.

### Multiple returns, and errors

Go functions return several values, and errors are ordinary return values rather
than exceptions:

```go
tfr, err := faa.ParseDetail(data, entry)
if err != nil {
    return nil, fmt.Errorf("parse detail for %s: %w", notamID, err)
}
```

`:=` declares and assigns; `=` assigns to something already declared.

`%w` in `fmt.Errorf` **wraps** the original error, keeping it inspectable. That
lets you ask what kind of failure it was, however deeply nested:

```go
var he *faa.HTTPError
if errors.As(err, &he) && he.IsNotFound() {
    // the NOTAM is gone; no point retrying
}
```

You'll use this in Part 7 to decide whether a Telegram failure is worth
retrying.

`_` discards a value you don't need: `_, err := f()`.

### Interfaces

An interface is a set of method signatures. Any type with those methods
satisfies it — **no `implements` keyword**, it's structural:

```go
type Poster interface {
    Send(ctx context.Context, req SendRequest) (messageID int64, err error)
    PinDisclaimerIfAbsent(ctx context.Context) (int64, bool, error)
}
```

Both `*telegram.Client` (real HTTP) and `*telegram.DryRunClient` (logs only)
have those methods, so both are a `Poster`. The activity holds the interface:

```go
type Activities struct {
    Telegram telegram.Poster
}
```

That single line is why `DRY_RUN=true` works. Nothing in the activity knows or
cares which one it got. Same trick makes the tests possible — they pass a
recorder.

#### Where is the connection written down?

Nowhere. That is genuinely disorienting if you have come from a language with an
`implements` keyword, so it is worth lining the three up:

```go
// the interface — internal/telegram/client.go:45
Send(ctx context.Context, req SendRequest) (messageID int64, err error)
PinDisclaimerIfAbsent(ctx context.Context) (messageID int64, pinned bool, err error)

// *Client — client.go:140, 198
func (c *Client) Send(ctx context.Context, req SendRequest) (int64, error)
func (c *Client) PinDisclaimerIfAbsent(ctx context.Context) (int64, bool, error)

// *DryRunClient — client.go:384, 399
func (d *DryRunClient) Send(_ context.Context, req SendRequest) (int64, error)
func (d *DryRunClient) PinDisclaimerIfAbsent(ctx context.Context) (int64, bool, error)
```

Same method names, same parameter types, same return types. That is the entire
requirement.

Two things look like differences and are not:

- **Names do not count.** The interface writes `(messageID int64, err error)`;
  the implementations write `(int64, error)`. Identical to the compiler — names
  in an interface are documentation for whoever reads it.
- **`_ context.Context` is fine.** `DryRunClient.Send` discards the ctx rather
  than naming it. Parameter names are each function's own business.

#### Where the check happens

Not at the type definitions — there is nothing there to check. It happens
wherever you **assign**:

```go
// cmd/worker/main.go
var poster telegram.Poster
if cfg.DryRun {
	poster = telegram.NewDryRunClient(log)   // ← compiler verifies HERE
} else {
	poster = telegram.NewClient(...)         // ← and here
}
```

Delete a method from `DryRunClient` and *that line in `main.go`* fails, not the
type declaration. The error reads roughly `cannot use ... as telegram.Poster
value: missing method Send`.

#### Making the intent visible

Go has an idiom for stating it, already in this repo at
`internal/telegram/client_test.go`:

```go
var _ Poster = (*Client)(nil)
var _ Poster = (*DryRunClient)(nil)
```

Read as: "assign a nil `*Client` to a throwaway variable of type `Poster`." It
does nothing at run time, but if `*Client` ever stops satisfying `Poster`, **that
line** fails to compile — right next to the type, instead of somewhere distant
in `main.go`.

Worth adding near the type definitions in non-test code when an interface
matters. It is the closest Go gets to `implements`, and the only place the
relationship is written down at all.

Keep interfaces small and define them **where they're used**, not next to the
implementation. `Poster` lives in `telegram` here only because both
implementations do too.

### `context.Context`

`ctx` is the first parameter of almost every I/O function in Go, and the first
thing to understand is what it is **not**: it carries none of your data.

```go
func (a *Activities) PostMessage(ctx context.Context, in PostMessageInput) (*PostMessageOutput, error)
//                               └──── control ────┘  └──── your data ───┘
```

`in` holds the message text and reply-to id. `ctx` holds the answer to one
question: *should I still be doing this?* Think of it as a cancel button wired
through every layer of a call stack.

It is created at the top and passed down. From `cmd/tfrcheck`:

```go
ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
defer cancel()
```

```
tfrcheck creates ctx (2 minute budget)
    └─> client.FetchList(ctx)
          └─> client.get(ctx, url)
                └─> http.NewRequestWithContext(ctx, ...)
                      └─> the actual TCP connection
```

The bottom of that chain, in `internal/faa/client.go`, is where it earns its
keep:

```go
req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
resp, err := hc.Do(req)
```

If the FAA stops responding and the two minutes expire, `ctx` is cancelled,
`hc.Do` returns an error immediately, and the connection is torn down. Without
it a hung request would sit there until the OS gave up.

**In an activity you do not create it — Temporal does**, and Temporal cancels it
when the activity hits its `StartToCloseTimeout`. So this:

```go
StartToCloseTimeout: 2 * time.Minute,
```

is enforced *through* `ctx`. Your only job is to pass it to anything that does
I/O. Call `http.Get(url)` instead and the timeout has no way to reach your
request, so the activity hangs past its own deadline.

Rules: first parameter, always named `ctx`, pass it down, never store it in a
struct, never pass `nil` (use `context.Background()`). It can carry values via
`context.WithValue`, but not for business data — Temporal uses that to stash
activity metadata, which is how `activity.GetInfo(ctx)` knows the workflow id.

**Watch out:** Temporal also has `workflow.Context`, a completely different type.
Activities take `context.Context`. Workflows take `workflow.Context`. Mixing them
is a compile error, which is the compiler saving you from a determinism bug.

### `defer`

Runs when the surrounding function returns, whatever path it takes:

```go
resp, err := hc.Do(req)
if err != nil {
    return nil, err
}
defer resp.Body.Close()
```

Used for cleanup that must happen regardless — closing bodies, releasing locks,
cancelling contexts.

### Slices and maps

```go
var out []Shape                       // nil slice; appending works fine
out = append(out, s)                  // append returns a new slice: reassign

m := make(map[string]int64)           // maps must be made before writing
id, ok := m["new"]                    // comma-ok: ok is false if absent
```

The comma-ok form is everywhere in this codebase — it's how `postedSteps` in
Part 7 checks whether a step was already published.

**One Temporal-specific trap:** ranging over a map gives you a *randomised*
order every time. In workflow code that's non-determinism — two replays could
take different paths. Sort the keys first, or use a slice.

### Named types, `const` blocks and `iota`

You can define a type over an existing one to make code self-documenting:

```go
type Step string

const (
	StepNew    Step = "new"
	StepActive Step = "active"
)
```

Now a function taking a `Step` cannot be handed an arbitrary string variable by
accident, and its signature says what it wants. `config.FilterMode` and
`telegram.Step` both work this way — underneath they are plain strings.

#### Why `const` rather than `var`

A package-level `var` can be reassigned by anything in the package:

```go
var PostMessageName = "PostMessage"
PostMessageName = "oops"       // compiles. breaks the registry at run time.
```

```go
const PostMessageName = "PostMessage"
PostMessageName = "oops"       // compile error
```

For anything that is wire format, that guarantee is the point. It also tells a
reader "this is fixed", so they do not go hunting for where it gets set.

`const` only holds things computable at **compile time** — numbers, strings,
booleans, and arithmetic over them. No slices, maps or function calls. Both sides
of that show up in this repo:

```go
const MinPollInterval = 5 * time.Minute          // fine: time.Minute is a constant
const ListURL = "https://tfr.faa.gov/tfrapi/exportTfrList"

var usStates = map[string]string{"COLORADO": "CO"}   // MUST be var: maps are built at run time
var emojiRules = []emojiRule{ /* ... */ }            // MUST be var: so are slices
```

#### Why group them in a block

Three reasons, in order of importance:

1. **Grouping.** The values are one concept, and a block says so.
2. **`iota` requires it.** It counts lines *within a block*.
3. **Expression inheritance.** A line with no `=` repeats the previous line's
   expression — and that only happens inside a block.

#### `iota`

A counter that starts at 0 and increments once per line:

```go
type waitResult int

const (
	waitTimer    waitResult = iota   // 0
	waitContinue                     // 1
	waitDone                         // 2
)
```

`waitContinue` and `waitDone` have no `=` and no type. They get values through
reason 3 above — Go reads the block as though you had written:

```go
const (
	waitTimer    waitResult = iota   // iota is 0
	waitContinue waitResult = iota   // iota is 1
	waitDone     waitResult = iota   // iota is 2
)
```

The same expression on every line, evaluating differently because `iota` counts
lines.

**Two things are true at once here, and they are easy to conflate:**

| | Where it applies |
|---|---|
| `iota` | **only inside** the const block — it is a line counter for that block |
| the constants | everywhere in the package, for the rest of the program |

`iota` is compile-time scaffolding. Once the block compiles you have three
ordinary constants — `0`, `1`, `2`, typed `waitResult` — usable from any function
in the package. `iota` leaves no trace. (Lowercase keeps them package-only;
capitalise to export them.)

The point is usually that **the specific numbers do not matter**, only that they
differ. `iota` says "number these for me", so inserting a value in the middle
renumbers everything below automatically.

Which is also why `Step` uses strings instead. There the value *does* matter — it
becomes an idempotency key stored in workflow state. **Never use `iota` for
anything persisted**, or inserting a line silently changes what every stored
number means.

**Two gotchas.** `iota` resets to 0 in each new block:

```go
const ( a = iota )   // 0
const ( b = iota )   // 0 again, not 1
```

And the zero value is the first constant, so `var r waitResult` gives you
`waitTimer` — "the deadline arrived", which is exactly the wrong default in Part
6. The usual defence is to burn zero:

```go
const (
	_            waitResult = iota   // 0 unused
	waitTimer                        // 1
	waitContinue                     // 2
	waitDone                         // 3
)
```

The `_` line still counts toward `iota`, which is what makes that work.

### Goroutines, channels and `select`

You won't write these directly in workflow code, but Temporal's API deliberately
mirrors them, so the shapes should look familiar.

A channel carries values between concurrent goroutines. `select` waits on
several at once and runs whichever is ready first:

```go
select {
case msg := <-signals:
    handle(msg)
case <-time.After(d):
    timedOut()
}
```

In a workflow you write the same idea as:

```go
sel := workflow.NewSelector(ctx)
sel.AddReceive(removedCh, func(c workflow.ReceiveChannel, _ bool) { ... })
sel.AddFuture(workflow.NewTimer(ctx, d), func(f workflow.Future) { ... })
sel.Select(ctx)
```

Same concept, but Temporal controls the ordering so it's reproducible on replay.
A real `select` picks randomly among ready cases — fine normally, fatal for
determinism.

### Struct embedding

Writing a type with no field name embeds it, promoting its methods:

```go
type LifecycleSuite struct {
    suite.Suite                      // gives s.Equal, s.True, s.Require...
    testsuite.WorkflowTestSuite      // gives s.NewTestWorkflowEnvironment()
}
```

That's why the Part 12 tests call `s.Equal(...)` without declaring it. It's
composition, not inheritance — there's no overriding.

### Tests

A test is a function starting with `Test` in a `_test.go` file:

```go
func TestParseCoord(t *testing.T) {
    got, err := ParseCoord("39.04813392N")
    if err != nil {
        t.Fatalf("ParseCoord: %v", err)   // Fatalf stops this test
    }
    if math.Abs(got-39.04813392) > 1e-6 {
        t.Errorf("got %v", got)           // Errorf records and continues
    }
}
```

Table-driven tests with `t.Run` for subtests are idiomatic and used throughout
`internal/faa` and `internal/geo`. `testdata/` is special: the Go tool ignores
it when building, so fixtures live there.

### Things that will bite you

- **Unused imports and variables are compile errors**, not warnings. Delete them.
- **Shadowing in an `if` initializer.** `:=` *declares* a new variable for
  **every name on its left**. An `if`, `for` or `switch` initializer opens a new
  scope, so those variables are new even when names of the same spelling already
  exist outside — and they disappear at the closing brace:

  ```go
  var cfg *Config          // ── OUTER cfg, nil
  var err error            // ── OUTER err, nil

  if cfg, err := Load(); err != nil {
  //  ↑     ↑  both declared HERE, in the if's own scope
      return err
  }                        // ── both inner variables cease to exist

  use(cfg)                 // OUTER cfg: never assigned, still nil → panic
  ```

  `Load()` returned a perfectly good config. It went into the **inner** `cfg`,
  which is gone. Note this has nothing to do with errors: `cfg` is shadowed for
  exactly the same reason `err` is. It is simply on the left of `:=`.

  What people picture happening is what `=` would do — assign the existing
  outer variables. `:=` never does that; it makes new ones.

  Confusingly, at ordinary statement level `:=` *does* reuse an existing
  variable of the same scope: `data, err := Read(cfg)` declares `data` and
  reuses `err`. Inside an initializer it never does.

  Use `=` with pre-declared variables, or just split the lines, which is what
  this codebase does nearly everywhere:

  ```go
  cfg, err := Load()
  if err != nil {
      return err
  }
  ```
- **Appending without reassigning.** `append(s, x)` returns a new slice; ignoring
  the return does nothing.
- **Capitalisation controls serialisation.** A lowercase struct field won't make
  it into Temporal's history.

---

## Part 1 — Your first activity

Start with the simplest side effect: posting a message.

Create `internal/activities/activities.go`:

```go
package activities

import (
    "context"

    "github.com/chithihuynh/tfrNotification/internal/telegram"
)

// Activities carries the dependencies every activity method needs. Making
// activities methods on a struct rather than free functions is how you inject
// clients without package-level globals.
type Activities struct {
    Telegram telegram.Poster
}

type PostMessageInput struct {
    Text    string `json:"text"`
    ReplyTo int64  `json:"reply_to"`
}

type PostMessageOutput struct {
    MessageID int64 `json:"message_id"`
}

func (a *Activities) PostMessage(ctx context.Context, in PostMessageInput) (*PostMessageOutput, error) {
    id, err := a.Telegram.Send(ctx, telegram.SendRequest{
        Text:    in.Text,
        ReplyTo: in.ReplyTo,
    })
    if err != nil {
        return nil, err
    }
    return &PostMessageOutput{MessageID: id}, nil
}
```

Three things to notice:

1. **Inputs and outputs are structs with JSON tags.** Temporal serialises them.
   A struct means you can add a field later without breaking running workflows;
   positional arguments cannot be extended safely.
2. **It takes a `context.Context` first.** Temporal passes one that is cancelled
   if the activity times out.
3. **It returns an error.** Returning an error makes Temporal retry according to
   the retry policy. This is your entire failure-handling story.

### Exercise

Write the activity that answers *"what TFRs matter right now?"* — the poller's
eyes. It is an **activity** because it makes HTTP calls, and all I/O lives in
activities.

You have already written this logic. It is the three steps `cmd/tfrcheck` does:
fetch the list, filter it, report the matches. The exercise is moving it into an
activity and deciding what to return.

**Step 1 — move the dependencies onto the receiver.**

In `cmd/tfrcheck` they are local variables inside `run()`:

```go
client := faa.NewClient()
cache  := faa.NewDetailCache(client, faa.DefaultCacheTTL)
f, _   := filter.New(cfg.FilterMode, region, cache)
```

They are long-lived, so by the receiver/parameter rule they become fields:

```go
type Activities struct {
    Telegram telegram.Poster
    FAA      *faa.Client
    Filter   *filter.Filter
}
```

**Step 2 — define the output.**

```go
type TFRSnapshot struct {
    TFR         *faa.TFR `json:"tfr"`
    Fingerprint string   `json:"fingerprint"`
}

type FetchAndFilterOutput struct {
    Matches  []TFRSnapshot `json:"matches"`
    SeenIDs  []string      `json:"seen_ids"`
    ListSize int           `json:"list_size"`
}
```

Two parts of that are not obvious.

*Why a fingerprint rather than just the TFR?* Because the poller runs every five
minutes and something has to answer "is this the same TFR I saw last time?":

```
10:00  poll → TFR 6/5678, 5 NM radius
10:05  poll → TFR 6/5678, 5 NM radius     ← unchanged, say nothing
10:10  poll → TFR 6/5678, 12 NM radius    ← amended, post an update
```

Comparing two `*faa.TFR` values deeply means walking nested slices of shapes and
comparing floats — fiddly and easy to get subtly wrong. `faa.TFR.Fingerprint()`
already hashes the parts a subscriber would care about (times, altitudes,
geometry) into a short string, so the comparison collapses to:

```go
if incoming.Fingerprint != current.Fingerprint { /* amended */ }
```

`TFRSnapshot` bundles the two so the hash travels with the TFR — through
activity returns, through signals, into workflow state.

*Why `SeenIDs` as well as `Matches`?* It is every NOTAM id in the list, matched
or not. The FAA never announces a cancellation — a NOTAM simply stops appearing.
So "present in the list" is the only cancellation signal there is, and Part 8
needs the full set to spot what vanished. `filter.Result` already gives you
both fields.

**Step 3 — write the body.** It is nearly a copy of `run()` in `cmd/tfrcheck`,
minus the printing, plus converting `res.Matches` into `[]TFRSnapshot`.

**Step 4 — verify it.** Extend your test file: build a `faa.Client`, a
`faa.DetailCache` and a `filter.Filter` the way `cmd/tfrcheck` does, call the
activity, and print what comes back. That hits the live FAA endpoint, so it is a
slow test — fine for now.

<details>
<summary><strong>Walkthrough</strong> — open this if you would rather be led through it</summary>

<br>

**The signature.**

```go
func (a *Activities) FetchAndFilterTFRs(ctx context.Context) (*FetchAndFilterOutput, error) {
```

No input parameter: a poll takes no arguments, it just asks "what is out there?"

**Fetch.**

```go
	entries, err := a.FAA.FetchList(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch FAA list: %w", err)
	}
```

`a.FAA` is the field you added in step 1. `ctx` passes straight through so the
activity's `StartToCloseTimeout` can actually reach the HTTP request.

`%w` wraps rather than flattens, so the original error stays inspectable by
`errors.As` higher up. Worth making a habit.

**Filter.**

```go
	res, err := a.Filter.Apply(ctx, entries)
	if err != nil {
		return nil, fmt.Errorf("filter TFRs: %w", err)
	}
```

`Apply` does the work you already watched happen in `tfrcheck`: narrow to
candidates, fetch each detail XML, run the geometry test. It returns a
`*filter.Result`:

```go
type Result struct {
    Matches []Match    // each Match has .Entry, .TFR and .Reason
    SeenIDs []string
    Errors  []error    // per-NOTAM failures that did NOT abort the poll
}
```

**Convert.**

`filter.Match` is not what the workflow wants — it carries a `Reason` string for
logs and no fingerprint. So translate:

```go
	out := &FetchAndFilterOutput{
		SeenIDs:  res.SeenIDs,
		ListSize: len(entries),
	}

	for _, m := range res.Matches {
		// res.Matches is []filter.Match, so m is a filter.Match. Go infers
		// that from the range, which is why the type name appears nowhere.
		out.Matches = append(out.Matches, TFRSnapshot{  // ← the translation
			TFR:         m.TFR,
			Fingerprint: m.TFR.Fingerprint(),
		})
	}

	return out, nil
}
```

`out.Matches` starts as a nil slice; `append` handles that, so no `make` needed.

That loop body is the translation step, and it is worth looking at with both
types side by side:

```go
// filter.Match — what the filter package produces
type Match struct {
    Entry  faa.ListEntry   // dropped
    TFR    *faa.TFR        // kept
    Reason string          // dropped: it exists for logs
}

// TFRSnapshot — what you hand to Temporal
type TFRSnapshot struct {
    TFR         *faa.TFR   // kept
    Fingerprint string     // computed here
}
```

Keep one field, drop two, add one. The idea: **`filter.Match` is an internal
shape, `TFRSnapshot` is your wire format.** Once it crosses into Temporal it is
serialised into history, so you want to control exactly what goes in rather than
exporting whatever the filter package happens to use today.

> Types you never wrote down are everywhere in Go, because `:=` and `range`
> infer them. Hover a variable in VS Code to see what gopls thinks it is, or
> print `%T`:
>
> ```go
> t.Logf("%T", m)   // filter.Match
> ```

**Test it.**

```go
func TestFetchAndFilterTFRs(t *testing.T) {
	region, err := geo.LoadRegion("../../configs/front_range.geojson", 0)
	if err != nil {
		t.Fatal(err)
	}

	client := faa.NewClient()
	cache := faa.NewDetailCache(client, faa.DefaultCacheTTL)
	f, err := filter.New(config.FilterFrontRange, region, cache)
	if err != nil {
		t.Fatal(err)
	}

	a := &Activities{FAA: client, Filter: f}

	out, err := a.FetchAndFilterTFRs(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	t.Logf("list=%d  matches=%d  seen=%d", out.ListSize, len(out.Matches), len(out.SeenIDs))
	for _, m := range out.Matches {
		t.Logf("%s  fingerprint=%s", m.TFR.NotamID, m.Fingerprint)
	}
}
```

The path is `../../configs/...` because tests run with the working directory set
to their own package directory, here `internal/activities/`.

```bash
go test -v ./internal/activities/ -run TestFetchAndFilter
```

This hits the live FAA endpoint, so expect a couple of seconds. `matches=0` is
a normal result — `list=95 matches=0 seen=95` proves it worked.

</details>

---

## Part 2 — Your first workflow

Create `internal/workflows/lifecycle.go`:

```go
package workflows

import (
    "time"

    "go.temporal.io/sdk/workflow"

    "github.com/chithihuynh/tfrNotification/internal/activities"
    "github.com/chithihuynh/tfrNotification/internal/telegram"
)

type LifecycleInput struct {
    NotamID  string                 `json:"notam_id"`
    Snapshot activities.TFRSnapshot `json:"snapshot"`
}

func TFRLifecycleWorkflow(ctx workflow.Context, in LifecycleInput) error {
    actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
        StartToCloseTimeout: 2 * time.Minute,
    })

    text := telegram.FormatNew(in.Snapshot.TFR, workflow.Now(ctx).UTC())

    var out activities.PostMessageOutput
    err := workflow.ExecuteActivity(actx, "PostMessage", activities.PostMessageInput{
        Text: text,
    }).Get(ctx, &out)
    if err != nil {
        return err
    }

    workflow.GetLogger(ctx).Info("announced", "message_id", out.MessageID)
    return nil
}
```

Note `workflow.Context`, not `context.Context` — a different type entirely. It
carries the workflow's deterministic clock and scheduler.

`ExecuteActivity` returns a `Future`. Calling `.Get` blocks the workflow until
the activity completes. "Blocks" here does not mean a thread is parked for five
days — if the workflow is waiting, the worker can evict it from memory entirely
and reconstruct it later.

`StartToCloseTimeout` is mandatory. Temporal refuses to run an activity without
one, because an activity with no timeout that hangs would block forever.

### The determinism rule, concretely

Inside workflow code:

| Never | Instead |
|---|---|
| `time.Now()` | `workflow.Now(ctx)` |
| `time.Sleep()` | `workflow.Sleep(ctx, d)` |
| `rand.Int()` | `workflow.SideEffect` |
| `uuid.New()` | `workflow.SideEffect` |
| `http.Get()` | an activity |
| reading a file | an activity |
| `go func(){}` | `workflow.Go(ctx, ...)` |
| `select` over channels | `workflow.NewSelector(ctx)` |

Ranging over a Go map in workflow code is also a hazard — map iteration order is
randomised, so two replays can take different paths. Sort the keys first.

---

## Part 3 — The worker

Create `cmd/worker/main.go`. Here is the whole file, with the dependency wiring
left for you — you have written it twice already, in `cmd/tfrcheck` and in your
test helper.

```go
package main

import (
	"log/slog"
	"os"

	// Embeds the timezone database so America/Denver resolves even on a
	// container with no system tzdata. Message formatting needs it.
	_ "time/tzdata"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/config"
	"github.com/chithihuynh/tfrNotification/internal/faa"
	"github.com/chithihuynh/tfrNotification/internal/filter"
	"github.com/chithihuynh/tfrNotification/internal/geo"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
	"github.com/chithihuynh/tfrNotification/internal/workflows"
)

// Activity and workflow names.
//
// Temporal writes these strings into every workflow's event history, so they
// are persisted data rather than just code. Renaming the Go CONSTANT is free;
// changing its STRING VALUE breaks any execution already running, which will
// resume looking for a name nothing answers to. See the note below.
const (
	LifecycleWorkflowType = "TFRLifecycleWorkflow"
	PostMessageName       = "PostMessage"
	FetchAndFilterName    = "FetchAndFilterTFRs"
)

// main does nothing but report failure. The real work is in run(), because
// os.Exit skips deferred calls — including the c.Close() below.
func main() {
	if err := run(); err != nil {
		slog.Error("worker exited with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, warnings, err := config.Load()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)
	for _, w := range warnings {
		log.Warn(w)
	}

	telegram.SetRegionLabel(cfg.RegionLabel)

	// --- your dependencies -------------------------------------------------
	// Same construction as cmd/tfrcheck: the region (front_range mode only),
	// an faa.Client, a faa.DetailCache, and a filter.Filter. Then pick a
	// telegram.Poster: NewDryRunClient when cfg.DryRun, else NewClient.
	var region *geo.Region
	if cfg.FilterMode == config.FilterFrontRange {
		region, err = geo.LoadRegion(cfg.RegionGeoJSONPath, cfg.RegionBufferNM)
		if err != nil {
			return err
		}
	}

	faaClient := faa.NewClient()
	cache := faa.NewDetailCache(faaClient, faa.DefaultCacheTTL)

	f, err := filter.New(cfg.FilterMode, region, cache)
	if err != nil {
		return err
	}

	var poster telegram.Poster
	if cfg.DryRun {
		log.Warn("DRY_RUN is enabled: messages will be logged, not posted")
		poster = telegram.NewDryRunClient(log)
	} else {
		poster = telegram.NewClient(cfg.TelegramBotToken, cfg.TelegramChannelID, log)
	}

	// --- connect to Temporal ----------------------------------------------
	c, err := client.Dial(client.Options{
		HostPort:  cfg.TemporalHostPort,
		Namespace: cfg.TemporalNamespace,
	})
	if err != nil {
		return err
	}
	defer c.Close()

	acts := &activities.Activities{
		Telegram: poster,
		FAA:      faaClient,
		Filter:   f,
	}

	// --- register and run -------------------------------------------------
	w := worker.New(c, cfg.TemporalTaskQueue, worker.Options{})

	w.RegisterWorkflowWithOptions(workflows.TFRLifecycleWorkflow,
		workflow.RegisterOptions{Name: LifecycleWorkflowType})

	w.RegisterActivityWithOptions(acts.PostMessage,
		activity.RegisterOptions{Name: PostMessageName})
	w.RegisterActivityWithOptions(acts.FetchAndFilterTFRs,
		activity.RegisterOptions{Name: FetchAndFilterName})

	log.Info("worker starting",
		"task_queue", cfg.TemporalTaskQueue,
		"filter_mode", cfg.FilterMode,
		"dry_run", cfg.DryRun)

	// Blocks until SIGINT or SIGTERM. InterruptCh handles the signals and
	// returns the <-chan interface{} that Run expects.
	return w.Run(worker.InterruptCh())
}
```

Four things in there are new.

**`client.Dial`** opens a gRPC connection to the server. `defer c.Close()` is why
`main` delegates to `run` — `os.Exit` would skip it.

**`worker.New(c, taskQueue, ...)`** creates the worker and binds it to a task
queue. Nothing is registered yet.

**`Register…WithOptions`** fills the registry that maps names to functions. This
is what makes the `"PostMessage"` string in your workflow resolve to the method
you wrote in Part 1. Until this line exists, your real activity is wired to
nothing.

**`w.Run(worker.InterruptCh())`** starts polling and blocks. `InterruptCh`
returns a channel that closes on SIGINT or SIGTERM, so Ctrl+C shuts the worker
down cleanly rather than killing it mid-activity.

### Why the names are strings, and why that matters

Without the `Name` option the SDK derives the name from the Go function
identifier. Passing it explicitly decouples the two, so you can rename the Go
function freely.

The reason to care is that **these strings get written into workflow history**,
which makes them persisted data rather than code:

```go
const PostMessageName = "PostMessage"
//    └─ Go identifier ┘  └─ string value ┘
//       internal;           written into history;
//       rename freely       changing this breaks things
```

Here is what "breaks things" means concretely. Say a wildfire TFR has been
running for two weeks. Its history contains:

```
ActivityTaskScheduled { activityType: "PostMessage" }
```

You decide that was a bad name, change the value to `"SendMessage"`, and deploy:

1. the new worker registers the activity as `"SendMessage"`
2. the two-week-old workflow wakes up — a timer fired, or a signal arrived
3. Temporal replays its history, which says to run `"PostMessage"`
4. the worker looks up `"PostMessage"` in its registry and does not find it
5. `unable to find activityType=PostMessage` — the workflow is stuck

It is *orphaned*: still alive, still in the database, referencing a name nothing
answers to. The same applies to `LifecycleWorkflowType`, which records which
workflow function to replay.

The nasty part is that **nothing fails at deploy time**. Tests pass, new
workflows work, and only the old ones break — quietly, whenever they next wake
up. For a three-week wildfire TFR that could be a fortnight after you shipped.

So what are the constants actually for? Only stopping you from **typo-ing** the
name in the two places it appears — once in the workflow, once in the worker.

If you genuinely must rename one, register **both** for a while:

```go
w.RegisterActivityWithOptions(acts.PostMessage,
	activity.RegisterOptions{Name: "PostMessage"})   // old, for in-flight runs
w.RegisterActivityWithOptions(acts.PostMessage,
	activity.RegisterOptions{Name: "SendMessage"})   // new
```

Deploy that, wait for every old execution to finish, then delete the old line.

> These constants live in `cmd/worker/main.go` for now, which is fine while
> there is one binary. Part 8 moves them into `internal/activities/contract.go`,
> because the poller's activities need them too and a `cmd/` package cannot be
> imported.

### Checkpoint

Start the worker, then from another terminal:

```bash
temporal workflow start \
  --task-queue tfr-notifier \
  --type TFRLifecycleWorkflow \
  --workflow-id test-1 \
  --input '{"notam_id":"6/0000","snapshot":{"tfr":{"notam_id":"6/0000","type":"HAZARDS","cfr":"91.137","city":"Boulder","state":"CO","start":"2026-01-01T00:00:00Z","areas":[{"name":"A","lower":{"value":0,"ref":"AGL"},"upper":{"value":3000,"ref":"AGL"},"shapes":[{"kind":"circle","center":[-105.27,40.01],"radius_nm":3}]}]},"fingerprint":"test"}}'
```

Run with `DRY_RUN=true` so nothing tries to reach Telegram. You should see the
formatted message in the worker log.

Now open http://localhost:8233 and look at the event history. You will see
`WorkflowExecutionStarted`, `ActivityTaskScheduled`, `ActivityTaskCompleted`,
`WorkflowExecutionCompleted`. **That list is the durable state.** Get used to
reading it; when something behaves oddly, the history tells you exactly what the
workflow actually decided.

---

## Part 4 — Durable timers

A TFR starts in the future. Post "now ACTIVE" when it does.

The whole of `internal/workflows/lifecycle.go` at the end of this part:

```go
package workflows

import (
	"time"

	"go.temporal.io/sdk/workflow"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
)

type LifecycleInput struct {
	NotamID  string                 `json:"notam_id"`
	Snapshot activities.TFRSnapshot `json:"snapshot"`

	// True when the TFR had not started yet at the moment we announced it, so
	// there is still a start transition to report. See the exercise below.
	AnnouncedBeforeStart bool `json:"announced_before_start,omitempty"`
}

func TFRLifecycleWorkflow(ctx workflow.Context, in LifecycleInput) error {
	log := workflow.GetLogger(ctx)
	tfr := in.Snapshot.TFR

	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
	})

	// --- 1. Announce -------------------------------------------------------

	now := workflow.Now(ctx).UTC()

	// Had the TFR not started yet at the moment we announced it? If so there is
	// a start transition still coming, which deserves its own message.
	//
	// Capture this BEFORE the sleep. Afterwards the clock has moved past the
	// start time and re-asking would always answer no.
	announcedBeforeStart := now.Before(tfr.Start)

	newText := telegram.FormatNew(tfr, now)

	newInput := activities.PostMessageInput{
		Text: newText,
	}

	newFuture := workflow.ExecuteActivity(actx, "PostMessage", newInput)

	var newOut activities.PostMessageOutput

	err := newFuture.Get(ctx, &newOut)
	if err != nil {
		return err
	}

	// The first message is the thread root. Every follow-up replies to it.
	rootMessageID := newOut.MessageID

	log.Info("announced TFR",
		"notam_id", in.NotamID,
		"root_message_id", rootMessageID,
		"before_start", announcedBeforeStart)

	// --- 2. Wait for the start time ---------------------------------------

	if announcedBeforeStart {
		// How long until it starts?
		untilStart := tfr.Start.Sub(workflow.Now(ctx))

		log.Info("sleeping until the TFR starts", "duration", untilStart)

		// This is the durable wait. It can be days. See below.
		err = workflow.Sleep(ctx, untilStart)
		if err != nil {
			return err
		}

		// --- 3. Announce that it is now active ----------------------------

		activeText := telegram.FormatActive(tfr)

		activeInput := activities.PostMessageInput{
			Text:    activeText,
			ReplyTo: rootMessageID,
		}

		activeFuture := workflow.ExecuteActivity(actx, "PostMessage", activeInput)

		var activeOut activities.PostMessageOutput

		err = activeFuture.Get(ctx, &activeOut)
		if err != nil {
			return err
		}

		log.Info("TFR became active",
			"notam_id", in.NotamID,
			"message_id", activeOut.MessageID)
	}

	return nil
}
```

Three things to notice.

**`workflow.Sleep` for five days is genuinely free.** No thread is parked. The
worker does not hold the workflow in memory at all — Temporal records a timer and
reconstructs the workflow when it fires. You can shut every worker down for the
whole five days, start one back up, and the message still goes out.

This is the single most useful thing Temporal gives you, and it is one line.

**`ReplyTo: rootMessageID`** threads the follow-up under the announcement. That
id came back from the first activity and lives in an ordinary local variable —
which survives a crash because replay re-runs the function and feeds the
recorded activity result back in.

**`workflow.Sleep` returns an error**, which is easy to skip past. It is
non-nil if the workflow is cancelled while sleeping, and ignoring it means
carrying on inside a workflow that has been told to stop.

### Exercise

Handle the TFR that is *already* active when you first see it — a wildfire that
has been burning for a week. It should get the announcement, but not a separate
"now ACTIVE" message, because the announcement already said "In effect now".

**This is where I got it wrong.** My first version asked the wrong question:

```go
// WRONG
if in.Snapshot.TFR.IsActiveAt(workflow.Now(ctx).UTC()) {
	// post the ACTIVE message
}
```

"Is it active *now*?" is true for any TFR currently in force — including one that
was already burning before we ever saw it. Real output from that bug:

```
🔥 New TFR — Front Range ... Status: In effect now (since Mon Sep 14, 6:00 AM MDT)
🟢 TFR now ACTIVE — Pagosa Springs, CO          <- says the same thing twice
```

The right question is "was there still a transition coming when we announced
it?" — which you have to record *at announcement time*:

```go
now := workflow.Now(ctx).UTC()
announcedBeforeStart := now.Before(in.Snapshot.TFR.Start)
```

and then gate the ACTIVE message on that:

```go
if announcedBeforeStart {
	// sleep, then post the ACTIVE message
}
```

Capturing it later does not work, because by then the clock has moved past the
start time and the answer is always false. Like remembering whether it was
raining when you left the house — standing in the rain later tells you nothing
about earlier.

> The reference implementation writes this as
> `if s.announcedBeforeStart && !s.posted(telegram.StepActive)`. That second
> check is idempotency tracking from Part 7 and does not exist yet — ignore it
> until then. At this stage the boolean alone is the whole fix.

---

## Part 5 — Signals

A TFR can be cancelled. The FAA does not announce cancellations; the NOTAM just
stops appearing in the list. Something outside the workflow needs to tell it.

That is a **signal**: an asynchronous message delivered to a running workflow,
recorded durably in its history.

Send one from the CLI like this — you will use it to test:

```bash
temporal workflow signal --workflow-id test-soon \
  --name tfr-removed --input '{"reason":"gone from the list"}'
```

### Waiting for whichever comes first

Part 4 you knew exactly when to wake up, so one `workflow.Sleep` did the job.
Here you do **not** know whether a cancellation will arrive, or when. You need
whichever happens first: the expiry timer, or the signal.

In plain Go that is `select`. In workflow code it is `workflow.Selector`.

Here is the whole of `internal/workflows/lifecycle.go` at the end of this part:

```go
package workflows

import (
	"time"

	"go.temporal.io/sdk/workflow"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
)

// SignalRemoved is sent when the NOTAM has dropped out of the FAA list, meaning
// it was cancelled or has already ended. Signal names are wire format, exactly
// like activity names.
const SignalRemoved = "tfr-removed"

// RemovedSignal is the payload. Like an activity input it is serialised to JSON,
// so it needs tags.
type RemovedSignal struct {
	Reason string `json:"reason"`
}

type LifecycleInput struct {
	NotamID  string                 `json:"notam_id"`
	Snapshot activities.TFRSnapshot `json:"snapshot"`
}

func TFRLifecycleWorkflow(ctx workflow.Context, in LifecycleInput) error {
	log := workflow.GetLogger(ctx)
	tfr := in.Snapshot.TFR

	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
	})

	// Get the signal channel BEFORE anything else. A signal that arrives while
	// we are still posting is buffered on this channel, so as long as the
	// channel exists we cannot miss one.
	removedCh := workflow.GetSignalChannel(ctx, SignalRemoved)

	// --- 1. Announce -------------------------------------------------------

	now := workflow.Now(ctx).UTC()

	// Had the TFR not started yet when we announced it? Captured here because
	// after the sleep below the clock is past the start time.
	announcedBeforeStart := now.Before(tfr.Start)

	newInput := activities.PostMessageInput{
		Text: telegram.FormatNew(tfr, now),
	}

	newFuture := workflow.ExecuteActivity(actx, "PostMessage", newInput)

	var newOut activities.PostMessageOutput

	err := newFuture.Get(ctx, &newOut)
	if err != nil {
		return err
	}

	// The first message is the thread root. Every follow-up replies to it.
	rootMessageID := newOut.MessageID

	log.Info("announced TFR",
		"notam_id", in.NotamID,
		"message_id", rootMessageID,
		"before_start", announcedBeforeStart)

	// --- 2. Wait for the start time, then say it is active -----------------

	if announcedBeforeStart {
		untilStart := tfr.Start.Sub(workflow.Now(ctx))

		log.Info("sleeping until the TFR starts", "duration", untilStart)

		err = workflow.Sleep(ctx, untilStart)
		if err != nil {
			return err
		}

		activeInput := activities.PostMessageInput{
			Text:    telegram.FormatActive(tfr),
			ReplyTo: rootMessageID,
		}

		activeFuture := workflow.ExecuteActivity(actx, "PostMessage", activeInput)

		var activeOut activities.PostMessageOutput

		err = activeFuture.Get(ctx, &activeOut)
		if err != nil {
			return err
		}

		log.Info("TFR became active",
			"notam_id", in.NotamID,
			"message_id", activeOut.MessageID,
			"reply_to", rootMessageID)
	}

	// --- 3. Wait for the end, or for a cancellation ------------------------

	// A cancellable context just for the timer, so it can be released
	// afterwards rather than left armed.
	timerCtx, cancelTimer := workflow.WithCancel(ctx)
	defer cancelTimer()

	sel := workflow.NewSelector(ctx)

	// Flags the callbacks below set. Select itself does not tell you which
	// branch ran, so the callbacks have to record it.
	var timerFired bool
	var gotRemoved bool
	var removed RemovedSignal

	// Only arm a timer if the TFR actually has an end time. A wildfire filed
	// "until further notice" has End == nil, so it waits on the signal alone
	// and stays open for as long as the fire burns.
	if tfr.HasEnd() {
		untilEnd := tfr.End.Sub(workflow.Now(ctx))

		log.Info("waiting for the TFR to end", "duration", untilEnd)

		// Like ExecuteActivity, NewTimer returns a Future immediately.
		timer := workflow.NewTimer(timerCtx, untilEnd)

		sel.AddFuture(timer, func(f workflow.Future) {
			// Careful: CANCELLING a timer also resolves its future, with an
			// error. Only a nil error means the deadline genuinely arrived.
			if f.Get(timerCtx, nil) == nil {
				timerFired = true
			}
		})
	} else {
		log.Info("TFR has no end time; waiting for removal only",
			"notam_id", in.NotamID)
	}

	sel.AddReceive(removedCh, func(c workflow.ReceiveChannel, _ bool) {
		c.Receive(ctx, &removed)
		gotRemoved = true
	})

	// Blocks until exactly one branch fires. Its callback runs, then Select
	// returns. The other branch does not run. This wait can be weeks.
	sel.Select(ctx)

	// Release the timer so it does not stay armed in history.
	cancelTimer()

	// --- 4. Say how it finished --------------------------------------------

	var closingText string

	switch {
	case gotRemoved:
		closingText = telegram.FormatCancelled(tfr)
		log.Info("TFR removed from the FAA list",
			"notam_id", in.NotamID, "reason", removed.Reason)

	case timerFired:
		closingText = telegram.FormatEnded(tfr)
		log.Info("TFR reached its end time", "notam_id", in.NotamID)

	default:
		// Select returned without either branch claiming it, which normally
		// means the workflow itself was cancelled.
		log.Warn("selector resolved with no branch", "notam_id", in.NotamID)
		closingText = telegram.FormatEnded(tfr)
	}

	closingInput := activities.PostMessageInput{
		Text:    closingText,
		ReplyTo: rootMessageID,
	}

	closingFuture := workflow.ExecuteActivity(actx, "PostMessage", closingInput)

	var closingOut activities.PostMessageOutput

	err = closingFuture.Get(ctx, &closingOut)
	if err != nil {
		return err
	}

	log.Info("TFR lifecycle complete",
		"notam_id", in.NotamID,
		"message_id", closingOut.MessageID)

	return nil
}
```

### The shape of what changed

Part 4 had one thing to wait for, so one `Sleep` did the job:

```
  announce
      │
      ▼
  ┌──────────────────────┐
  │ workflow.Sleep(120h) │   one thing to wait for.
  │                      │   CANNOT be interrupted.
  └──────────────────────┘
      │
      ▼
  post ACTIVE
      │
      ▼
    done
```

Part 5 has two waits, and each watches two things at once:

```
  announce
      │
      ▼
  ╔═══ WAIT 1 ═══ startSel.Select(ctx) ══════════╗
  ║                                              ║
  ║   ┌──────────────────┐   ┌────────────────┐  ║
  ║   │ start timer 120h │   │   removedCh    │  ║
  ║   │   (a Future)     │   │  (a channel)   │  ║
  ║   └──────────────────┘   └────────────────┘  ║
  ║        whichever happens first wins          ║
  ╚══════════════════════════════════════════════╝
         │                          │
   timer won                  signal won
   reachedStart=true          removedWhileWaiting=true
         │                          │
         ▼                          ▼
   post ACTIVE                post CANCELLED
         │                          │
         ▼                          ▼
  ╔═══ WAIT 2 ═══ sel.Select(ctx) ═══════════╗  done  ← early return
  ║                                          ║
  ║   ┌─────────────────┐  ┌──────────────┐  ║
  ║   │ end timer 6h30m │  │  removedCh   │  ║
  ║   │ ONLY IF HasEnd  │  │   always     │  ║
  ║   └─────────────────┘  └──────────────┘  ║
  ╚══════════════════════════════════════════╝
         │                          │
   timerFired=true            gotRemoved=true
         │                          │
         ▼                          ▼
   post ENDED                 post CANCELLED
         │                          │
         └──────────┬───────────────┘
                    ▼
                  done
```

The behavioural change is the one that matters: **a removal signal can now
interrupt a wait.** `workflow.Sleep` ignored signals entirely, so a game called
off three days before kickoff still got announced as active, and only then
cancelled.

### Future vs Selector

These are two different things and it is easy to conflate them.

**A Future is one claim ticket.** It exists the instant you ask for it; the
thing it represents happens later.

```
timer := workflow.NewTimer(ctx, 5*time.Minute)

   returns instantly ──► [ticket]
                            ⋮  5 minutes pass
                         [RESOLVED]
```

**A Selector watches several tickets at once** and wakes you when any one of them
resolves.

```
sel.AddFuture(startTimer, func(f){ reachedStart = true })            ← ticket 1
sel.AddReceive(removedCh, func(c,_){ removedWhileWaiting = true })   ← ticket 2

sel.Select(ctx)     ◄── BLOCKS HERE. the only blocking line.
                        when one resolves, its callback runs,
                        then Select returns — with NO value

switch {            ◄── read the flags to learn which one it was
case removedWhileWaiting: ...
case reachedStart:        ...
}
```

Two buzzers on the table. `Select` waits for either to go off, presses it, and
hands control back. You check which buzzer is lit.

That is why the flag dance exists: `Select` means "wake me when something
happens", not "tell me what happened". It returns nothing at all, so the
callbacks have to leave a mark.

### Why the callbacks take a parameter

This trips people up:

```go
startSel.AddFuture(startTimer, func(f workflow.Future) {
	if f.Get(startCtx, nil) == nil {
		reachedStart = true
	}
})
```

Why is the callback handed a `Future` when `startTimer` is already in scope? And
why call `Get` at all, if the selector has already told us it resolved?

**Why `Get`:** because *resolved* does not mean *succeeded*. A timer future
resolves in two situations:

| What happened | `Get` returns |
|---|---|
| the deadline arrived | `nil` |
| the timer was **cancelled** | an error |

Without the `== nil` check, cancelling the timer would look exactly like the TFR
starting — and you would post ACTIVE on every signal.

**Why a parameter:** in your code it is redundant. These two are identical,
because `f` *is* `startTimer`:

```go
startSel.AddFuture(startTimer, func(f workflow.Future) {
	if f.Get(startCtx, nil) == nil { reachedStart = true }
})

startSel.AddFuture(startTimer, func(workflow.Future) {
	if startTimer.Get(startCtx, nil) == nil { reachedStart = true }
})
```

The API takes a parameter for the case where it is *not* redundant — adding many
futures in a loop, where you want "whichever one fired" rather than a specific
named variable:

```go
for _, task := range tasks {
	fut := workflow.ExecuteActivity(actx, "DoThing", task)

	sel.AddFuture(fut, func(f workflow.Future) {
		// f is THIS iteration's future, handed to you. No working out
		// which variable to capture.
		var out Result
		if f.Get(ctx, &out) == nil {
			results = append(results, out)
		}
	})
}
```

It also lets you define one named callback and reuse it across several
`AddFuture` calls.

`AddReceive` works the same way, handing you the channel:

```go
startSel.AddReceive(removedCh, func(c workflow.ReceiveChannel, _ bool) {
	c.Receive(ctx, &removed)     // c == removedCh
})
```

The `_ bool` is "was the channel closed". Ignored here, because signal channels
never close.

### Four details worth pausing on

**`GetSignalChannel` is three things away from receiving a signal**, and keeping
them apart clears up most confusion:

```go
removedCh := workflow.GetSignalChannel(ctx, SignalRemoved)
```
"Give me the handle to my `tfr-removed` mailbox." Does not block, does not look
inside, does not take anything out.

```go
sel.AddReceive(removedCh, ...);  sel.Select(ctx)
```
"Wake me when something is in that mailbox."

```go
c.Receive(ctx, &removed)
```
"Take the next item out and decode it."

Signals are **buffered by signal name**, so one that arrives while the workflow
is busy posting a message simply waits until the next `Select` looks. The SDK
buffers them whether or not you have called `GetSignalChannel` yet — so getting
the channel at the top is for readability, not to avoid losing anything.

### Where this sits in the whole flow

The whole journey of one TFR, from the fire starting to the last message. `✅` is
built by the end of Part 5, `⬜` is still to come.

```
╔═ THE REAL WORLD ════════════════════════════════════════════════════╗
║  A wildfire starts 15 NM west of Fort Collins.                      ║
║  The FAA files NOTAM 6/5678: 5 NM radius, surface to 12,000 ft,      ║
║  effective immediately, NO end time.                                 ║
╚══════════════════════════════╤══════════════════════════════════════╝
                               │
                               ▼
        GET https://tfr.faa.gov/tfrapi/exportTfrList
        now contains {"notam_id":"6/5678","state":"CO", ...}
                               │
╔═ YOUR SERVICE ═══════════════╪══════════════════════════════════════╗
║                              ▼                                      ║
║  ⬜ Temporal Schedule fires, every 5 minutes            Part 10     ║
║                              │                                      ║
║  ⬜ PollerWorkflow                                      Part 8      ║
║                              │                                      ║
║  ✅ FetchAndFilterTFRs                                  Part 1      ║
║       fetch the list → narrow to CO and neighbours →                ║
║       fetch detail XML → geometry test                              ║
║       "6/5678 overlaps the Front Range"                             ║
║                              │                                      ║
║  ⬜ SignalWithStartWorkflow, id = "tfr-6_5678"          Part 8      ║
║       (right now YOU do this with temporal workflow start)          ║
║                              │                                      ║
║  ┌───────────────────────────▼──────────────────────────────────┐   ║
║  │  TFRLifecycleWorkflow      id = tfr-6_5678                   │   ║
║  │  one per TFR, lives as long as the TFR does                  │   ║
║  │                                                              │   ║
║  │  ✅ post "🔥 New TFR"              ──► Telegram    Part 2    │   ║
║  │       │                                                      │   ║
║  │  ✅ WAIT 1  start timer  ⟋  removal signal         Part 5    │   ║
║  │       │         (skipped if already in effect)               │   ║
║  │       │                                                      │   ║
║  │  ✅ post "🟢 now ACTIVE"            ──► Telegram   Part 4    │   ║
║  │       │                                                      │   ║
║  │  ✅ WAIT 2  end timer  ⟋  removal signal    ◄══ YOU ARE HERE │   ║
║  │       │     (no end time → no timer, signal only)            │   ║
║  │       │                                                      │   ║
║  │  ✅ post "✅ ended"  or  "❌ cancelled"  ──► Telegram        │   ║
║  │       │                                                      │   ║
║  │  ⬜ "✏️ updated" on a modification               Part 6      │   ║
║  │  ⬜ never post the same step twice               Part 7      │   ║
║  │  ⬜ restart when history grows too large         Part 11     │   ║
║  │       │                                                      │   ║
║  │     done                                                     │   ║
║  └──────────────────────────────────────────────────────────────┘   ║
╚═════════════════════════════════════════════════════════════════════╝
```

### WAIT 1 and WAIT 2 in the code

The two boxes in that diagram are the two selectors in `lifecycle.go`. They are
the only places the workflow blocks for a long time.

**WAIT 1** — inside `if announcedBeforeStart`. Waits for the start time, unless
the TFR is withdrawn first:

```go
		startCtx, cancelStart := workflow.WithCancel(ctx)
		startTimer := workflow.NewTimer(startCtx, untilStart)

		var reachedStart bool
		var removedWhileWaiting bool

		startSel := workflow.NewSelector(ctx)

		startSel.AddFuture(startTimer, func(f workflow.Future) {
			if f.Get(startCtx, nil) == nil {
				reachedStart = true
			}
		})
		startSel.AddReceive(removedCh, func(c workflow.ReceiveChannel, _ bool) {
			c.Receive(ctx, &removed)
			removedWhileWaiting = true
		})

		startSel.Select(ctx)        // ◄══ WAIT 1 blocks here
		cancelStart()
```

Two ways out: `reachedStart` → post ACTIVE and carry on to WAIT 2.
`removedWhileWaiting` → post CANCELLED and `return nil` immediately, because
there is no ACTIVE message and no end to wait for.

**WAIT 2** — after the `if`, reached by every TFR. Waits for the expiry time,
unless the TFR is withdrawn first:

```go
	timerCtx, cancelTimer := workflow.WithCancel(ctx)
	defer cancelTimer()

	sel := workflow.NewSelector(ctx)

	var timerFired bool
	var gotRemoved bool

	if tfr.HasEnd() {
		untilEnd := tfr.End.Sub(workflow.Now(ctx))
		timer := workflow.NewTimer(timerCtx, untilEnd)

		sel.AddFuture(timer, func(f workflow.Future) {
			if f.Get(timerCtx, nil) == nil {
				timerFired = true
			}
		})
	}
	// NO else-branch timer: a TFR with no end time arms nothing here.

	sel.AddReceive(removedCh, func(c workflow.ReceiveChannel, _ bool) {
		c.Receive(ctx, &removed)
		gotRemoved = true
	})

	sel.Select(ctx)             // ◄══ WAIT 2 blocks here
	cancelTimer()
```

Two ways out: `timerFired` → post ENDED. `gotRemoved` → post CANCELLED. Either
way the workflow then completes.

### A timer is not a signal

Easy to lump together, because both end a wait. They are different kinds of
thing:

```go
startSel.AddFuture(startTimer, ...)   // a TIMER  — time-based, YOU armed it
startSel.AddReceive(removedCh, ...)   // a SIGNAL — event-based, from OUTSIDE
```

| | Timer | Signal |
|---|---|---|
| Created by | your workflow, with `NewTimer` | someone else, from outside |
| Fires because | a known moment arrived | something happened in the world |
| Predictable? | yes — you computed the duration | no — may never arrive at all |
| In this project | `tfr.Start`, `*tfr.End` | the FAA withdrew the NOTAM |
| Watched with | `AddFuture` | `AddReceive` |

In Temporal, **"signal" means specifically the external message sent to a
running workflow.** A timer is not a signal; it is something you scheduled
yourself. The word covering both is a **branch** of the selector.

So WAIT 1 has two branches, not two signals:

| WAIT 1 branch | What it means in the real world | Sets | Then |
|---|---|---|---|
| timer fires | the start time arrived | `reachedStart` | post ACTIVE, continue to WAIT 2 |
| signal arrives | withdrawn before it ever started | `removedWhileWaiting` | post CANCELLED, `return nil` |

WAIT 2 has the same two kinds of branch, with different meanings:

| WAIT 2 branch | What it means in the real world | Sets | Then |
|---|---|---|---|
| timer fires | the expiry time arrived | `timerFired` | post ENDED, finish |
| signal arrives | withdrawn, early or late | `gotRemoved` | post CANCELLED, finish |

…except that **WAIT 2's timer branch is conditional**:

```go
	if tfr.HasEnd() {
		// ... sel.AddFuture(timer, ...)
	}
```

A TFR with no end time adds no timer at all, so WAIT 2 is left with **one
branch**. The signal becomes the only way out, and the workflow waits for as
long as the fire burns.

In every case **exactly one branch wins.** `Select` runs one callback and
returns; the other does not run. `reachedStart` and `removedWhileWaiting` can
never both be true, and neither can `timerFired` and `gotRemoved`.

> If both happened to be ready at the same instant, Temporal picks
> **deterministically**, by the order you registered the branches. Go's built-in
> `select` picks *randomly* among ready cases — fine normally, fatal here, since
> two replays could take different paths and the workflow would fail with a
> non-determinism error. That is one of the reasons `workflow.Selector` exists
> instead of letting you use `select`.

### The difference between the two waits

| | WAIT 1 | WAIT 2 |
|---|---|---|
| Entered by | only a TFR that has not started | every TFR |
| Timer | always armed, until `tfr.Start` | **only if** `tfr.HasEnd()` |
| Timer wins → | post ACTIVE, continue to WAIT 2 | post ENDED, finish |
| Signal wins → | post CANCELLED, `return nil` | post CANCELLED, finish |
| Can block forever? | no — the start time always arrives | **yes**, when `End == nil` |

That last row is the one that matters. WAIT 2 with no timer has exactly one way
out: the signal. A wildfire sits there for as long as the fire burns, which is
the case Temporal exists for — and the reason a test for it has to send a signal
or it will never finish.

And the shape being near-identical in both places is what Part 6 collapses into
a single `wait()` helper.

### Where the removal signal comes from

Both waits above can be ended by a signal, and this is where it originates:

```
  the fire is out. the FAA withdraws the NOTAM.
      │
      ▼
  tfr.faa.gov list no longer contains 6/5678
      │
      ▼
  ⬜ a later poll notices the gap                          Part 8
      │   "tfr-6_5678 is running, but its NOTAM is gone"
      ▼
  signal "tfr-removed" ──► Temporal server
      │
      │  writes WorkflowExecutionSignaled into that workflow's history
      │  and puts the payload in its mailbox
      ▼
  ┌────────────────────────────────────────┐
  │  workflow tfr-6_5678                   │
  │  mailbox "tfr-removed": [ {reason} ]   │ ◄── INCOMING instruction
  │  whichever WAIT is live picks it up    │
  └────────────────────────────────────────┘
      │  ExecuteActivity("PostMessage", {text: "❌ TFR cancelled"})
      ▼
  Telegram channel                            ──► OUTGOING notification
```

A signal is a fact about the world **arriving**. A Telegram message is a
notification **leaving**. The workflow sits between them, and its entire job is
turning the first into the second.

Note what the FAA never does: tell you a TFR was cancelled. It simply stops
listing it. "Absent from the list" is the only cancellation signal that exists,
which is why Part 8 has to compare each poll against the set of running
workflows rather than waiting to be told.

**The callbacks set flags rather than doing the work.** You *can* post from
inside a callback, but keeping them tiny and switching afterwards is far easier
to follow — and it is what makes Part 6's bug visible instead of buried.

**A cancelled timer resolves its future too.** Without the `f.Get(...) == nil`
check, cancelling the timer would look identical to the deadline arriving, and
you would post "TFR ended" on every signal.

**`if tfr.HasEnd()`** is the branch that matters most. `tfr.End` is a
`*time.Time`, so dereferencing it when it is nil panics. A wildfire has no end
time, arms no timer, and waits on the signal alone — possibly for weeks. That is
the case Temporal exists for.

### Check your work

The code above is the whole of Part 5, so rather than an exercise, here is what
your workflow should now do. Four paths, and a test for each.

| Scenario | Expected messages | Suggested test name |
|---|---|---|
| TFR runs its full course | New → ACTIVE → ENDED | ✅ `TestLifecycleFullHappyPath` |
| removed **before** its start | New → CANCELLED, and **never** ACTIVE | ✅ `TestLifecycleRemovedBeforeStart` |
| removed **after** it started | New → ACTIVE → CANCELLED | ⬜ `TestLifecycleRemovedAfterStart` |
| no end time at all (`End == nil`) | New, then silence until removed → CANCELLED | ✅ `TestLifecyclePermanentTFRWaitsForRemoval` |

Each row exercises a different branch of the two waits, and it is worth being
deliberate about which:

| Test | WAIT 1 | WAIT 2 |
|---|---|---|
| `FullHappyPath` | timer wins | **timer** wins |
| `RemovedBeforeStart` | **signal** wins → returns early | never reached |
| `RemovedAfterStart` | timer wins | **signal** wins, with a timer armed |
| `PermanentTFRWaitsForRemoval` | skipped (already in effect) | **signal** wins, no timer armed |

`RemovedAfterStart` is the one people skip, and it is the only case where
`cancelTimer()` has real work to do. Everywhere else the timer either already
fired or was never armed. Here it is live, counting down to a genuine expiry, and
the signal beats it — so the timer must be abandoned rather than firing later and
posting "✅ TFR ended" after you have already said "❌ cancelled".

It is also the realistic case: a wildfire with a published end date that the FAA
withdraws early because the fire was contained.

The two that are easy to get wrong:

**Removed before the start must not post ACTIVE.** This is why the start wait is
a selector rather than a `workflow.Sleep`. `Sleep` cannot be interrupted, so a
signal arriving during it is ignored until the sleep finishes — by which time you
have already announced a cancelled TFR as active. If your test for this passes
but the log shows `TFR became active` before `TFR cancelled`, that is the bug.

**No end time must arm no timer.** `tfr.End` is a `*time.Time`, so `*tfr.End`
panics when it is nil. Guard with `tfr.HasEnd()` and let the signal be the only
way out. Your wildfire fixture takes this path, and it is the case Temporal
exists for — the workflow can sit there for weeks.

Write the tests with `testsuite` and a simulated clock. The two mechanics you
need:

```go
// Move the clock to five days before the TFR starts.
env.SetStartTime(tfr.Start.Add(-5 * 24 * time.Hour))

// Fire a signal at a chosen point in simulated time.
env.RegisterDelayedCallback(func() {
	env.SignalWorkflow(SignalRemoved, RemovedSignal{Reason: "gone from the list"})
}, 2*24*time.Hour)
```

`RegisterDelayedCallback` also works for mid-flight assertions — put one a minute
before the start time and check only the announcement exists, which is what
proves the workflow genuinely waited rather than racing through.

> **One trap when testing the no-end-time case.** You cannot simply assert "it is
> still running". The test environment skips time aggressively, burns through its
> default workflow budget, and fails with
> `deadline exceeded (type: ScheduleToClose)`. There is no end state to assert
> against.
>
> Prove **liveness** instead: skip three weeks, send the removal signal, and
> check it responds. A workflow that had wrongly completed could not. Add an
> assertion partway through to confirm it stayed quiet in between.

---

## Part 6 — The bug that ate my "ended" message

### Why Part 5 is not enough

A TFR can be **amended**. The FAA reissues the NOTAM with a bigger radius, a
later end time, or an end time where there was none.

Trace that through your Part 5 code. A wildfire starts with `End == nil`, so
WAIT 2 arms no timer and blocks in `sel.Select(ctx)` with one branch: the removal
signal. Then the FAA adds an end time — "fire contained, expires Oct 10".

**Nothing happens.** There is no sync signal, so the amendment never reaches the
workflow. It is still inside that same `Select`, still watching only `removedCh`,
still holding a `tfr` whose `End` is nil. Eventually the TFR expires, drops off
the list, the poller signals removed, and you post:

```
❌ TFR cancelled — Removed from the FAA list before its scheduled end.
```

Wrong. It ended normally. Subscribers are told something untrue.

The reverse case is worse. A TFR *with* an end time, later amended to "until
further notice": the timer is already armed at the old expiry. It fires, you post
"✅ TFR ended", and the workflow completes — while the restriction is still in
force. That is a safety-relevant wrong answer.

### Why a new signal alone will not fix it

Say you add a `tfr-sync` signal carrying the amended TFR. It arrives, and now you
know the new end time. But:

**A selector cannot change its mind.** Once built, its branches are fixed. You
cannot add a timer to a `Select` you are already blocked inside.

The only way to react is to **leave the wait and build a new one**, which means
the wait has to live in a loop:

```go
	for {
		// Recomputed from the CURRENT snapshot on every pass.
		var deadline time.Time
		if tfr.HasEnd() {
			deadline = *tfr.End
		}

		result, err := s.wait(deadline)    // a FRESH selector each time round
		if err != nil {
			return err
		}

		switch result {
		case waitDone:
			return nil
		case waitContinue:
			continue        // ← an amendment arrived; loop and re-arm
		}

		// waitTimer: the deadline genuinely arrived
		post(StepEnded)
		return nil
	}
```

The loop is the whole point. `waitContinue` means "I handled something, but we
are not finished — go round again with what I just learned." On an amendment you
update `tfr`, loop, and the next pass arms a timer that did not exist before.

So Part 6 is not mainly about removing the duplication between your two waits.
**It is about making a wait re-armable.** And the three-valued `waitResult` below
is what lets the caller tell "go round again" apart from "the deadline arrived" —
precisely the distinction the obvious version gets wrong.

### The bug

Add a third branch, then: a `tfr-sync` signal carrying an updated TFR.

Here is the shape I wrote first, written out in full so the bug is visible:

```go
// THE BUGGY VERSION. Do not copy this.
//
// Returns done=true when the workflow has finished its business and the caller
// should return.
func (s *lifecycleState) waitUntil(deadline time.Time) (done bool, err error) {
	// ... build a selector over the timer, removedCh and syncCh ...
	sel.Select(ctx)

	if gotRemoved {
		// post "TFR cancelled"
		return true, nil     // finished
	}

	if gotSync {
		// post "TFR updated"
		return false, nil    // not finished, keep waiting
	}

	// The timer fired.
	return false, nil        // not finished... but for a DIFFERENT reason
}
```

And the caller:

```go
	done, err := s.waitUntil(endTime)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	// Reached whenever waitUntil returned done == false.
	post(StepEnded)
```

Trace a routine sync signal through it. Every poll signals every matched TFR, so
this happens within five minutes of the workflow starting:

1. `gotSync` is true, so `waitUntil` posts "TFR updated" and returns `false, nil`
2. the caller sees `done == false`, falls out of the `if`
3. the caller posts **"TFR ended"**

Every TFR gets announced and then declared over, five minutes later, forever.

The cause is a **two-valued return describing a three-valued outcome**. Both
"keep waiting" and "the deadline arrived" are `false`, so the caller cannot tell
them apart.

The fix is to name the third state:

```go
// waitResult is the outcome of one wait, which decides what the caller does next.
type waitResult int

const (
	// waitTimer: the deadline arrived (or had already passed).
	waitTimer waitResult = iota
	// waitContinue: a signal was handled and the caller should wait again.
	waitContinue
	// waitDone: the workflow has said its last word and should return.
	waitDone
)
```

The constants are named after **what the caller does**, not which branch fired.
`waitSyncArrived` would be the worse name, because it pushes the decision back
onto the caller — it would have to know that a sync means "keep going". Naming
them after the outcome means the caller just obeys. It also means Part 9's
"no longer in the region" needs no new constant; it is simply another route to
`waitDone`.

> `waitTimer` being `0` is a hazard worth revisiting — see `TODO.md`.

The corrected function, in full:

```go
// wait blocks until one of three things happens: the deadline arrives, the TFR
// is removed from the FAA list, or an amendment comes in.
//
// A zero deadline arms no timer at all, so the wait becomes signal-only and can
// last indefinitely. That is the permanent-TFR case.
//
// It handles the removal and amendment cases itself, because it is the thing
// holding the payload. The caller handles the timer case.
func (s *lifecycleState) wait(deadline time.Time) (waitResult, error) {
	// A cancellable context just for the timer, so it can be released rather
	// than left armed. Fresh on every call.
	timerCtx, cancelTimer := workflow.WithCancel(s.ctx)
	defer cancelTimer()

	sel := workflow.NewSelector(s.ctx)

	// Fresh on every call. This is what stops one pass leaking into the next.
	var timerFired bool
	var gotRemoved bool
	var gotSync bool
	var removed RemovalInfo
	var incoming activities.TFRSnapshot

	// --- branch 1: the deadline, if there is one -------------------------
	if !deadline.IsZero() {
		untilDeadline := deadline.Sub(workflow.Now(s.ctx))

		s.log.Info("waiting for the TFR to end",
			"notam_id", s.notamID, "duration", untilDeadline)

		timer := workflow.NewTimer(timerCtx, untilDeadline)

		sel.AddFuture(timer, func(f workflow.Future) {
			// A cancelled timer resolves too, with an error. Only nil means
			// the deadline genuinely arrived.
			if f.Get(timerCtx, nil) == nil {
				timerFired = true
			}
		})
	} else {
		s.log.Info("TFR has no end time; waiting for a signal only",
			"notam_id", s.notamID)
	}

	// --- branch 2: removed from the FAA list ------------------------------
	sel.AddReceive(s.removedCh, func(c workflow.ReceiveChannel, _ bool) {
		c.Receive(s.ctx, &removed)
		gotRemoved = true
	})

	// --- branch 3: an amendment, or just the poller saying hello ----------
	sel.AddReceive(s.syncCh, func(c workflow.ReceiveChannel, _ bool) {
		c.Receive(s.ctx, &incoming)
		gotSync = true
	})

	// Blocks until exactly one branch fires. Could be weeks.
	sel.Select(s.ctx)
	cancelTimer()

	switch {
	case gotRemoved:
		cancelInput := activities.PostMessageInput{
			Text:    telegram.FormatCancelled(s.snapshot.TFR),
			ReplyTo: s.rootMsgID,
		}
		cancelFuture := workflow.ExecuteActivity(s.actx, "PostMessage", cancelInput)

		var cancelOut activities.PostMessageOutput

		if err := cancelFuture.Get(s.ctx, &cancelOut); err != nil {
			return waitDone, err
		}

		s.log.Info("TFR removed from the FAA list",
			"notam_id", s.notamID,
			"reason", removed.Reason,
			"message_id", cancelOut.MessageID)

		return waitDone, nil

	case gotSync:
		// Every poll signals every matching TFR, so most arrivals say nothing
		// new. The fingerprint makes that a string compare instead of walking
		// nested geometry.
		if incoming.TFR == nil ||
			incoming.FingerPrint == "" ||
			incoming.FingerPrint == s.snapshot.FingerPrint {
			s.log.Debug("sync carried no change", "notam_id", s.notamID)
			return waitContinue, nil
		}

		// A real amendment. Work out what changed BEFORE replacing the
		// snapshot, because Changes compares against the previous one.
		changes := incoming.TFR.Changes(s.snapshot.TFR)

		s.snapshot = incoming

		updatedInput := activities.PostMessageInput{
			Text:    telegram.FormatUpdated(s.snapshot.TFR, changes),
			ReplyTo: s.rootMsgID,
		}
		updatedFuture := workflow.ExecuteActivity(s.actx, "PostMessage", updatedInput)

		var updatedOut activities.PostMessageOutput

		if err := updatedFuture.Get(s.ctx, &updatedOut); err != nil {
			return waitContinue, err
		}

		s.log.Info("TFR amended",
			"notam_id", s.notamID,
			"changes", changes,
			"message_id", updatedOut.MessageID)

		return waitContinue, nil

	case timerFired:
		return waitTimer, nil

	default:
		// Select returned without a branch claiming it, which normally means
		// the workflow itself was cancelled. Wait again rather than falsely
		// reporting an end.
		s.log.Warn("selector resolved with no branch", "notam_id", s.notamID)
		return waitContinue, nil
	}
}
```

Three things to look at closely.

**`if !deadline.IsZero()`** replaces the old `if tfr.HasEnd()`. The decision moved
out to the caller, which recomputes the deadline from the current snapshot on
every pass. `wait` just honours whatever it is handed.

**The fingerprint guard is the most important four lines here.** Without it,
every poll posts "TFR updated" — one message every five minutes, forever. The
three conditions all mean "nothing to say": no TFR, no fingerprint, or a
fingerprint identical to the one being held.

**`changes` is computed before `s.snapshot = incoming`.** `Changes(prev)` diffs
against the previous TFR. Swap those two lines and it diffs the new TFR against
itself, reporting that nothing changed.

### How the loop sees an amendment

This is the part that looks like it cannot possibly work. The loop reads
`s.snapshot`; `wait` writes `s.snapshot`; they are different functions. Why does
the loop see the write?

Two stars are the whole answer:

```go
s := &lifecycleState{...}            // ← & makes s a POINTER

func (s *lifecycleState) wait(...)   // ← * makes this a POINTER receiver

	s.snapshot = incoming            // inside wait
```

There is **one** `lifecycleState` struct in memory. The `s` in
`TFRLifecycleWorkflow` and the `s` in `wait` are two names for that same struct,
not two copies:

```
        ┌─────────────────────────────┐
  s ───►│  lifecycleState             │◄─── s  (inside wait)
        │    snapshot: {TFR, finger}  │
        └─────────────────────────────┘
             one struct, two names
```

So `wait` writing `s.snapshot = incoming` writes to *the* struct, and the loop
reading `s.snapshot.TFR` on its next pass reads the same struct and sees the new
value.

**Drop either star and it silently breaks:**

```go
func (s lifecycleState) wait(...)    // VALUE receiver — gets a COPY
```

Now `s.snapshot = incoming` writes to a copy that is discarded when `wait`
returns. The loop never sees the amendment. It compiles, the tests for the other
paths still pass, and the bug is invisible until you test an amendment
specifically.

Same if you write `s := lifecycleState{...}` without the `&`.

This is the pointer-receiver rule from Part 0.5 doing real work. `Activities`
uses a pointer receiver so methods can **read** shared dependencies;
`lifecycleState` uses one so a method can **write** state the caller then sees.

It is also why re-reading inside the loop is safe:

```go
	for {
		tfr := s.snapshot.TFR    // re-read each pass; wait() may have replaced it
		...
	}
```

That alias is fine because it is recreated every iteration. The same line
*above* the loop would be read once and never updated — which is the staleness
this whole part exists to remove.

And the corrected caller, where "keep waiting" and "the deadline arrived" are now
impossible to confuse:

```go
	for {
		// A zero deadline arms no timer at all: the permanent-TFR case, where
		// the workflow waits for a removal signal and nothing else.
		var deadline time.Time
		if tfr.HasEnd() {
			deadline = *tfr.End
		}

		result, err := s.wait(deadline)
		if err != nil {
			return err
		}

		switch result {
		case waitDone:
			return nil
		case waitContinue:
			continue
		}

		// Only waitTimer reaches here.
		post(StepEnded)
		return nil
	}
```

Now the caller cannot conflate "keep waiting" with "the deadline passed":

```go
switch res {
case waitDone:     return nil
case waitContinue: continue
}
// only waitTimer reaches here
post(StepEnded)
```

**The lesson generalises.** Workflows are loops over a selector, and a selector
has one branch per thing that can happen. If your return type has fewer states
than your selector has branches, you have collapsed two outcomes into one. Count
them.

### What this part actually changed

The code above is the whole of Part 6, so here is the shape of the move rather
than an exercise.

The restructure is **separating deciding from ending**.

Part 5's selector lived inline in `TFRLifecycleWorkflow`, and its `switch` both
chose the closing message and finished the workflow:

```go
	sel.Select(ctx)

	switch {
	case gotRemoved:
		closingText = telegram.FormatCancelled(tfr)   // decides AND ends
	case timerFired:
		closingText = telegram.FormatEnded(tfr)
	}
	// post closingText, return. the function is over.
```

There was no way to say "keep going" — every path ended the workflow.

Part 6 moves that block into `wait()`, which **reports a verdict** instead:

```go
	switch {
	case gotRemoved:
		// post cancelled
		return waitDone, nil        // reports: you should return
	case gotSync:
		// post updated
		return waitContinue, nil    // reports: go round again
	case timerFired:
		return waitTimer, nil       // reports: post ENDED
	}
```

The wait decides; the caller owns the loop. That split is what makes a third
outcome expressible at all.

### Check your work

Three behaviours, and a test for each.

| Scenario | Expected |
|---|---|
| sync with an **identical** fingerprint | no message at all |
| sync with a **changed** fingerprint | "✏️ TFR updated", then carry on waiting |
| sync that **adds** an end time to a permanent TFR | "updated", then later "ended" — not "cancelled" |

The first matters more than it sounds. Once Part 8's poller exists, **every poll
signals every matching TFR**, so most syncs carry data identical to what the
workflow already holds. Without the fingerprint guard that is a "TFR updated"
message every five minutes, forever.

The third is the payoff — the exact bug this part was built to fix.

Two mechanics on top of what Part 5's tests already use. A sync carries a whole
snapshot rather than a small struct:

```go
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(SignalSync, activities.TFRSnapshot{
			TFR:         amended,
			FingerPrint: amended.Fingerprint(),
		})
	}, someOffset)
```

And to build `amended`, load the fixture a second time and mutate it:

```go
	amended := loadTFR(t, "detail_6_5678_wildfire.xml", entry)
	newEnd := amended.Start.Add(14 * 24 * time.Hour)
	amended.End = &newEnd        // the wildfire now has an end time
```

`amended.Fingerprint()` then returns a different hash, because `End` moved from
nil to a real time. That difference is what gets it past the guard.

> For the "identical fingerprint" test, signal the **original** snapshot — the
> same one the workflow started with. Its fingerprint matches, the guard catches
> it, and the assertion is that the message count did not change.

---

## Part 7 — Idempotency

### The window

Activities are **at-least-once**. Not "usually once" — at-least-once is a
guarantee with a hole in it, and the hole is unavoidable.

Here is the full round trip of one `PostMessage`:

1. The workflow asks the server to schedule a `PostMessage` activity task.
2. A worker picks it up and runs your `PostMessage` function.
3. Inside it, `a.Telegram.Send(...)` POSTs to Telegram. Telegram accepts it and
   returns message id `1003`. **The message is now visible in the channel.**
4. `PostMessage` returns `&PostMessageOutput{MessageID: 1003}`.
5. The worker sends `RespondActivityTaskCompleted` back to the server.
6. The server writes `ActivityTaskCompleted` into history.
7. The workflow's `Get` unblocks with `1003`.

Now kill the worker between **3** and **5**. Or just lose that one response.

Telegram has the message. The server does not know. From the server's point of
view the activity was handed out and never came back — so after
`StartToCloseTimeout` it **schedules the task again**, a worker runs
`PostMessage` again, and your channel reads:

```
✅ TFR ended — Fort Collins, CO        ← reply to 1001
✅ TFR ended — Fort Collins, CO        ← reply to 1001, again
```

The lost response can be on either leg:

```
PostMessage ──HTTP──> Telegram                    leg 1
     worker  <─ok, id=1003──                       leg 1 response
     worker ──RespondCompleted──> Temporal server  leg 2
```

Lose leg 1's response and the activity returns an error, though Telegram already
has the message. Lose leg 2 and the activity *succeeded from its own point of
view* and is retried anyway. No error handling inside `PostMessage` can see the
second case.

> **An error from a network call means "I don't know", not "it didn't happen".**
> Everything in this part follows from taking that seriously.

**This is not a replay problem.** On replay, activities are not re-executed —
their results are read from history. Replay is duplicate-free by construction.
The duplicate here comes from the gap between a side effect landing in the world
and its result landing in history.

### Two defences, two different windows

They are not two layers over the same hole.

| | Defence A | Defence B |
|---|---|---|
| Lives in | `telegram.Client` (the activity) | `lifecycleState` (the workflow) |
| Shape | in-memory `map[key]messageID` | `postedSteps map[string]int64` |
| Stops | Temporal retrying *one* `ExecuteActivity` call | *your workflow code* asking for the same step twice |
| Survives a worker restart? | no — plain memory | yes — rebuilt from history on replay |
| Strength | best-effort | durable |

**Why B cannot do A's job.** When Temporal retries an activity, the workflow
never finds out. Attempts 1, 2 and 3 all sit underneath a single
`ExecuteActivity` line. `Get` unblocks once, with the final attempt's result,
and history holds exactly one `ActivityTaskScheduled` and one
`ActivityTaskCompleted`. A durable map in workflow state gets one chance to
record one result for what was, as far as it can tell, one call. The retry
happened below its floor.

**Why A cannot do B's job.** The client's map is ordinary Go memory in the worker
process. Restart and it is empty. It also knows nothing about lifecycle stages —
only keys and ids.

**So what is B for?** A different bug class: your own logic reaching the same
post site twice.

- Part 6's `for` loop, with one wrong `continue`, posting ENDED again
- Part 11's `ContinueAsNew` starting a fresh run that re-announces a TFR
- a redeploy of changed workflow code while hundreds of workflows are mid-flight

None of those are retries.

### Step: the vocabulary both defences need

`telegram.Step` already exists, from when the formatters were built:

```go
type Step string

const (
    StepNew       Step = "new"
    StepActive    Step = "active"
    StepUpdated   Step = "updated"
    StepEnded     Step = "ended"
    StepCancelled Step = "cancelled"
    StepOutOfArea Step = "out_of_area"
)
```

`type Step string` declares a **named type** over `string`. It gets all of
`string`'s operations but is distinct to the type checker, so a `string`
variable cannot be passed where a `Step` is wanted. (Be honest about the limit:
Go converts untyped constants implicitly, so `s.post("endeed", …)` still
compiles. The real protection is that you write `telegram.StepEnded`, and a
misspelled identifier is always a compile error.)

The values are `"out_of_area"`, not `"🚫 Out of area"`, because they become a map
key, part of an idempotency key, and a field in structured logs. Display text is
`FormatOutOfArea`'s job. Keeping identity and presentation apart means you can
redesign every message without touching any dedupe logic.

Six steps, six formatters, and note that **`StepCancelled` has two call sites** —
one in the start wait, one in `wait()`. Key on the step rather than the call site
and those become the same event, which is right: a TFR is cancelled once,
whether that happened before or after it went active.

### One post method

Six post sites, all the same nine lines, with two things varying:

```go
endedInput := activities.PostMessageInput{
    Text:    telegram.FormatEnded(tfr),      // varies
    ReplyTo: s.rootMessageID,                // 0 at announce, root elsewhere
}
endedFuture := workflow.ExecuteActivity(s.actx, "PostMessage", endedInput)
var endedOut activities.PostMessageOutput
err = endedFuture.Get(ctx, &endedOut)
if err != nil {
    return err
}
```

Collapse them, so that there is one place to add memory:

```go
// post sends one lifecycle message and returns its Telegram message id.
//
// Every follow-up threads under the announcement, and rootMessageID is zero
// until the announcement itself completes — so passing it unconditionally
// gives an unthreaded post for the announcement and a threaded one for
// everything after, with no decision at the call site.
func (s *lifecycleState) post(step telegram.Step, text string) (int64, error) {
    in := activities.PostMessageInput{
        Text:    text,
        ReplyTo: s.rootMessageID,
    }

    future := workflow.ExecuteActivity(s.actx, "PostMessage", in)

    var out activities.PostMessageOutput
    if err := future.Get(s.ctx, &out); err != nil {
        return 0, fmt.Errorf("post %s: %w", step, err)
    }

    return out.MessageID, nil
}
```

Three decisions worth naming:

**`replyTo` is not a parameter.** It reads `s.rootMessageID`, which is `0` until
the announcement assigns it — and `ReplyTo: 0` is how `PostMessageInput`
expresses "not a reply". The zero value happens to mean the right thing, so the
announcement needs no special case. A parameter that five of six sites fill with
the same expression is five chances to fill it wrong.

**It returns `(int64, error)`.** The caller wants one number, not a struct to
reach into.

**The error carries the step.** `%w` keeps the original reachable by
`errors.Is`, while the message gains the one fact the raw error lacks:
`post ended: …` tells you where in the lifecycle you were.

Do this as its own commit, with no behaviour change. All of Part 5 and 6's tests
should pass untouched — that is how you know the refactor was neutral.

### Defence B: a durable map

A field:

```go
    // postedSteps maps a post key to the Telegram message id that key produced.
    //
    // This is the durable half. It is ordinary Go memory, but every entry was
    // written from an activity result recorded in workflow history — so a
    // replay walks the same path and rebuilds the identical map.
    postedSteps map[string]int64
```

Its initialisation, in the constructor:

```go
    postedSteps: make(map[string]int64),
```

And a lookup plus a record in `post`:

```go
    key := s.postKey(step)

    if id, ok := s.postedSteps[key]; ok {
        s.log.Debug("step already posted; skipping",
            "notam_id", s.notamID, "key", key, "message_id", id)
        return id, nil
    }

    // ... ExecuteActivity, Get ...

    // Record only after the activity has definitely succeeded. Recording
    // before would suppress a retry of a post that never landed.
    s.postedSteps[key] = out.MessageID
```

Note the two-value lookup. The one-value form returns `0` for a missing key, and
`0` also looks like a message id, so you could not tell "never posted" from
"posted as message 0".

> **`make` is not optional, and forgetting it fails nastily.** Go's nil map is
> asymmetric:
>
> ```go
> var m map[string]int64
> id, ok := m["ended"]      // fine — returns 0, false
> m["ended"] = 1003         // panic: assignment to entry in nil map
> ```
>
> A read is handed the value of `m`, checks for nil, and truthfully answers
> "not found". A write is handed the same nil pointer and would have to allocate
> a table and store its address back into your variable — but it has the
> pointer, not the variable's address, so it cannot. It panics rather than
> silently losing data.
>
> Without `make`, every lookup would report a miss and the first *write* would
> blow up — after Telegram already had the message. In a workflow that panic is
> a task failure, which Temporal retries, so you would announce again and again.
>
> Compare a nil slice, where `s = append(s, x)` works: `append` can allocate
> because **you** assign the result. `m[k] = v` is a statement with no result,
> so there is nothing to assign.

**Why replay rebuilds it correctly.** This is the part worth being precise
about, because "a map in memory" sounds like exactly what cannot survive a
restart.

A worker that has never seen this workflow runs `TFRLifecycleWorkflow` from the
first line. `postedSteps` starts empty. Then execution walks forward:

```
replay reaches  s.post(StepNew, ...)
  → postedSteps["new"] empty, so it calls ExecuteActivity
  → ExecuteActivity does NOT run the activity; it finds
    ActivityTaskCompleted in history and returns {MessageID: 1001}
  → postedSteps["new"] = 1001
replay reaches  s.post(StepActive, ...)
  → same, from history → postedSteps["active"] = 1002
replay catches up to the present
  → the map now holds everything that was ever posted
```

The map is reconstructed because **every input that built it is in history**.
No Telegram call is repeated; the ids come from recorded results. Which is why
determinism matters here: a key built from `time.Now()` or a random number would
differ on replay, find no entries, and re-post everything.

### Defence A: the idempotency key

`telegram.Client` already has the receiving end — it checks
`alreadySent(req.IdempotencyKey)` before sending and records the id after. It
has been receiving `""` all along, and an empty key is defined as "do not
dedupe", so nothing was quietly collapsing.

Four small edits to plumb it.

**1. The activity input gains a field.**

```go
type PostMessageInput struct {
    Text    string `json:"text"`
    ReplyTo int64  `json:"reply_to"`

    // IdempotencyKey identifies this message globally. It must be stable
    // across retries of the same logical message and distinct for every
    // different message, including other TFRs' — the client is shared.
    IdempotencyKey string `json:"idempotency_key"`
}
```

The `json:` tag matters because this struct crosses a **version boundary**: a
payload written into history by one build may be deserialised by a worker
running a newer one. The tag pins the wire name independently of the Go name, so
a later field rename cannot silently start producing zero values. (And the field
must stay exported — lowercase means unexported, and `encoding/json` cannot see
unexported fields at all, so it would serialise to `{}` with no error.)

**2. The activity passes it through** to `telegram.SendRequest`.

**3. The workflow learns its own id.**

```go
    workflowID: workflow.GetInfo(ctx).WorkflowExecution.ID,
```

`GetInfo` is replay-safe: everything it returns was recorded in
`WorkflowExecutionStarted`, so it answers identically on every replay. Compare
what is not safe, and why:

| in workflow code | safe? | because |
|---|---|---|
| `workflow.GetInfo(ctx)` | yes | read from history |
| `workflow.Now(ctx)` | yes | the recorded time of the current task |
| `time.Now()` | **no** | the real clock |
| `os.Getenv(...)` | **no** | the worker's environment, which you can redeploy |
| `rand.Int()` | **no** | different every time |

**4. `post` sets the key.**

```go
    in := activities.PostMessageInput{
        Text:    text,
        ReplyTo: s.rootMessageID,

        // Scoped by workflow id, because the client's dedupe map is shared by
        // every lifecycle workflow in this worker.
        IdempotencyKey: s.workflowID + ":" + key,
    }
```

**Why the workflow id has to be in there.** `telegram.NewClient` is called
**once**, at worker startup. One `*Client`, one `sent` map, shared by every
lifecycle workflow in the process:

```
   workflow for 6/5408  ─┐
   workflow for 6/9999  ─┼─> acts.PostMessage ──> one telegram.Client
   workflow for 6/1234  ─┘                          └─ one sent map
```

With a bare `"ended"`:

```
6/5408 ends → sent["ended"] absent → POST → 1003, recorded
6/9999 ends → sent["ended"] = 1003 → returns 1003, POSTS NOTHING
```

The second TFR's ending never goes out. `post` returned an id and no error, the
workflow completed happily, and the log says `skipping duplicate send` — which
reads like correct behaviour. You would get the first fire's "TFR ended" message
and never another one for the life of the process.

**Why the workflow id and not the run id.** Temporal gives you both:

| | chosen by | changes when |
|---|---|---|
| workflow id | you — Part 8 derives it from the NOTAM id | never, for a given TFR |
| run id | Temporal | every new run: `ContinueAsNew`, a retry, a reset |

With one run per TFR, a run id works — it is unique and stable across replays of
that run. It stops working the moment there is more than one run, which Part 11's
`ContinueAsNew` guarantees. Then Defence A's keys go stale at every continuation
boundary, exactly when Defence B is getting complicated, and the two layers fail
together instead of independently.

Semantically: an idempotency key should name **the thing**, not **the attempt at
tracking the thing**. "Have we told the channel this TFR ended?" is a question
about the TFR.

### Naming a repeatable step

Five of the six steps happen at most once per TFR. `StepUpdated` does not — the
FAA may amend a TFR any number of times, and every amendment is a real event
subscribers need.

Key it on `"updated"` alone and the second amendment is **silently swallowed by
both defences**: `postedSteps["updated"]` already holds an id, so `post` returns
early and never calls the activity. You see the first amendment and nothing
after, and the log says "skipping duplicate send".

So a repeatable step needs a **discriminator**. The tempting choice is the
fingerprint — it is already in the snapshot, already how you detect change, and
deterministic. It is also wrong:

```
t=5d   end → Oct 24    fingerprint B   → postedSteps["updated:B"] = 1002
t=7d   end → Oct 20    fingerprint A   → postedSteps["updated:A"] = 1003
t=9d   end → Oct 24    fingerprint B   → key found → posts nothing
```

A fingerprint is a **content hash**, so it repeats whenever content repeats —
and amendments that revert and re-apply are completely ordinary. A fire's
containment estimate moves back and forth; an event's end time slips and is
restored. Subscribers last heard "ends Oct 20" while the TFR now ends Oct 24,
which for a wildfire is the dangerous direction to be wrong in.

What identifies an amendment is **its position in the sequence**:

```go
    // amendments counts the sync signals that carried a genuine change.
    amendments int
```

```go
func (s *lifecycleState) postKey(step telegram.Step) string {
    if step == telegram.StepUpdated {
        return fmt.Sprintf("%s:%d", step, s.amendments)
    }
    return string(step)
}
```

incremented in `wait`'s sync branch, after the guard, before the post:

```go
    changes := incoming.TFR.Changes(s.snapshot.TFR)

    s.snapshot = incoming
    s.amendments++
```

A counter and a content hash are equally deterministic — replay re-receives the
same signals in the same order, so the counter lands on the same value. The
counter just never collides.

The fingerprint keeps its real job: the guard at the top of the sync branch,
asking "is this actually different from what I hold?" Detecting a change and
naming the announcement of a change are different jobs.

> Three bugs found while building this, all the same shape — a key not specific
> enough, failing silently as a message that never appeared:
>
> | key too coarse | what gets swallowed |
> |---|---|
> | `"updated"` | every amendment after the first |
> | `"ended"`, unscoped | every TFR's ending after the first |
> | `"updated:<fingerprint>"` | an amendment that reverts to an earlier state |
>
> The rule: **a key must be exactly as specific as the thing it names.** Coarser
> loses real events. Finer — a timestamp, a random id, anything from outside
> workflow state — loses the deduplication you wanted.

### Threading

The announcement's id is the thread root, and it lives in workflow state, so it
survives worker restarts:

```go
newID, err := s.post(telegram.StepNew, telegram.FormatNew(s.snapshot.TFR, now))
if err != nil {
    return err
}
s.rootMessageID = newID
```

`post` reads that field but never writes it; the announce site assigns it.
Because `telegram.Client` falls back to an unthreaded post when the root has
been deleted, a deleted root costs you the thread, not the notification.

### The gap neither defence closes

Worker dies *after* Telegram's acceptance but *before*
`RespondActivityTaskCompleted` lands:

- Defence A's map died with the process.
- Defence B never learned the attempt happened.

You get a duplicate. Closing it needs a store outside both — Redis, Postgres,
something that survives the worker and is visible to the next one. For a
notification feed, two "TFR ended" messages is a cosmetic annoyance, and the
position here is to **know the hole is there rather than believe it is plugged.**

### Check your work

Pieces 3 and 4 are exercised by every existing test, indirectly. The two new
behaviours are not tested by anything you already have — nothing yet reaches the
same step twice or looks at a key.

| Scenario | Expected |
|---|---|
| three amendments, the **first and third identical** | three "TFR updated" messages |
| any post | `IdempotencyKey` is `<workflowID>:<step>`, non-empty |

The first is the one that matters, because it fails if the discriminator is
wrong. `recorder` already keeps the whole `PostMessageInput`, so the keys are
visible with `-v`:

```go
for i, p := range rec.posted {
    t.Logf("message %d (reply_to %d, key %q):\n%s",
        i+1, p.ReplyTo, p.IdempotencyKey, p.Text)
}
```

Two things to build the reverted case:

```go
// A FRESH copy per amendment. Handing the workflow the same pointer it already
// holds would make Changes() diff a TFR against itself.
withRadius := func(nm float64) *faa.TFR {
    amended := loadTFR(t, "detail_6_5678_wildfire.xml", entry)
    amended.Areas[0].Shapes[0].RadiusNM = nm
    return amended
}

grown, shrunk, grownAgain := withRadius(12), withRadius(5), withRadius(12)
```

And **assert the premise**, before the workflow runs:

```go
if grown.Fingerprint() != grownAgain.Fingerprint() {
    t.Fatal("amendments 1 and 3 must have identical fingerprints for this " +
        "test to exercise the collision")
}
```

Without that, a future change to `Fingerprint()` could make two identical TFRs
hash differently — and then this test would **pass while proving nothing**. The
scenario would no longer reach the bug, the suite would stay green, and the next
person to touch `postKey` would trust coverage that had quietly evaporated. A
test that cannot fail is worse than no test, because it looks like one.

> Finally, break it on purpose. Put the fingerprint back in `postKey`, re-run,
> and watch the new test fail with two updates instead of three. A guard you
> have never seen fail is a guard you do not know works.

---

## Part 8 — The poller, and dedupe without a race

Now the other workflow. Every five minutes: fetch, filter, and make sure each
match has a lifecycle workflow.

The obvious implementation has a race:

```go
// DON'T
if !workflowIsRunning(id) {
    startWorkflow(id)
}
```

Two separate round trips, and between them the thing you checked can change —
time-of-check to time-of-use. A poll retrying is enough to get there: ensuring a
lifecycle is an activity, activities are at-least-once, so the whole block can
run twice.

Temporal will not actually let you start two workflows with one id while one is
running; that is a server-side guarantee. So the damage is not duplicate
workflows. It is this:

- You own a **failure path that has to be read as success**. Treat
  `WorkflowExecutionAlreadyStarted` as an error and the activity fails, retries,
  fails identically, and reports a problem with a TFR that is being tracked
  correctly.
- The check is **unreliable anyway** if it reads visibility, which is eventually
  consistent. It can answer "not running" about a workflow that certainly is.
- Worst, the **`else` branch has a job and nowhere to put it.** A running
  workflow still needs the current snapshot, or Part 6's sync never fires:

  ```go
  // DON'T
  if !workflowIsRunning(id) {
      startWorkflow(id, snapshot)                 // snapshot as input
  } else {
      signalWorkflow(id, SignalSync, snapshot)    // snapshot as signal
  }
  ```

  Two code paths that must agree, and the race sits exactly on the boundary.
  Each path's failure is the other path's success condition.

The problem is not duplication. It is **branching on state you cannot reliably
observe, with different code on each side.** There is something better.

**Workflow ids are unique across running executions.** That is a server-side
guarantee, not something you enforce. Derive the id from the NOTAM id:

```go
func LifecycleWorkflowID(notamID string) string {
    return "tfr-" + faa.NormalizedID(notamID)   // 6/4614 -> tfr-6_4614
}
```

`faa.NormalizedID` already exists — [`internal/faa/model.go:29`](internal/faa/model.go#L29). It
replaces the slash with an underscore, and it is the same function that builds
the FAA detail URLs, so one TFR has one spelling everywhere.

> **This is the id Part 7 was scoping idempotency keys with.**
>
> Part 7 put `workflow.GetInfo(ctx).WorkflowExecution.ID` into `lifecycleState`
> and built keys as `workflowID + ":" + postKey`. This function is where that
> string comes from — the poller chooses it when it calls
> `SignalWithStartWorkflow`, Temporal records it in `WorkflowExecutionStarted`,
> and `GetInfo` reads it back out. So for NOTAM 6/5408 the keys are:
>
> ```
> tfr-6_5408:new
> tfr-6_5408:ended
> tfr-6_5408:updated:a3f91c4e2b…
> ```
>
> Which closes the loop on why the **workflow** id and not the run id. The run
> id is generated fresh by Temporal for every execution, including the ones
> `ContinueAsNew` creates in Part 11. The workflow id is chosen *here*, by you,
> from the NOTAM id — so it is the same string for as long as that TFR exists,
> across any number of runs, restarts and redeploys. The idempotency key needs
> to name the TFR, and this is the only identifier that does.

Then use `SignalWithStartWorkflow`, which starts the workflow if no run with
that id is open, and delivers the signal either way — atomically:

```go
run, err := a.Temporal.SignalWithStartWorkflow(
    ctx,
    wfID,
    SignalSync, in.Snapshot,       // the signal
    opts,
    LifecycleWorkflowType,          // the workflow, if it needs starting
    LifecycleInput{...},
)
```

The server does this under the same lock that enforces id uniqueness:

```
is there a running execution with this id?
   yes → deliver the signal to it
   no  → start one, then deliver the signal to the new run
```

Which is the whole point. The atomicity you needed always existed *there*;
check-then-act could not reach it, because the answer had to travel back to your
code before you could act on it. Delete the branch and there is nothing left to
race. Both failure paths go with it: no `AlreadyStarted`, because starting was
conditional; no `NotFound`, because the signal is never sent to nothing.

One call gives you three things:

- **dedupe** — the id already exists, so no second workflow
- **change detection** — the signal carries the current fingerprint
- **delivery** — a running workflow gets the update

> Brace for the argument list. It carries **two sets of arguments for two
> different operations** — signal name and payload, then start options, workflow
> type and workflow input. Read it as "signal this workflow, and here is how to
> create it if it is absent."

### The contract file

Before writing the activity you hit a wall. `EnsureLifecycle` lives in
`internal/activities` and needs to name the workflow it starts — but the name
constants are in `cmd/worker/main.go`, which is `package main` and **cannot be
imported by anything.**

Nor can they move to `workflows`: that package already imports `activities`, so
`activities` importing it back is a cycle, which Go rejects outright.

```
workflows ──imports──> activities        ✓
activities ──imports──> workflows        ✗ cycle
```

One direction only. So the names go in `internal/activities/contract.go`, and
`workflows` reads them from there — the direction that already exists.

The realisation is that a "contract" is not just names. It is **everything that
crosses the workflow/activity boundary as serialised data or as an identifier:**

```go
const (
    LifecycleWorkflowType = "TFRLifecycleWorkflow"
    PollerWorkflowType    = "TFRPollerWorkflow"

    PostMessageName       = "PostMessage"
    FetchAndFilterName    = "FetchAndFilterTFRs"
    EnsureLifecycleName   = "EnsureLifecycle"
    ReconcileRemovalsName = "ReconcileRemovals"
)

const (
    SignalSync    = "tfr-sync"
    SignalRemoved = "tfr-removed"
)

type LifecycleInput struct { ... }   // moved from workflows
type RemovalInfo struct { ... }      // moved from workflows

func LifecycleWorkflowID(notamID string) string { ... }
```

Worth doing for its own sake, not only to break the cycle. A test can now assert
the two sides agree. Before this, the workflow asked for `"PostMessage"` as a
bare literal and the worker registered `"PostMessage"` as a *different* bare
literal, and nothing checked they matched — a typo in either would compile fine
and fail at runtime with `unable to find activityType=PostMesage`, in
production, on the first message.

### `EnsureLifecycle`

`Activities` gains a Temporal client, plus the task queue and namespace it
needs:

```go
type Activities struct {
    Telegram telegram.Poster
    FAA      *faa.Client
    Filter   *filter.Filter

    Temporal  client.Client
    TaskQueue string
    Namespace string
}
```

This looks circular — the server schedules an activity, the worker runs it, the
activity calls back into the server. It is fine, because **activities have no
restrictions.** `PostMessage` already calls Telegram; `FetchAndFilterTFRs`
already fetches from the FAA. An activity is just a function.

So the rule is not "activities touch the outside world, workflows touch
Temporal". It is: **anything whose answer could differ between two runs belongs
in an activity** — including questions you ask Temporal itself.

```go
func (a *Activities) EnsureLifecycle(ctx context.Context, in EnsureLifecycleInput) (*EnsureLifecycleOutput, error) {
    notamID := in.Snapshot.TFR.NotamID
    wfID := LifecycleWorkflowID(notamID)

    opts := client.StartWorkflowOptions{TaskQueue: a.TaskQueue}

    run, err := a.Temporal.SignalWithStartWorkflow(
        ctx, wfID,
        SignalSync, in.Snapshot,
        opts, LifecycleWorkflowType,
        LifecycleInput{NotamID: notamID, Snapshot: in.Snapshot},
    )
    if err != nil {
        return nil, fmt.Errorf("signal with start %s: %w", wfID, err)
    }

    return &EnsureLifecycleOutput{
        WorkflowID: run.GetID(),
        RunID:      run.GetRunID(),
    }, nil
}
```

Three things worth noting.

**The output cannot tell you whether it started one.** `SignalWithStartWorkflow`
returns an id and a run id, and no "I created this" flag. Not an oversight —
knowing would mean asking, and not asking is the point.

**The snapshot is passed twice**, as the signal payload and as the workflow
input. That is the redundant signal below.

**`run` is not awaited.** `run.Get(ctx, nil)` would block until the lifecycle
workflow *finishes* — weeks, for a wildfire — and the activity would time out
long before. You start it and walk away.

That last point also answers "why not a child workflow?". A child's lifetime is
tied to its parent by the parent close policy, and the poller is a short
scheduled run that must exit in seconds. Lifecycle workflows have to outlive the
poll that created them.

### The redundant signal

`SignalWithStartWorkflow` always delivers its signal — there is no "only if you
started it" mode. So every workflow it starts begins life with one meaningless
message in its mailbox: a sync carrying the same snapshot it was just handed as
input.

And it is not only at startup. **Every poll signals every matching TFR**, so the
overwhelming majority of syncs the system ever delivers carry nothing new —
roughly `12 TFRs × every 5 min × forever`, against a handful of real amendments
in a TFR's whole life.

Which is what makes Part 6's fingerprint guard load-bearing rather than
defensive. Without it, every TFR posts "✏️ TFR updated" every five minutes until
it expires. With it, a redundant sync costs one loop iteration:

```
INFO   waiting for the TFR to end    duration 96h57m35s
DEBUG  NewTimer           TimerID 12 Duration 96h57m35s
DEBUG  RequestCancelTimer TimerID 12
DEBUG  sync carries no change        notam_id 6/4198
INFO   waiting for the TFR to end    duration 96h57m35s
DEBUG  NewTimer           TimerID 14 Duration 96h57m35s
```

Two timers created and one cancelled, to end up exactly where it started. That
is the whole price. And the machinery that looks wasteful there is the same
machinery that makes an amendment take effect — had that sync carried a real
change, the second timer would have had a *different* duration.

You can also drain the mailbox at startup, so the announcement is made from the
freshest snapshot rather than from the input:

```go
func (s *lifecycleState) drainSyncs(syncCh workflow.ReceiveChannel) {
    for {
        var snap activities.TFRSnapshot
        if !syncCh.ReceiveAsync(&snap) {   // non-blocking
            return
        }
        if snap.TFR != nil && snap.FingerPrint != s.snapshot.FingerPrint {
            s.snapshot = snap
        }
    }
}
```

`ReceiveAsync` takes a message if one is waiting and returns `false` immediately
if the mailbox is empty — so this empties the channel and stops, never waiting.
Note it updates the snapshot but posts nothing: draining is about **starting from
the right state**, not about reporting transitions.

Be honest about what it buys, though. It only matters when two polls land before
the workflow's first task runs, which needs a worker that is down, mid-deploy or
badly backlogged. In the common case there is exactly one pending sync, identical
to the input, and the guard was going to absorb it anyway.

### Detecting removals

A TFR's end is often invisible. The FAA feed never says "cancelled" — the NOTAM
simply stops appearing. So absence is the only signal there is, and noticing an
absence means remembering what was present.

The poller cannot remember. Part 10 runs it from a Schedule, and a Schedule
starts a **new execution** on every firing: new run, empty state, no
recollection of five minutes ago.

Here is the move: you already have a durable record of every tracked TFR, and it
is not a database you built. It is **the set of running lifecycle workflows.**

```
things we are tracking  = running lifecycle workflows   (ask Temporal)
things currently real   = this poll's NOTAM ids         (ask the FAA)
removed                 = the first set minus the second
```

No extra storage, nothing to keep in sync, and it survives worker restarts
because Temporal is holding it. That is a different way to think about workflow
state than "a workflow is a job that runs": each lifecycle workflow is a **live,
queryable fact** — *this TFR is being watched* — and the collection is a view you
can read.

```go
query := fmt.Sprintf(
    `WorkflowType = %q AND ExecutionStatus = "Running"`, LifecycleWorkflowType)

resp, err := a.Temporal.ListWorkflow(ctx,
    &workflowservice.ListWorkflowExecutionsRequest{
        Namespace:     a.Namespace,
        Query:         query,
        PageSize:      100,
        NextPageToken: token,
    })
```

Four details:

- **`ListWorkflow` must be in an activity.** Its answer changes between replays.
- **Paginate.** Twelve TFRs fit one page today; a bad fire season, or a shared
  namespace, does not. A paginated API called once is a bug that only appears
  under load.
- **`%q` from the constant**, so a rename cannot desync the query from the
  registration.
- **Compare in the normalised space.** Do not reverse `NormalizedID` — build the
  ids forward with the same function the poller starts them with:

  ```go
  expected := make(map[string]bool, len(in.SeenIDs))
  for _, notamID := range in.SeenIDs {
      expected[LifecycleWorkflowID(notamID)] = true
  }
  ```

### Two ways this view can lie

**The list lags.** Visibility is eventually consistent, so a workflow started
seconds ago may be absent. That is the **safe** direction: you simply do not
consider it, and it is reconciled next round. The mirror case needs care — a
workflow that just *closed* can still be listed, so signalling it returns
`NotFound`. That has to be a soft error, or one stale entry fails the whole poll.

**The feed lied first**, and this one is dangerous. Reconciliation asks "which
tracked TFRs are missing from the feed?", which assumes the feed is *complete*.
If it is not, every tracked TFR looks removed at once:

```
FAA returns a truncated list (half an outage, 200 OK with 3 entries)
  → SeenIDs has 3 ids
  → 12 running workflows, 11 unmatched
  → 11 × "❌ TFR cancelled"
```

Eleven false cancellations for restrictions still in force — and the workflows
then *complete*, so nothing is left alive to correct itself next poll.

Which is what `ListSize` on `FetchAndFilterOutput` is for:

```go
switch {
case in.ListSize == 0:
    out.Skipped = "the FAA list was empty"
case in.ListSize < len(running):
    out.Skipped = fmt.Sprintf("the FAA list had %d entries but %d TFRs are tracked",
        in.ListSize, len(running))
}
if out.Skipped != "" {
    return out, nil      // a decision, not a failure
}
```

The second case works because of how the three quantities nest:

```
running workflows ⊆ Matches ⊆ SeenIDs      and  len(SeenIDs) == ListSize
```

You cannot be tracking more TFRs than exist in the whole feed, so a list smaller
than what you track cannot be the truth. Every guard here is a consequence of
that nesting — which is also why `SeenIDs` must be **every** id seen, matched or
not. A TFR amended out of your region is still *in* the feed, so it is not
removed; it is a different event, and the unused `StepOutOfArea` is waiting for
it in Part 9.

Note the skip returns `out`, not an error. Skipping is a *decision* — the poll
worked and declined to act on a list it does not trust. An error would make
Temporal retry against the same bad list.

> The recurring judgment: **when two error directions cost very differently, bias
> the code deliberately toward the cheaper one.** Skipping costs five minutes of
> staleness. Acting on a bad list costs mass misinformation plus the machinery
> that would have fixed it.

### Exercise

Write `PollerWorkflow`. One `FetchAndFilterTFRs`, one `EnsureLifecycle` per
match, one `ReconcileRemovals`.

The substance is that the same `if err != nil` gets **three different answers**:

| step | on failure | why |
|---|---|---|
| fetch | **hard** — `return nil, err` | no list means no work, and reconciling against nothing is dangerous |
| ensure, per TFR | **soft** — record and `continue` | the other matches are independent and still need tracking |
| reconcile | **soft** — record and return | the ensures already succeeded; this costs five minutes of delay |

Getting these wrong is the main way a poller goes bad. Make the fetch soft and
you reconcile against an empty list. Make the per-TFR case hard and one bad
NOTAM silently stops eleven TFRs from being tracked at all.

> **A trap worth walking into.** Write the soft branch:
>
> ```go
> if err != nil {
>     log.Error("could not ensure lifecycle", "notam_id", notamID, "error", err)
>     out.SoftErrors = append(out.SoftErrors, notamID+": "+err.Error())
>     continue
> }
> ```
>
> With only `StartToCloseTimeout` set — as the lifecycle workflow has — **that
> `continue` is unreachable.** Temporal's default `RetryPolicy` has
> `MaximumAttempts: 0`, meaning unlimited, so a failing activity is retried
> forever with backoff and `Get` never returns. The poll blocks on TFR #3 and
> never reaches #4.
>
> A soft error only exists if the activity is allowed to *finally* fail:
>
> ```go
> actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
>     StartToCloseTimeout:    30 * time.Second,  // one attempt
>     ScheduleToCloseTimeout: 2 * time.Minute,   // all attempts plus waits
>     RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 3},
> })
> ```
>
> The two timeouts are not redundant. `StartToClose` is how Temporal **detects**
> a lost attempt — a dead worker does not report in, so only a clock can tell
> "still working" from "gone", and without one a stuck attempt silently consumes
> the entire `ScheduleToClose` window. `ScheduleToClose` is what **stops** the
> retrying. One creates retries, the other ends them.
>
> **"Handle the error softly" and "retry forever" are contradictory
> instructions.** If you intend to carry on past a failure, you have to tell
> Temporal that failure is a possible outcome — otherwise the default quietly
> wins and your error branch is decoration.

Keep the loop **sequential**. Parallel futures would be deterministic and legal,
but each `EnsureLifecycle` is one fast RPC, twelve take under a second, and the
parallel version doubles the code while making the soft-error bookkeeping
fiddlier.

Return a `PollerOutput` rather than only logging, so `temporal workflow show` on
a past run tells you what happened.

### Check your work

Four tests, and three of them are about those three failure answers.

| Scenario | Expected |
|---|---|
| two matches, five seen ids | two `EnsureLifecycle` calls in list order; reconcile gets **all five** ids |
| one TFR's ensure fails | workflow **completes with no error**; the other is ensured; reconcile still runs |
| the fetch fails | workflow **errors**; `ensureCalls` and `reconcileCalls` are both **empty** |
| reconcile fails | workflow completes; `Ensured` still 1; the soft error names the step; nothing signalled |

Stand in for all three activities the way `recorder` stands in for
`PostMessage`: plain functions registered under the real names, with fields
saying what they should do and fields recording what was asked.

```go
type pollerStub struct {
    fetch     *activities.FetchAndFilterOutput
    fetchErr  error
    ensureErr map[string]error   // notam id -> the error to return for it
    ...
    ensureCalls    []string
    reconcileCalls []activities.ReconcileRemovalsInput
}
```

A test double has two jobs: **behave** on the way in, **record** on the way out.
`ensureErr` as a map is what lets one run have some TFRs fail and others not —
and most tests never set it, so it stays a nil map, which reads perfectly safely.

Three things these tests pin down that nothing else does:

**The ordering assertion.** `ensureCalls[0]` then `[1]`. A determinism guard
disguised as an ordering check — it fails if someone converts the loop to
parallel futures collected out of order.

**`len(rec.SeenIDs) == 5`, not 2.** This is the test that catches `SeenIDs`
narrowed to matches only. Put the consequence in the failure message so a future
reader does not simply change the 5 to a 2.

**The retry count.** `6/4198` should appear in `ensureCalls` exactly **three**
times. That number is a direct test of the activity options:

| `ensureCalls` shows | means |
|---|---|
| ×3 | `MaximumAttempts: 3`, as configured |
| ×1 | retries disabled |
| ×lots | `MaximumAttempts` unset — only `ScheduleToCloseTimeout` stopped it |
| test hangs | neither bound set, and the soft-error branch is unreachable |

> **Why the hard and soft tests are both needed.** Each one alone can be
> satisfied by wrong code:
>
> | if you only had | the lazy way to pass it | the bug that ships |
> |---|---|---|
> | the soft test | make *everything* soft | mass false cancellation |
> | the hard test | make *everything* hard | one bad NOTAM blocks eleven |
>
> Nothing in the source announces that the difference is deliberate — three
> `if err != nil` blocks, 26 lines apart, with `return nil, err`, `continue` and
> `return out, nil` as the only distinguishing marks. To a future reader that
> looks like an **inconsistency**, the kind of thing you tidy up. One test per
> situation is what records the difference; a single test can only ever pin one
> side, and "make them consistent" will always look like an improvement.
>
> A comment cannot do this job, because a comment cannot fail a build. Someone
> can change `return nil, err` to `continue` and leave the comment above it,
> now describing code that no longer exists.

### Run it for real

Worth doing before Part 9, because the poller is the first part where the whole
system moves on its own.

```
temporal server start-dev                                      # terminal 1
FILTER_MODE=state DRY_RUN=true go run ./cmd/worker             # terminal 2

temporal workflow start \                                      # terminal 3
  --task-queue tfr-notifier \
  --type TFRPollerWorkflow \
  --workflow-id poll-manual-1
```

`DRY_RUN=true` matters — otherwise every match posts a live message. `--type` is
the registered name, not the Go identifier. And `make schedule` will not work
yet; `cmd/scheduler-setup` arrives in Part 10.

Run the poll **twice**. The first starts a lifecycle workflow; the second is the
one where it already exists, so the sync has somewhere to land and you can watch
the trace above happen.

```
temporal workflow list
   Status     WorkflowId            Type                  StartTime
  Running    tfr-6_4198     TFRLifecycleWorkflow  30 seconds ago
  Completed  poll-manual-1  TFRPollerWorkflow     30 seconds ago
```

Three things to notice in `temporal workflow show`:

- **`tfr-6_4198`** — the id contract, round-tripped. Your Part 7 idempotency keys
  are now scoped by this instead of a test placeholder.
- **Six history events per activity call** — three for the activity, three for
  the workflow task that handles its result. A workflow amended daily for months
  accumulates these forever, replayed from event 1 every time a worker picks it
  up. That is Part 11's entire motivation, visible in one listing.
- **You can reuse `poll-manual-1`** once the previous run closed. That is
  `WorkflowIDReusePolicy` — the same behaviour `EnsureLifecycle` relies on so a
  reissued NOTAM gets a fresh workflow under the same id.

---

## Part 9 — The determinism trap

Here is a decision that looks obviously safe and is not.

When a TFR is amended, re-check whether it still overlaps your region. The
check is a pure function — no I/O, no clock, no randomness — so calling it
inline from workflow code feels like the plainly correct thing to do.

```go
// looks fine. is a bug.
if !region.OverlapsTFR(incoming.TFR) {
    s.post(telegram.StepOutOfArea, telegram.FormatOutOfArea(incoming.TFR))
    return waitDone, nil
}
```

This part is mostly one idea, and the code is small. It is here because the idea
is the one most likely to cost you a production incident later.

### What replay actually checks

Picture an assistant with amnesia. Every time they wake up they cannot remember
anything they did, so they re-read the checklist from line 1 and walk down it
again. They do not *redo* the work; they keep a diary of what was already done,
and tick each checklist line off against the diary as they go.

The rule is: **the checklist must produce the same actions, in the same order,
as the diary records.** Line 4 says "set a timer", diary entry 4 says "set a
timer" — fine, carry on. Line 4 says "go home", diary says "set a timer" — the
assistant freezes. It has no way to know which version of reality is true, so
it refuses to continue.

The diary is Temporal's event history. The checklist is your workflow function.
The actions being compared are **commands**: start an activity, start a timer,
complete the workflow.

Now put this line on the checklist:

> *Look at the county map on the office wall. If the fire is inside the county,
> keep waiting. If not, send the "not our problem" letter and go home.*

The map is **on the wall**, not in the diary. Somebody can redraw it overnight.
When they do, the assistant walks the same checklist, reads a different map, and
takes a different action than the diary says it took. Freeze.

### Why the polygon is different from the TFR

It is tempting to summarise this as "the TFR can change, so re-check it in an
activity." That is not it, and getting the direction right matters.

The TFR's own geometry is perfectly safe. It arrives in the signal payload, is
stored in `s.snapshot`, and is recorded in workflow history. On replay it comes
back byte-identical. **Durable state is never the problem.**

The thing that can change is *your polygon*. `cmd/worker/main.go` builds it at
startup:

```go
region, err := geo.LoadRegion(cfg.RegionGeoJSONPath, cfg.RegionBufferNM)
```

That reads a file off disk. Redeploy with `REGION_BUFFER_NM=10` instead of 25,
or edit `configs/front_range.geojson`, and the new worker holds a different
polygon than the one that ran the workflow last week.

So `region.OverlapsTFR(tfr)` is a pure function of its inputs — and one of those
inputs is worker-local and mutable. **Purity of the function tells you nothing
when an argument comes from outside history.**

Here is how it breaks, concretely:

| When | What happens |
|---|---|
| Nov 1 | TFR 6/4198 appears, 5 NM near Pagosa Springs. Buffer is 25 NM, it overlaps. Workflow starts, posts "New TFR", settles into `wait()` on a timer. |
| Nov 3 | You redeploy with `REGION_BUFFER_NM=10`. The new worker loads a narrower polygon. |
| Nov 3, +10m | A sync signal arrives. The worker holding that workflow was restarted, so it must **replay** from line 1 to rebuild `s.snapshot`, `s.postedSteps`, `s.amendments`. |
| | Replay reaches your `if`, calls `OverlapsTFR` with *today's* 10 NM polygon, gets `false`, and wants to post "out of area" and return. |
| | History says a timer was started at that point. Mismatch. Non-determinism error. |

And then it retries forever, because nothing about it is transient. Same code,
same history, same file on disk, same wrong answer, every time. Temporal's whole
safety net is built for failures that heal by waiting, and this one does not.
The only ways out are to change the code, restore the old file, or terminate the
workflow.

The part that catches people: **replay is not a disaster-recovery event.** It
happens every time a workflow is brought back into memory — after a deploy,
after a worker restart, after the workflow sat idle long enough to be evicted
from cache. Lifecycle workflows live for days. They get replayed constantly. So
"this only breaks if something goes wrong" is backwards; the breakage is
scheduled for your next deploy that touches the region config, and it only bites
the long-running workflows you most wanted to keep.

### Config is innocent; the `if` arms it

One important qualifier, because it is easy to over-learn this lesson.

**Right now you can change `REGION_BUFFER_NM` mid-wildfire and nothing breaks.**
No workflow code reads it. The buffer reaches `geo.Region`, which reaches
`filter.Filter`, which lives on `Activities` — so it is only ever read inside
`FetchAndFilterTFRs`. Activities are not replayed. Their *results* are in
history; their code never runs twice for one attempt.

So the rule is not "changing config breaks determinism". It is:

> Changing config breaks determinism **only if workflow code reads that config**.

And even then, only for executions whose history was written under the old
value. Workflows started after the change read the new polygon at event 1 and
record decisions consistent with it all the way down. Which is the cruel part:
exposure scales with how long-lived and important a workflow is.

### The one exception: `RegionLabel`

`telegram.RegionLabel` is the same *kind* of value — a package-level var set once
at worker start from `REGION_LABEL`, changeable on any redeploy. And it **is**
read directly from workflow code, every time a message is formatted.

That is safe, and knowing why sharpens the whole rule.

Replay compares the **sequence of commands**. It does not compare the arguments
you passed to an activity.

```go
// Steers a branch. Two different polygons -> two different command sequences.
if !region.OverlapsTFR(incoming.TFR) {
    s.post(telegram.StepOutOfArea, ...)   // command A, then complete
    return waitDone, nil
}
// ...otherwise fall through and arm a timer     // command B

// Steers nothing. Two different labels -> the same one command, different payload.
text := telegram.FormatNew(s.snapshot.TFR, now)   // "New TFR — Colorado" vs "— Front Range"
s.post(telegram.StepNew, text)                    // PostMessage, either way
```

Top case: yesterday's worker fell through, today's worker posts and completes.
History says "timer started", the replaying code says "schedule PostMessage".
Divergence.

Bottom case: history says "schedule PostMessage", the replaying code says
"schedule PostMessage". Match. Nobody looks inside the payload. The replayed
message text differs from what was actually sent to Telegram, and that is
harmless — the real send already happened, in an activity, and its result is in
history.

So the test is not "can this value change?" but:

> **Could a change to this value change the shape of the command sequence?**

Cosmetic values pass. Anything feeding an `if` or a loop bound fails, because it
changes *which* commands happen. (A timer's duration on its own does not: replay
matches timers by position, not duration — see Part 12's
[What replay compares](#what-replay-compares).)

The exception is narrow and one line of code away from breaking, which is why
the doc comment on `RegionLabel` reads as a warning rather than a description.
Write `if telegram.RegionLabel == "Colorado"` in workflow code and it becomes the
polygon case immediately.

### CheckRegion

The name goes in `contract.go` with the others, because it is wire format — the
string `"CheckRegion"` is written into `ActivityTaskScheduled.ActivityType.Name`
and looked up in the worker's registry on every replay:

```go
const (
	LifecycleWorkflowType = "TFRLifecycleWorkflow"
	PollerWorkflowType    = "TFRPollerWorkflow"

	PostMessageName       = "PostMessage"
	FetchAndFilterName    = "FetchAndFilterTFRs"
	EnsureLifecycleName   = "EnsureLifecycle"
	ReconcileRemovalsName = "ReconcileRemovals"
	CheckRegionName       = "CheckRegion"
)
```

Then the activity itself, in `internal/activities/activities.go`:

```go
// CheckRegionInput is one geometry question: does this TFR still reach the
// configured region?
//
// The TFR travels as JSON rather than just its NOTAM id, because the whole
// point is to test the AMENDED shapes the workflow is holding — not to look
// the TFR up again and risk testing a third, newer version.
type CheckRegionInput struct {
	TFR *faa.TFR `json:"tfr"`
}

// CheckRegionOutput is the answer, recorded in workflow history.
type CheckRegionOutput struct {
	// InRegion is the decision the workflow branches on.
	InRegion bool `json:"in_region"`

	// Reason is for logs and for reading a past execution with
	// `temporal workflow show`. Nothing branches on it.
	Reason string `json:"reason"`
}

// CheckRegion tests whether a TFR's geometry still overlaps the configured
// region.
//
// This is a pure computation with no I/O, which is exactly why it is tempting
// to call inline from workflow code. It must not be. The polygon is read from
// a GeoJSON file at worker start, so it is worker-local mutable state: a
// redeploy with a different file or buffer would make the same TFR answer
// differently, and a replaying workflow would take a branch its history says
// it did not take.
//
// Running it here makes the ANSWER durable. It is written to history once, and
// every later replay reads the recorded value instead of recomputing it.
func (a *Activities) CheckRegion(ctx context.Context, in CheckRegionInput) (*CheckRegionOutput, error) {
	// A nil TFR is a programming error upstream, not a geometry result. Saying
	// "out of region" here would quietly stop tracking a live restriction.
	if in.TFR == nil {
		return nil, fmt.Errorf("check region: nil TFR")
	}

	// state mode filters on the NOTAM's filed state and has no polygon at all
	// (filter.New permits a nil Region outside front_range mode). Re-checking
	// geometry would be answering a question this deployment never asked, so
	// keep tracking.
	if a.Filter == nil || a.Filter.Region == nil {
		return &CheckRegionOutput{
			InRegion: true,
			Reason:   "no region configured; geometry not checked",
		}, nil
	}

	region := a.Filter.Region

	if region.OverlapsTFR(in.TFR) {
		return &CheckRegionOutput{
			InRegion: true,
			Reason:   "still overlaps " + region.Name(),
		}, nil
	}

	return &CheckRegionOutput{
		InRegion: false,
		Reason:   "amended area no longer reaches " + region.Name(),
	}, nil
}
```

Three decisions in there worth naming.

**`InRegion` is a field, not an error.** You could have returned bare `error` —
nil for "still in region", non-nil for "out". Don't. Errors in Temporal mean
*the attempt failed*, and they get retried. A timeout or a panic in the geometry
code would then be indistinguishable from a real departure, and the workflow
would post "no longer affects the Front Range" and stop tracking a TFR that is
still overhead. The **answer** goes in the return struct; **failures** go in
`error`.

**Nil region returns `true`, not `false`.** Fail-open. In `state` mode there is
no polygon, by design. A `false` there would make every amendment look like a
departure and cancel the whole feed on the first sync. The conservative answer
is "I cannot rule it out, keep going." The `Reason` string is worded to say what
was *skipped* rather than to claim everything is fine.

**The TFR is passed in, not looked up.** The workflow already holds the amended
snapshot. If the activity re-fetched from the FAA it would be testing whatever
is live *now*, possibly a third amendment the workflow has not seen. The input
is the thing being asked about; the activity supplies only the polygon.

Then register it in `cmd/worker/main.go`:

```go
	w.RegisterActivityWithOptions(acts.CheckRegion,
		activity.RegisterOptions{Name: activities.CheckRegionName})
```

Forgetting that line **compiles fine**. You find out at runtime, on the first
amendment, with `unable to find activityType=CheckRegion` — and then it retries
forever. That is the price of resolving activities by string: Part 8 bought you
redeploy safety with it, and the cost is that the compiler can no longer tell
you the two halves got out of sync. The same string has to appear in three
places (the constant, the registration, the `ExecuteActivity` call), and two out
of three is a runtime failure, not a build failure.

### What actually crosses the boundary

Worth being explicit, because it is the point of the whole part. Only these two
blobs move:

```
workflow  ──►  {"tfr": {...shapes, times, notam id...}}
workflow  ◄──  {"in_region": true, "reason": "still overlaps Front Range"}
```

No polygon in either direction. Workflow code never sees the region and could
not name it. The polygon lives in the worker process, and the connection is this
line in `main.go`:

```go
w.RegisterActivityWithOptions(acts.CheckRegion, ...)
```

`acts.CheckRegion` is a **method value** — a function bound to that particular
`acts`. When Temporal delivers a `CheckRegion` task, it calls that bound method,
so `a.Filter.Region` is already sitting there, local.

> The question travels, the answer travels, the polygon stays home.

The bug would be dragging the polygon *across* that line — putting `region` on
`lifecycleState` and calling `OverlapsTFR` from `wait()`. Then the mutable thing
is on the replayed side, and a deploy changes an answer history already recorded.

### Calling it from wait()

A small helper next to `post` and `postKey`:

```go
// stillInRegion asks whether a TFR's current shapes overlap the configured
// region.
//
// It is an activity call rather than a direct region.OverlapsTFR, even though
// the geometry test is a pure function. The polygon is loaded from a GeoJSON
// file at worker start, so it is worker-local state that a redeploy can change.
//
// Going through an activity records the ANSWER in history, so every replay
// reads the same boolean no matter which polygon the current worker holds.
func (s *lifecycleState) stillInRegion(tfr *faa.TFR) (bool, error) {
	// A bounded retry, deliberately unlike s.actx.
	//
	// A post is worth retrying indefinitely: Telegram may be down for an hour
	// and the message still matters when it comes back. A region check is not.
	// It is a pure computation over data already in hand, so a failure means a
	// missing registration, a nil TFR, or a bug in the geometry — none of which
	// heal by waiting. Unlimited retries would turn a bug into a permanently
	// wedged workflow instead of a logged warning and a TFR still tracked.
	//
	// Three attempts still covers the one genuinely transient case: a worker
	// that died mid-attempt and never reported in.
	rctx := workflow.WithActivityOptions(s.ctx, workflow.ActivityOptions{
		StartToCloseTimeout:    30 * time.Second,
		ScheduleToCloseTimeout: 2 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			MaximumAttempts: 3,
		},
	})

	in := activities.CheckRegionInput{TFR: tfr}

	future := workflow.ExecuteActivity(rctx, activities.CheckRegionName, in)

	var out activities.CheckRegionOutput
	if err := future.Get(s.ctx, &out); err != nil {
		return false, fmt.Errorf("check region: %w", err)
	}

	s.log.Info("region re-check",
		"notam_id", s.notamID,
		"in_region", out.InRegion,
		"reason", out.Reason)

	return out.InRegion, nil
}
```

Note the two contexts, because the asymmetry looks like a mistake and is not.
`rctx` goes to `ExecuteActivity` because that is the only call that reads
activity options — it bakes them into the `ScheduleActivityTask` command. Plain
`s.ctx` goes to `future.Get`, which never looks at options; what it reads from
its context is **cancellation**. Since `rctx` is derived from `s.ctx` they have
identical cancellation, so either would work, and `s.ctx` is the plainer way to
say "block until the workflow itself is cancelled." It matters when the contexts
genuinely differ: pass `wait()`'s cancellable `timerCtx` to a `Get` and
`cancelTimer()` would make that `Get` abandon its wait.

> `ExecuteActivity`'s context says how to run it. `Get`'s context says how long
> you are willing to stand there waiting.

And changing those options is safe for running workflows, for the `RegionLabel`
reason: it still emits one `ScheduleActivityTask` for `CheckRegion` at the same
point. The retry policy is an *attribute* of that command, like the input
payload. Attributes can differ; the sequence cannot.

Then the sync branch of `wait()`:

```go
	case gotSync:
		// Everypoll signals every matching TFR, so most arrivals say nothing
		// new. The fingerprint makes that a string compare instead of walking
		// nested geometry.
		if incoming.TFR == nil ||
			incoming.FingerPrint == "" ||
			incoming.FingerPrint == s.snapshot.FingerPrint {
			s.log.Debug("sync carries no change", "notam_id", s.notamID)
			return waitContinue, nil
		}

		// A real amendment. Work out what changed BEFORE replacing the
		// snapshot, because Changes compares against the previous one.
		changes := incoming.TFR.Changes(s.snapshot.TFR)

		// The amendment may have moved the TFR away from us. Ask BEFORE
		// announcing a change, so a departure reads as one message rather than
		// "it changed" followed by "it is gone".
		//
		// Below the fingerprint guard on purpose: every poll signals every
		// matching TFR, so asking above it would buy an activity round-trip
		// per TFR per poll forever.
		inRegion, err := s.stillInRegion(incoming.TFR)
		if err != nil {
			// No answer available. Keep tracking: the one unrecoverable
			// mistake is going silent on a restriction that is still there.
			// The next amendment re-asks.
			s.log.Error("region re-check failed; continuing to track",
				"notam_id", s.notamID, "error", err)
			inRegion = true
		}

		if !inRegion {
			outID, err := s.post(telegram.StepOutOfArea,
				telegram.FormatOutOfArea(incoming.TFR, changes))
			if err != nil {
				return waitDone, err
			}

			s.log.Info("TFR amended out of the region; stopping",
				"notam_id", s.notamID,
				"message_id", outID)

			return waitDone, nil
		}

		s.snapshot = incoming
		s.amendments++

		updatedID, err := s.post(telegram.StepUpdated,
			telegram.FormatUpdated(s.snapshot.TFR, changes))
		if err != nil {
			return waitContinue, err
		}

		s.log.Info("TFR amended",
			"notam_id", s.notamID,
			"changes", changes,
			"message_id", updatedID)

		return waitContinue, nil
```

### Four ordering decisions

Each is a place where the obvious arrangement is wrong.

**1. After the fingerprint guard, not before.** The poller signals every matching
TFR on every poll — five minutes, a dozen TFRs, forever — and almost all of
those syncs carry nothing new. Above the guard you buy an activity round-trip
per TFR per poll: roughly 3,500 pointless executions a day, each a pair of events
in some workflow's history. History has a size limit, so this is a correctness
concern and not only a cost one. Below the guard it fires on genuine amendments
only: a handful a week.

**2. Before posting `StepUpdated`, not after.** A reader decision. The "after"
arrangement produces two buzzes five seconds apart:

> ✏️ **TFR updated** — area shrank from 12 to 3 NM radius
> ↩️ **TFR no longer affects the Front Range**

The first asks the reader to take in a detail about a restriction; the second
tells them it was never theirs to worry about. The shrink was the *mechanism* of
the departure, not news in its own right. So `FormatOutOfArea` takes `changes`
and carries the reason itself — one message, no detail lost:

```go
↩️ TFR no longer affects the Front Range
NOTAM: 6/5678
What changed: area shrank from 12 to 3 NM radius
The amended area no longer reaches the region. This feed will stop tracking it.
```

`changes` may be empty, so that line is conditional, exactly as in
`FormatUpdated`.

**3. On error, `inRegion = true` — never `return err`.** Returning the error
propagates up and **fails the workflow**, which stops tracking a restriction
that may still be overhead, for the same reason a wrong `false` would. Same
asymmetry as Part 8's hard/soft split: a failed check costs a slightly stale
message, a wrong `false` costs silence on a live TFR. One honest consequence —
after a failed check the fingerprint guard means you will not re-ask until the
*next* amendment, so a TFR could sit out of area for days, still tracked. That
is the price of failing in the safe direction, and it is the right price.

**4. State mutation after the branch — clarity, not correctness.** It is
tempting to present this one as load-bearing. It is not, quite. The departure
path returns immediately, and even if `s.post` failed there, the workflow task
fails and replay rebuilds all state from history, so a stray `s.amendments++`
could not leak. The real reason is readability: the departure path reads entirely
from `incoming` and mutates nothing, so "we are stopping" and "we are carrying
on with a new snapshot" stay visibly separate.

### Testing it

The first thing to notice is that **without new tests, this feature appears to
work and is not exercised at all.** `recorder.register` installs only
`PostMessage`. Add the region check and the three existing amendment tests still
pass — the activity lookup fails, `future.Get` returns an error, fail-open
shrugs, and every assertion holds. The region check is completely non-functional
and the suite cannot tell.

That is the shadow side of decision 3: failing in the safe direction means
failing *quietly*, and quiet failure is invisible to tests that only walk the
happy path. The behaviour is right; the coverage is a lie.

So first the recorder learns to answer:

```go
type recorder struct {
	posted []activities.PostMessageInput
	nextID int64

	// regionAnswer is what the stubbed CheckRegion returns.
	//
	// Its zero value is false, like any bool, which would make every amendment
	// test assert a departure. newRecorder sets it to true instead, so tests
	// written before this check existed keep their original meaning: an
	// amendment that stays in the region.
	regionAnswer bool

	// regionErr, when set, makes CheckRegion fail instead of answering. The
	// workflow is supposed to keep tracking in that case.
	regionErr error

	// regionCalls is every TFR the workflow asked about, in order. It lets a
	// test assert the check happened at all, and that it was asked about the
	// AMENDED shapes rather than the original ones.
	regionCalls []*faa.TFR
}

func newRecorder() *recorder {
	return &recorder{
		nextID: 1000,

		// Not the zero value. Fail-open is the workflow's behaviour on an
		// ERROR; a stub defaulting to false would instead make every existing
		// amendment test assert a departure.
		regionAnswer: true,
	}
}
```

and `register` gains a second activity:

```go
	env.RegisterActivityWithOptions(
		func(_ context.Context, in activities.CheckRegionInput) (*activities.CheckRegionOutput, error) {
			// Recorded BEFORE the error check, so a failing check still counts
			// as "the workflow did ask".
			r.regionCalls = append(r.regionCalls, in.TFR)

			if r.regionErr != nil {
				return nil, r.regionErr
			}

			return &activities.CheckRegionOutput{
				InRegion: r.regionAnswer,
				Reason:   "stub",
			}, nil
		},
		activity.RegisterOptions{Name: activities.CheckRegionName})
```

A test double here has to **behave** on the way in — the workflow branches on
what it says — as well as **record** on the way out. That is the same shape as
Part 8's `pollerStub`.

This alone proves nothing; it just means the existing tests now exercise a
working check that says "still in region" instead of silently falling through
the error path. Two new tests do the proving.

**`TestWaitSyncAmendedOutOfRegion`** — set `rec.regionAnswer = false`, send an
amendment, and assert the workflow posts the departure, does **not** post "TFR
updated", and completes. Use the wildfire fixture, which has no end time: with
no end timer, the only thing that can finish this workflow is the departure, so
`IsWorkflowCompleted` means what you want it to mean. Also assert what the check
was asked about:

```go
	if got := rec.regionCalls[0].Areas[0].Shapes[0].RadiusNM; got != 3 {
		t.Errorf("CheckRegion was asked about radius %v, want 3 — "+
			"it must be handed the amendment, not the original snapshot", got)
	}
```

Note what decides the outcome: `rec.regionAnswer`, not the geometry. The radius
change is only there so the fingerprint differs and the amendment gets past the
"sync carries no change" guard. The verdict comes from the stubbed activity,
which is the whole point of this part — the workflow never computes it.

**`TestWaitSyncRegionCheckFailsKeepsTracking`** — set `rec.regionErr`, send an
amendment, and assert the workflow posts the update as usual, posts no
departure, does not fail, and is still listening for a removal days later.

And this test is where the bounded retry stops being a footnote. With `s.actx`'s
unlimited default, a failing `CheckRegion` retries forever: `future.Get` never
returns, the `if err != nil` branch is never reached, and the test dies on the
environment's timeout instead of proving anything. **The fail-open code is
unreachable without a retry cap** — which is not a test problem to work around
but a real defect, since in production a missing registration would wedge the
workflow rather than log a warning.

One assertion surprises everybody the first time:

```go
	// Three, not one: the stub records every ATTEMPT, and stillInRegion caps
	// retries at three. That makes this assertion do double duty — it also
	// pins the retry policy down. Remove MaximumAttempts and the activity
	// retries without limit, which does not fail here, it HANGS until the test
	// environment's own timeout.
	if len(rec.regionCalls) != 3 {
		t.Errorf("CheckRegion attempted %d times, want 3 (the retry cap)",
			len(rec.regionCalls))
	}
```

#### Why both tests are needed

Each catches a bug the other cannot see. The test for whether you need two tests
is never "do they feel different" — it is "is there a change that breaks one and
not the other?"

**Bug A** — delete the `if !inRegion` block entirely.

- *Out-of-region test fails.* It made the check say `false` and expected a
  departure message. None comes.
- *Fail-open test passes.* It never wanted a departure.

**Bug B** — write the error branch the normal Go way, `return waitContinue, err`
instead of `inRegion = true`.

- *Fail-open test fails.* The workflow errors out and the removal signal three
  days later never arrives, because the workflow is already dead.
- *Out-of-region test passes.* There the check *succeeds*, so `err` is nil and
  that line never runs.

The asymmetry is what makes the fail-open test the more important one. Bug A is
loud: the departure message never appears, and the first time a TFR genuinely
moves away you would notice the channel still talking about it. Bug B is silent.
It triggers only when the region check fails — a bad byte in the GeoJSON, a
registration line lost in a refactor. On that day every amended TFR kills its
own workflow, and the channel simply stops mentioning them. No error, no
message, nothing.

A useful way to hold the whole idea:

> A blood test comes back negative, you stop the treatment. The machine is
> broken and gives no result — you do **not** stop the treatment. "No answer" is
> not an answer, and it is very easy to write code where those become the same
> thing, because both are "not a yes."

### Check your work

Eleven lifecycle tests should pass. Then verify the lesson rather than taking it
on trust:

1. **Break it on purpose.** Replace `s.stillInRegion(incoming.TFR)` with a
   direct `region.OverlapsTFR(...)` — you will need to put a `*geo.Region` on
   `lifecycleState` to do it, which is itself the warning sign. The tests will
   still pass, because a single test run never replays with a *different*
   polygon. That is worth seeing: **the unit tests cannot catch this bug.** Only
   a replay against history written by a different build can.
2. **Confirm the activity really runs.** In the test output, look for
   `ActivityType CheckRegion` and `region re-check ... in_region true reason
   stub`. If those lines are absent, your workflow is taking the fail-open path
   and the check is doing nothing.
3. **Count the calls.** `TestWaitSyncIdenticalFingerprint` must show **no**
   `CheckRegion` at all. If it does, the check drifted above the fingerprint
   guard.
4. **Delete the registration line** in `cmd/worker/main.go` and run the suite.
   It still passes — the worker registration is not what the tests use. That is
   the three-places problem from Part 8, and the only protection is remembering
   that the constant has to appear in all three.

---

## Part 10 — Schedules

The poller from Part 8 runs once and stops. Something has to make it run every
five minutes, and the obvious answer is wrong.

### Why not a loop

```go
// don't
func TFRPollerWorkflow(ctx workflow.Context) error {
	for {
		// ... fetch, ensure, reconcile ...
		workflow.Sleep(ctx, 5*time.Minute)
	}
}
```

This polls. Four things are wrong with it.

**1. The history grows forever.** Every iteration appends events to one
execution: a timer started, a timer fired, four activities scheduled, four
completed, a handful of workflow tasks. Call it a dozen events per poll,
conservatively.

Temporal's default limits are roughly 10,000 events to warn and **50,000 to
terminate** — and 10 MB / 50 MB on size. So:

```
12 events × 288 polls/day = ~3,500 events/day
50,000 ÷ 3,500            ≈ 14 days
```

**The loop version of your poller dies in about two weeks.** Not from a bug —
from working correctly for a fortnight. It passes every test, demos perfectly,
and fails on a Tuesday. There is a fix for that *inside* a loop, and it is
Part 11's `ContinueAsNew`; a Schedule sidesteps it entirely, because each poll
is its own short execution that completes and is eventually cleaned up.

**2. The cadence is baked into a deploy.** `5*time.Minute` is compiled into the
worker binary. Changing it means edit, build, deploy, restart — for something
that is not really code at all, but an operational knob like a log level. (It is
not a *replay* hazard: replay matches timers by position, not duration — see
Part 12's [What replay compares](#what-replay-compares). The cost is the deploy
itself.)

**3. One bad poll poisons the run.** In a loop, a hard failure — the FAA
returning 503 past its retry budget — fails the whole workflow and everything
after it stops. With a Schedule, each firing is an independent execution, so
today's failure has no bearing on the one in five minutes. Part 8's `return nil,
err` on a failed fetch is only reasonable *because* it throws away one poll.

**4. You cannot see or steer it.** A loop is opaque. Nobody can ask when it next
runs, skip the next one, pause it during a maintenance window, or re-run last
Tuesday's.

#### The night watchman and the alarm clock

A **loop** is one watchman who never goes home. He checks the building, sits for
five minutes, checks again, forever — and he must write everything down in a
notebook he is never allowed to replace. Page by page it gets heavier until he
collapses.

A **Schedule** is an alarm clock on the wall. Every five minutes it rings, a
fresh watchman walks in, does one round, writes a short note, and leaves.

| | One watchman, never leaves | Alarm clock + fresh watchman |
|---|---|---|
| The notebook | grows until he collapses | each writes a short note and goes |
| "every five minutes" | written on *his hand* — retrain him to change it | set on *the clock* — turn the dial |
| He breaks his leg | nobody is watching any more | next one arrives in five minutes |
| "When's the next round?" | ask him, if he's not busy | look at the clock |

The notebook is event history. "Collapses" is literal: the server terminates the
workflow.

#### The one thing a Schedule costs you

The single watchman could remember things. A fresh watchman every five minutes
remembers nothing.

That is why `TFRPollerWorkflow` takes no arguments, and why its doc comment says
*"the set of running lifecycle workflows is the only state that carries across
polls."* It is also why Part 8's `ReconcileRemovals` reconstructs the expected
set forward from `LifecycleWorkflowID` and lists running workflows, rather than
diffing against a remembered list.

The statelessness is not a limitation you work around. The poller was designed
for it two parts ago.

### The ids

In `contract.go`, beside the others:

```go
// Schedule and poll identities.
//
// The schedule id is not written into workflow history, but it is the handle
// every operator command uses — `temporal schedule describe --schedule-id
// tfr-poller-schedule` — so it is just as much a name you cannot change
// casually. PollerWorkflowID is wire format in the usual sense: it lands in
// WorkflowExecutionStarted.
const (
	PollerScheduleID = "tfr-poller-schedule"
	PollerWorkflowID = "tfr-poll"
)
```

**Temporal appends the firing time to the action's workflow id.** You set
`tfr-poll`; the executions come out as:

```
tfr-poll-2026-11-14T00:45:00Z   ← scheduled, round boundary
tfr-poll-2026-11-14T00:49:36Z   ← manually triggered, the real moment
```

Uniqueness per firing is free, so `WorkflowIDReusePolicy` never comes up here —
the opposite of `EnsureLifecycle` in Part 8, where reusing one stable id per TFR
was the entire point.

Note the suffix uses the **nominal** time, not the jittered actual start. Ids
stay predictable even with jitter on. And a triggered run carries real seconds,
so manual and scheduled runs can never collide. Two manual triggers within the
same second can, though: they get the same id, and only the first starts. Part
11 runs into this.

### cmd/scheduler-setup

```go
// Command scheduler-setup creates, updates, triggers or deletes the Temporal
// Schedule that drives the TFR poller.
//
// It talks only to Temporal. It deliberately does NOT call
// cfg.RequireTelegram(): a tool whose entire job is registering a cron entry
// has no business refusing to run because a bot token is missing.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/config"
)

// main does nothing but report failure. The real work is in run(), because
// os.Exit skips deferred calls — including the c.Close() below.
func main() {
	if err := run(); err != nil {
		slog.Error("scheduler-setup failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	// One flag per Makefile target: `make schedule` (neither flag),
	// `make schedule-trigger`, `make schedule-delete`.
	trigger := flag.Bool("trigger", false,
		"run one poll immediately, outside the normal cadence")
	del := flag.Bool("delete", false,
		"delete the schedule (running polls are unaffected)")
	flag.Parse()

	if *trigger && *del {
		return fmt.Errorf("-trigger and -delete are mutually exclusive")
	}

	cfg, warnings, err := config.Load()
	if err != nil {
		return err
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)
	for _, w := range warnings {
		log.Warn(w)
	}

	// No cfg.RequireTelegram() call. That is the point of the split.

	c, err := client.Dial(client.Options{
		HostPort:  cfg.TemporalHostPort,
		Namespace: cfg.TemporalNamespace,
	})
	if err != nil {
		return fmt.Errorf("dial temporal at %s: %w", cfg.TemporalHostPort, err)
	}
	defer c.Close()

	ctx := context.Background()

	// GetHandle does not call the server and does not check that the schedule
	// exists. It is just a typed reference; the operations on it are what fail
	// if there is nothing there.
	handle := c.ScheduleClient().GetHandle(ctx, activities.PollerScheduleID)

	switch {
	case *del:
		return deleteSchedule(ctx, handle, log)
	case *trigger:
		return triggerSchedule(ctx, handle, log)
	default:
		return createOrUpdate(ctx, c, cfg, log)
	}
}
```

#### Three things you can do to a clock

`createOrUpdate` — **put the clock up, or turn the dial.** If there is no clock,
hang one. If there is, do not throw it away and hang a new one; turn the dial to
the new interval. One function because from your side it is one intention: *make
the wall match what I want.*

`triggerSchedule` — **press the test button.** A watchman walks in right now.
The clock's own timing does not move.

`deleteSchedule` — **take the clock off the wall.** No more rings. Everyone
already inside stays inside.

| You type | Function | Risk if wrong |
|---|---|---|
| `make schedule` | `createOrUpdate` | low — idempotent |
| `make schedule-trigger` | `triggerSchedule` | low — one extra poll |
| `make schedule-delete` | `deleteSchedule` | **high** — polling stops silently |

Three commands rather than one with flags, so the dangerous one is a different
word you have to type on purpose.

#### Why no Telegram token

`config.Load` must not validate credentials that this binary never uses.
[`RequireTelegram`](internal/config/config.go) exists for exactly that:

```go
// RequireTelegram checks the credentials needed to actually post.
//
// This is deliberately separate from Load: not every binary posts. The
// scheduler-setup command only talks to Temporal, and demanding a bot token
// before it will create a schedule would be a pointless obstacle. The worker
// calls this; the scheduler does not.
```

The general rule: **validate a credential where it is used, not where config is
loaded.** A single `Load` that checks everything looks tidy and makes every
binary in the repo depend on every secret. Then an ops task that should be
`make schedule` becomes "first, find the bot token."

Note that the doc comment is only true if the worker actually calls it. Add it
to `cmd/worker/main.go`, right after the warnings loop, or the worker starts
happily with an empty token and fails on its first message instead of at
startup:

```go
	if err := cfg.RequireTelegram(); err != nil {
		return err
	}
```

### Creating the schedule

```go
func createOrUpdate(ctx context.Context, c client.Client, cfg *config.Config, log *slog.Logger) error {
	opts := client.ScheduleOptions{
		ID: activities.PollerScheduleID,

		Spec: client.ScheduleSpec{
			// Fire every POLL_INTERVAL. An interval spec is counted from the
			// Unix epoch, not from whenever this command ran, so re-registering
			// the schedule does not shift the cadence.
			Intervals: []client.ScheduleIntervalSpec{
				{Every: cfg.PollInterval},
			},

			// Spread each firing randomly across this window. Without it a
			// five-minute schedule fires exactly at :00, :05, :10 — the same
			// instant as every other five-minute cron on the internet,
			// including whatever else is pulling the FAA list.
			Jitter: 30 * time.Second,
		},

		// A slow poll delays the next one instead of running alongside it.
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,

		// If the whole fleet was down when firings were due, do not try to make
		// up more than a minute's worth on the way back.
		//
		// A catchup firing does not replay old data — it runs the poller, which
		// fetches the FAA list as it is NOW. So 72 missed firings would be 72
		// IDENTICAL polls in rapid succession, hammering an unauthenticated
		// endpoint to learn exactly what the first one learned.
		//
		// Nothing is lost by dropping them. The poller is stateless and
		// reconstructive: one fresh poll ensures a lifecycle for everything on
		// the current list and reconciles everything that has gone, however
		// long the outage was.
		CatchupWindow: time.Minute,

		Action: &client.ScheduleWorkflowAction{
			ID:        activities.PollerWorkflowID,
			Workflow:  activities.PollerWorkflowType,
			TaskQueue: cfg.TemporalTaskQueue,

			// No Args. TFRPollerWorkflow takes only a workflow.Context — each
			// firing is a fresh execution with nothing handed to it.

			// A poll that cannot finish inside its own cadence is not worth
			// finishing. Without this, one wedged poll would block every future
			// firing forever, because SKIP politely waits for it.
			WorkflowExecutionTimeout: cfg.PollInterval,
		},
	}
```

`enumspb` is the conventional alias for `go.temporal.io/api/enums/v1`. Overlap
policies are protobuf enums from the API package rather than Go constants in the
SDK, which is why they are `SCREAMING_SNAKE_CASE` in otherwise idiomatic Go.

#### The four knobs

**`Overlap: SKIP`** is the important one, and the default is the dangerous one:

| Policy | When a poll is still running |
|---|---|
| `SKIP` | the new firing is dropped |
| `BUFFER_ONE` | one firing is held and runs after |
| `CANCEL_OTHER` | the running poll is cancelled, the new one starts |
| `ALLOW_ALL` | both run concurrently |

`ALLOW_ALL` is what you get by thinking of a Schedule as "just a cron." Two
concurrent polls double-fetch the FAA list and both `SignalWithStartWorkflow`
the same lifecycle workflows — survivable, because Part 8 made that idempotent,
but pure waste against an unauthenticated public endpoint.

**`Jitter`** is politeness and self-interest at once. Note what it does *not*
do: it cannot stop your own polls colliding, because you only have one poller.
That is `SKIP`'s job. Jitter is about the far end — cron schedules cluster on
round numbers, so at 13:05:00 the FAA gets a crowd and at 13:05:30 it is quiet.
Landing somewhere random in a 30-second window means you are less likely to be
queued behind everyone else, and you contribute less to the spike you would
otherwise suffer from. For a single poller the benefit is real but small; it
becomes load-bearing when *you* are the one with a thousand schedules.

**`CatchupWindow`** answers "the fleet was down six hours; now what?" — see the
comment above. Dropping the backlog loses nothing. (A TFR that appeared *and*
disappeared entirely inside the outage is never announced, but no catchup
setting helps that: catchup firings fetch current data too, and that TFR is not
on the current list.)

**`WorkflowExecutionTimeout`** is the subtle one, and a genuine tension rather
than an obvious setting. `SKIP` means a long poll *delays* the next. Consider
the worst case with the Part 8 poller: twelve matching TFRs, every
`EnsureLifecycle` failing, each burning its full two-minute
`ScheduleToCloseTimeout`, sequentially in the loop.

```
12 × 2 minutes = 24 minutes
```

One poll occupying nearly five firings' worth of time. With the timeout it is
terminated at five minutes and the next firing runs with fresh data instead. The
cost is that a legitimately slow poll gets killed mid-way — acceptable, because
the lifecycles it already ensured are durable and the next poll re-ensures the
rest. But it is a decision, and it is why you may one day see a poller
`WORKFLOW_EXECUTION_TIMED_OUT` rather than failed.

In anger, the counter to watch is `ActionCounts.SkippedOverlap`. If it starts
climbing, polls are running past their cadence and this timeout is about to
start firing.

### Create-or-update

```go
	_, err := c.ScheduleClient().Create(ctx, opts)
	if err == nil {
		log.Info("schedule created",
			"schedule_id", activities.PollerScheduleID,
			// .String(), because slog's JSON handler encodes a time.Duration
			// as raw nanoseconds: 300000000000 rather than "5m0s".
			"interval", cfg.PollInterval.String(),
			"task_queue", cfg.TemporalTaskQueue)
		return nil
	}

	// Anything other than "one is already registered" is a real failure.
	if !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create schedule %s: %w", activities.PollerScheduleID, err)
	}

	// It exists. Bring it in line with the current config rather than failing,
	// so `make schedule` is safe to re-run after changing POLL_INTERVAL.
	handle := c.ScheduleClient().GetHandle(ctx, activities.PollerScheduleID)

	err = handle.Update(ctx, client.ScheduleUpdateOptions{
		// DoUpdate is read-modify-write, run by the SDK against the schedule's
		// current state. The server rejects the write if the schedule changed
		// underneath, so two operators running this at once cannot interleave.
		DoUpdate: func(in client.ScheduleUpdateInput) (*client.ScheduleUpdate, error) {
			// Start from what is actually on the server, so anything this tool
			// does not manage is carried across untouched.
			sched := in.Description.Schedule

			sched.Spec = &opts.Spec
			sched.Action = opts.Action

			if sched.Policy == nil {
				sched.Policy = &client.SchedulePolicies{}
			}
			sched.Policy.Overlap = opts.Overlap
			sched.Policy.CatchupWindow = opts.CatchupWindow

			// Deliberately NOT touching sched.State.Paused. If an operator
			// paused this schedule during an FAA outage, re-running
			// `make schedule` must not quietly start it polling again.

			return &client.ScheduleUpdate{Schedule: &sched}, nil
		},
	})
	if err != nil {
		return fmt.Errorf("update schedule %s: %w", activities.PollerScheduleID, err)
	}

	log.Info("schedule updated",
		"schedule_id", activities.PollerScheduleID,
		"interval", cfg.PollInterval.String(),
		"task_queue", cfg.TemporalTaskQueue)

	return nil
}
```

#### Try, then handle the error — not look, then decide

The obvious way to write this is wrong in a way you have already met:

```go
// don't
desc, err := handle.Describe(ctx)
if err != nil {
	c.ScheduleClient().Create(ctx, opts)   // probably doesn't exist
} else {
	handle.Update(ctx, ...)
}
```

That is **check-then-act** — the same shape `SignalWithStartWorkflow` replaced in
Part 8. Between your `Describe` and your `Create`, someone else can create the
schedule, so you need the error handling anyway, and the `Describe` bought you
nothing but a round trip and a wrong mental model.

The server is the only thing that can answer "does this id exist" *and act on the
answer* in one step. So ask it to create, and read its answer.

Which makes `ErrScheduleAlreadyRunning` a normal control-flow value here, not an
error condition.

#### Three details

**`errors.Is`, not `==`.** The SDK may wrap the sentinel.

**It lives in `temporal`, not `client`.** This one will cost you a confused
minute: `client` holds connection and options types, `temporal` holds errors and
retry policy. `temporal.ErrScheduleAlreadyRunning`, same package you already
import for `temporal.RetryPolicy`.

**Start from `in.Description.Schedule`.** `DoUpdate` hands you current server
state and you return the new state. Build a `Schedule{}` from scratch and you
silently blank every field this tool does not set — notes, search attributes,
remaining-action limits. Copy, then overwrite the three things you own.

**`Paused` is left alone, on purpose.** This is the one that bites in
production. An operator pauses the schedule because the FAA is returning 503s and
the logs are unreadable. Someone later runs `make schedule` after bumping
`POLL_INTERVAL`. If the update reset `Paused`, polling silently resumes in the
middle of whatever caused the pause, and nobody connects the two.

And `--reason` is stored in the schedule's *notes* field — `sched.State.Note` —
so `State` holds both the pause flag and the explanation of why. Clobbering it
loses the record along with the pause.

The rule: **a setup tool reconciles configuration, not operational state.**
Interval, overlap, task queue are config. Paused, and why, belong to whoever is
on call.

(There is also `client.ErrSkipScheduleUpdate`: return it from `DoUpdate` and the
SDK abandons the write. Useful if you wanted to compare and only write on a real
difference; not worth it here, since an identical update is harmless.)

### Trigger and delete

```go
// triggerSchedule runs one poll immediately, without waiting for the next
// firing and without shifting the cadence — the schedule's own timing is
// untouched.
func triggerSchedule(ctx context.Context, handle client.ScheduleHandle, log *slog.Logger) error {
	err := handle.Trigger(ctx, client.ScheduleTriggerOptions{
		// ALLOW_ALL, deliberately NOT the schedule's own SKIP.
		//
		// A manual trigger is a person at a terminal asking for a poll now.
		// Honouring SKIP would mean the command silently does nothing whenever
		// a scheduled poll happens to be running, which reads as "the tool is
		// broken" rather than "the tool politely declined".
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_ALLOW_ALL,
	})
	if err != nil {
		return fmt.Errorf("trigger schedule %s: %w", activities.PollerScheduleID, err)
	}

	log.Info("poll triggered",
		"schedule_id", activities.PollerScheduleID,
		"note", "watch the worker log, or `temporal workflow list`")

	return nil
}

// deleteSchedule removes the schedule.
//
// This stops future polls. It does NOT touch anything already running: not the
// poll in flight, and not the lifecycle workflows previous polls started. Those
// keep waiting on their own timers, and simply stop receiving sync and removal
// signals.
func deleteSchedule(ctx context.Context, handle client.ScheduleHandle, log *slog.Logger) error {
	if err := handle.Delete(ctx); err != nil {
		return fmt.Errorf("delete schedule %s: %w", activities.PollerScheduleID, err)
	}

	log.Warn("schedule deleted; nothing will poll until it is recreated",
		"schedule_id", activities.PollerScheduleID,
		"note", "existing lifecycle workflows keep running, unsignalled")

	return nil
}
```

The trigger's overlap policy goes the *opposite* way from the schedule's, and
that is the judgement call in this piece. Automated firings should defer: nobody
is watching and a dropped firing costs five minutes. A manual trigger is the
reverse — somebody is watching, and a silent no-op is worse than a redundant
poll. The cost is one genuinely concurrent poll, which Part 8's idempotency
absorbs.

#### What -delete leaves behind

Deleting removes **the alarm clock**. Every watchman already in the building
stays there.

Concretely: eight lifecycle workflows tracking eight TFRs, still running, still
holding their timers. What they no longer get is `tfr-sync` and `tfr-removed`,
because nothing is polling to send them. So:

- a TFR with an end time still posts "TFR ended" when its timer fires — correct
  by luck
- a TFR **withdrawn** from the FAA list is never noticed: no "cancelled", ever
- a TFR with **no end time** — your wildfires — waits forever

`-delete` is not "turn the service off." It is "turn off the part that notices
change," leaving a service that still talks but can only be right by accident.

**Pause is usually what you want:**

```
temporal schedule toggle --schedule-id tfr-poller-schedule --pause --reason "FAA 503s"
temporal schedule toggle --schedule-id tfr-poller-schedule --unpause
```

Same effect on polling, but reversible, visible in `describe`, carries a reason
— and survives `make schedule`, because the update deliberately does not reset
`Paused`. Reach for `-delete` when tearing down a dev environment; reach for
pause when something is wrong in production.

### Run it for real

Three terminals.

```
temporal server start-dev                 # UI on :8233, note the Schedules tab
make dry-run FILTER_MODE=state            # worker; stays running until Ctrl-C
make schedule
```

`make dry-run` blocks until you interrupt it. After two startup lines it goes
**silent**, which is correct — it is just listening on the task queue. One
wrinkle: `main()` logs a failure but does not `os.Exit(1)`, so a worker that
failed to start exits with status **0** and looks like a clean shutdown. Read the
last line, not the exit code.

Then describe what you built:

```
temporal schedule describe --schedule-id tfr-poller-schedule
```

```
  ScheduleId        tfr-poller-schedule
  Action            {"ID":"tfr-poll","Workflow":"TFRPollerWorkflow","Args":[],...}
  Spec              [{"every":"5m 0s"}]
  Jitter            30s
  OverlapPolicy     Skip
  CatchupWindow     1m 0s
  Paused            false
  NextRunTime       5 minutes from now
  LastRunTime       12 seconds ago
  RunningWorkflows  []
  CreatedAt         1 minute ago
  LastUpdateAt      56 seconds ago
  ActionCounts      {"Total":1,"MissedCatchupWindow":0,"SkippedOverlap":0}
```

Things to read off that:

- **`Args: []`** confirms the poller really does receive nothing.
- **`NextRunTime`** is the thing no `for { sleep }` loop could ever tell you.
- **`LastRunTime 12 seconds ago` with `ActionCounts.Total: 1`** — it already
  polled, unprompted. Interval specs are epoch-aligned, so the first firing
  lands on the next five-minute boundary after creation, not five minutes after
  it.
- **`LastUpdateAt` earlier than `CreatedAt`** means a second `make schedule` took
  the `ErrScheduleAlreadyRunning` → `Update` path. If `Create` had errored out,
  the two would be equal.

#### Change the interval with no deploy

```
make schedule POLL_INTERVAL=10m
```

Note where the variable goes: **after the target**, not before `make`. This is a
real trap in this repo. The Makefile does `include .env` + `export`, and in GNU
make an `include`d file is a set of *makefile assignments* — which **beat** the
environment. So `POLL_INTERVAL=10m make schedule` is silently ignored for any
variable `.env` also defines. A make command-line variable outranks both.

(`FILTER_MODE=state make dry-run` worked here only because `.env` happened not
to set `FILTER_MODE`. By Part 11 it did, and the variable was silently ignored —
so it goes after the target too: `make dry-run FILTER_MODE=state`.)

Describe again and `Spec` reads `every 10m 0s`, with **no worker restart and no
rebuild**. That single command is the whole argument for Part 10.

#### Prove the pause survives

The only check here that can still fail:

```
temporal schedule toggle --schedule-id tfr-poller-schedule --pause --reason "testing"
make schedule
temporal schedule describe --schedule-id tfr-poller-schedule
```

```
  Notes             testing
  Paused            true
  LastUpdateAt      now
```

`LastUpdateAt now` proves `DoUpdate` ran; `Paused` and `Notes` both came through
untouched. If `Paused` comes back `false`, `DoUpdate` is clobbering
`sched.State`.

(A paused schedule still *shows* a `NextRunTime`. That is the nominal timeline,
not a promise — watch `ActionCounts.Total` stay put through it.)

#### Trigger, and watch the ids

```
temporal schedule toggle --schedule-id tfr-poller-schedule --unpause
make schedule-trigger
temporal workflow list
```

```
   Status             WorkflowId                    Type            StartTime
  Running    tfr-poll-2026-11-14T00:49:36Z  TFRPollerWorkflow     now
  Running    tfr-6_7136                     TFRLifecycleWorkflow  4 minutes ago
  Completed  tfr-poll-2026-11-14T00:45:00Z  TFRPollerWorkflow     4 minutes ago
```

The scheduled run sits on a clean five-minute mark; the triggered one carries
real seconds. Both are UTC.

And `tfr-6_7136` is the payoff: a real NOTAM, picked up by the `00:45:00Z`
firing that happened with no input from you. Schedule → poller →
`EnsureLifecycle` → a lifecycle workflow now sitting in `wait()` on its timers.

#### Delete, and see what stays

```
make schedule-delete
temporal workflow list
```

```
  Running    tfr-6_7136                     TFRLifecycleWorkflow  4 minutes ago
  Completed  tfr-poll-2026-11-14T00:49:36Z  TFRPollerWorkflow     23 seconds ago
  Completed  tfr-poll-2026-11-14T00:45:00Z  TFRPollerWorkflow     4 minutes ago
```

The lifecycle workflow is still running. The clock is gone; the watchmen are not.
For a dev environment, clear them out:

```
temporal workflow terminate --query 'WorkflowType="TFRLifecycleWorkflow"' --reason "dev cleanup"
```

### Check your work

1. `make schedule` twice in a row logs **created** then **updated**. If the
   second one errors, `errors.Is` is not matching —
   check you used `temporal.ErrScheduleAlreadyRunning` and not the `client`
   package.
2. `make schedule POLL_INTERVAL=10m` changes `Spec`. If it does not, you put the
   variable before `make` instead of after the target.
3. Pause, then `make schedule`: `Paused` stays `true` and `Notes` survives.
4. Durations in your own logs read `"5m0s"`, not `300000000000`. `slog`'s JSON
   handler encodes a `time.Duration` as nanoseconds, so log
   `cfg.PollInterval.String()`.
5. After `make schedule-delete`, lifecycle workflows are still `Running`. If
   they vanished, you deleted more than the schedule.

---

## Part 11 — ContinueAsNew

Part 10 solved the poller's history problem by not having one: every poll is its
own short execution. The lifecycle workflow cannot take the same way out. Its
whole job is to stay open for the life of a TFR and remember what it has said —
and some TFRs live for months.

### Why the lifecycle workflow

Every poll sends a `tfr-sync` to every tracked TFR, whether or not anything
changed. A sync that changes nothing still writes about four events:

```
WorkflowExecutionSignaled    the sync arrives
WorkflowTaskScheduled
WorkflowTaskStarted          wait() reads it; the fingerprint matches
WorkflowTaskCompleted
```

Two more — `TimerCanceled`, `TimerStarted` — when the TFR has an end time,
because `wait()` releases its timer and the loop arms a fresh one.

A wildfire with no end time, at the five-minute poll floor:

```
4 events × 288 polls/day ≈ 1,150 events/day
51,200 ÷ 1,150           ≈ 44 days
```

At 51,200 events the server **terminates** the workflow. No ENDED, no
CANCELLED: the updates just stop, on a fire that is still burning. Size is capped
too, at 50 MB, and every sync carries the whole TFR snapshot, shapes and all — so
the byte limit may well arrive first.

Well short of the cap, a long history still costs. A worker restart replays every
event before the workflow can do anything at all.

#### The fresh notebook

Part 9's assistant with amnesia rereads the diary from page one every time they
wake. A wildfire knocks on their door every five minutes — *"still here, nothing
changed"* — and every knock goes in the diary.

ContinueAsNew is: close the thick diary, open a new one, and write on page one

> Tracking TFR 6/5408. The announcement is message 812. Already posted: new,
> active, updated:1, updated:2. Current shape and times: … Amendments so far: 2.

— then carry on as if nothing happened.

```
workflow id: tfr-6_5408   (never changes)

run 1:  [start][announce][sync][sync] ... [sync]   → ContinueAsNew(note)
run 2:  [start(note)][sync][sync] ... [sync]       → ContinueAsNew(note)
run 3:  [start(note)][sync] ... [removed][CANCELLED posted]   → done
```

Mechanically, `ContinueAsNew` **atomically** completes the current run and
starts a new one with the **same workflow id**, a new run id, and an empty
history. The only thing the new run knows is its input.

#### The old notebooks

Closed runs — `ContinuedAsNew` ones included — are kept until the namespace's
retention period runs out, counted from when each one closed, and are then
deleted. They cost no compute: a worker only ever replays the *current* run. And
the poller never mistakes them for live TFRs, because `runningLifecycleIDs`
filters on `ExecutionStatus = "Running"`.

```
temporal workflow list --query 'WorkflowId = "tfr-6_5408"'
temporal operator namespace describe -n default      # look for the retention line
```

On `temporal server start-dev` without `--db-filename` none of this matters: the
server is in memory, and a restart wipes every run anyway.

### Sorting the state

The new run knows only what is on the note, so every field of `lifecycleState`
needs a decision. Two questions, in this order:

1. **Can the new run get it from Temporal without being told?** Then it is
   **rebuilt**.
2. Otherwise: **is it about the wildfire, or about the notebook?** About the
   wildfire — the TFR's story so far — it is **carried**. About the notebook —
   this run's history — it **resets**.

| Rebuilt | Carried (goes on the note) | Reset |
|---|---|---|
| `ctx`, `actx`, `log` | `notamID` | `syncCount` (new) |
| `workflowID` | `snapshot` — the **current** one | |
| `removedCh`, `syncCh` — but empty them first | `rootMessageID` | |
| | `postedSteps` | |
| | `amendments` | |

Two of these are easy to get wrong.

**`workflowID` is rebuilt, not carried.** It *is* about the wildfire, but
ContinueAsNew keeps the workflow id, so `GetInfo(ctx).WorkflowExecution.ID`
returns the same string in every run without being told. The run id is the one
that changes on every hand-over — which is why idempotency keys are built from
the workflow id. Part 8's bug, where `workflowID` held `.RunID`, was harmless
with one run per TFR. Here it would have given every key a new prefix at every
hand-over, and the duplicate check would have stopped recognising anything.

**The channels are rebuilt, but their contents are not.** `GetSignalChannel`
gives the new run a fresh mailbox, and signals sent to the workflow id land in
whichever run is current. But a signal that has *arrived* and not been *read*
stays behind in the old run's history. That is a bug to prevent, not a reset to
want — see [The gate](#the-gate).

`ctx`, `actx` and the channels could not be carried even if you tried. The note
crosses as JSON, and a `workflow.Context` is a live object.

### The counter bug

Carried and Reset can both hold an `int` that only goes up. Nothing in the type
says which bucket it belongs in.

Since Part 7 every message has a name — its post key — and `post()` refuses to
send a name it has sent before. Updates get their names from a counter:
`updated:1`, `updated:2`. So two fields work as a pair:

- `amendments` **produces** the keys, in `postKey`.
- `postedSteps` **remembers** which keys were used, in `post`.

Carry the map but reset the counter, and the next real amendment is named
`updated:1` again. `updated:1` is already in `postedSteps`, so `post()` takes it
for a repeat:

```go
if id, ok := s.postedSteps[key]; ok {
	s.log.Debug("step already posted; skipping", ...) // Debug: invisible by default
	return id, nil                                     // success, with the OLD message id
}
```

No error, no failed activity — no activity at all. The workflow even updates its
snapshot correctly. The only symptom is a Telegram message that never arrives,
and nobody notices a message that never arrives. It gets worse with every
hand-over, too: run 2 swallows the first two amendments, run 3 the first three.

#### The camera and the memory card

You copy photos from your camera into a folder with "skip any file whose name
already exists", so you never get duplicates. Then you put a new memory card in,
and the camera starts numbering at `IMG_0001` again. The new photos have last
month's names, and the copy skips them as already there. Nothing tells you.

| Camera | Workflow |
|---|---|
| the folder | `postedSteps` |
| the camera's numbering | `amendments` |
| a new memory card | ContinueAsNew |

**If you carry the list, carry the counter.** Resetting a counter makes new
things reuse old names, and anything that de-duplicates by name will drop them.
When you are unsure which bucket a counter belongs in, ask: *if this restarted
from zero, would anything new get confused with something that already
happened?* If yes, carry it.

### The note

ContinueAsNew calls `TFRLifecycleWorkflow` again with a fresh `LifecycleInput`,
so the note *is* `LifecycleInput`. It now has two callers — the poller starting a
first run, and the workflow starting a continued one — and it needs to say which.

#### The passport form

A passport application has a box marked *"Previous passport number (renewals
only)"*. A first-time applicant leaves it blank; a renewal fills it in. Whether
it is filled in *is* the answer to "which kind of application is this?" — no
separate yes/no question needed.

In `contract.go`, replacing the old `LifecycleInput`:

```go
// LifecycleInput is what a lifecycle workflow is started with. It crosses the
// boundary as JSON, so it lives here beside the names.
//
// It has two callers:
//
//   - The poller starts a FIRST run through SignalWithStart, and leaves
//     Continued nil.
//   - The workflow starts a CONTINUED run of itself through ContinueAsNew, and
//     fills Continued in.
//
// Whether Continued is nil is how a run tells which kind it is.
type LifecycleInput struct {
	NotamID string `json:"notam_id"`

	// Snapshot is the TFR as this run should start out believing it to be.
	//
	// On a first run that is the poller's view. On a continued run it is the
	// previous run's CURRENT snapshot, with every amendment applied, not the one
	// that run was started with. Carrying the original would quietly roll the
	// TFR back to how it looked when it was first announced.
	Snapshot TFRSnapshot `json:"snapshot"`

	// Continued is the TFR's story so far. Present only when this run was
	// started by ContinueAsNew; nil on a first run.
	Continued *ContinuedState `json:"continued,omitempty"`
}

// ContinuedState is everything about the TFR's life that a new run cannot work
// out for itself: page one of a fresh history.
//
// The test for adding a field here: is it about the TFR, or about this run's
// history? About the TFR, carry it. About the history, leave it out so it
// resets. syncCount is deliberately absent: it measures one run's history, so
// the new run must start it at zero.
type ContinuedState struct {
	// RootMessageID is the announcement's Telegram message id. Every follow-up
	// replies to it; without it the thread breaks.
	RootMessageID int64 `json:"root_message_id"`

	// PostedSteps maps each post key already sent to the message id it
	// produced. It is the duplicate check's memory.
	PostedSteps map[string]int64 `json:"posted_steps"`

	// Amendments numbers the StepUpdated post keys, and must travel WITH
	// PostedSteps. Carry the map but reset this, and the next amendment is
	// named "updated:1" again, found already posted, and silently dropped.
	Amendments int `json:"amendments"`
}
```

- **`*ContinuedState` is a pointer** because a pointer can be `nil` — the blank
  box. A struct value is always there, just full of zeros.
- **`Snapshot` stays where it was**, but now means *"what this run should start
  out believing"*: the poller's view on a first run, the latest amended one on a
  continued run. One snapshot on the note, so there is never a question of which
  one is true.
- **`syncCount` is deliberately absent, and the comment says so.** A field that
  is not there is exactly the one someone will be tempted to add later.

#### Is it safe for runs already in flight?

`LifecycleInput` is wire format. It is written into every run's
`WorkflowExecutionStarted` as JSON, and replay decodes that JSON into whatever the
struct looks like *today*. So:

1. **Runs started before the change** have no `"continued"` key. It decodes to
   `nil` — a first run, which they are. ✅
2. **First runs started after it** leave `Continued` nil, and `omitempty` keeps
   their JSON byte-for-byte what it was before the field existed. ✅
3. **An old worker given a continued run** — two versions running at once,
   during a rolling deploy — silently ignores the key it does not know, takes the
   renewal for a first application, and announces again. ⚠️ With a fleet the rule
   is **readers before writers**: ship the code that understands `Continued`
   before the code that writes it.

The change in `Snapshot`'s meaning is safe for the same reason as case 2: on a
first run, the old meaning and the new one are the same thing.

**Adding an optional field is safe. Renaming a field, removing one, or changing
its type or meaning is not.** And what is stored is the JSON key from the tag,
not the Go name. Rename `Amendments` to `UpdateCount` and nothing happens; change
`json:"amendments"` and every old note decodes its counter as zero — the counter
bug again, arriving through a rename.

### Resuming where the last run stopped

ContinueAsNew starts the new run from the **top** of the workflow function.
Without a change, run 2 would begin at step 1 and announce a fire that has been
burning for six weeks.

The fix has two halves. First, step 3 — the wait-for-the-end loop — moves out of
`TFRLifecycleWorkflow` into a method of its own, `track()`, so both kinds of run
can reach it, and `TFRLifecycleWorkflow` now ends with `return s.track()`. That
move is replay-safe: replay compares the *order of commands*, not which Go
function issued them.

Second, a branch directly after the `s := &lifecycleState{…}` block, before
step 1:

```go
	// --- 0. A continued run picks up where the last one left off ----------
	//
	// ContinueAsNew calls this function again from the top. A filled-in
	// Continued means the announcement and the start are already behind us:
	// restore the story so far and go straight back to waiting.
	if in.Continued != nil {
		// Step 1: the thread root, so follow-ups still reply to the
		// announcement.
		s.rootMessageID = in.Continued.RootMessageID

		// Step 2: the amendment counter. It must arrive together with
		// postedSteps below, or the next update reuses an old key and is
		// silently dropped (the camera that restarts at IMG_0001).
		s.amendments = in.Continued.Amendments

		// Step 3: the record of what has been sent. Copied INTO the map the
		// constructor already made, rather than adopting the decoded one: if
		// the note's posted_steps was missing or null, the decoded map is nil,
		// and post() writing to a nil map would panic. Ranging over a nil map
		// is safe and simply does nothing.
		for key, messageID := range in.Continued.PostedSteps {
			s.postedSteps[key] = messageID
		}

		// Step 4: one line in the log, so a live run shows the hand-over.
		s.log.Info("continued from a previous run",
			"notam_id", s.notamID,
			"root_message_id", s.rootMessageID,
			"amendments", s.amendments,
			"posted_steps", len(s.postedSteps))

		// Step 5: straight to step 3. Steps 1 and 2 never run again.
		return s.track()
	}
```

- **`snapshot`, `notamID` and `workflowID` need no line.** The constructor just
  above already sets them, and on a continued run `in.Snapshot` *is* the current
  snapshot — the change of meaning in [The note](#the-note), paying off.
- **Ranging over a map is normally a replay red flag**, because Go visits the
  entries in a random order. Here the loop only fills another map; no command
  depends on the order, so replay sees the same commands every time.

There is only one resume point because runs only ever continue from inside
`track()` — the gate below lives there and nowhere else.

#### Why not just fall through?

Restore the state at the top and let steps 1 and 2 run, and it *mostly* works:
`post(StepNew)` finds `new` in the carried `postedSteps` and skips. But it works
only because of the duplicate check, not because the code says what it means:

- the `announced TFR` log line is written again at every hand-over, and is false;
- an amendment that moved the start time into the future would send run 2 back
  into the start-wait, which ignores `syncCh` (the WAIT 1 entry in `TODO.md`);
- any future bug in the duplicate check would surface as a duplicate
  announcement in your channel.

One `if` makes the code say exactly what happens.

### The gate

When to hand over, and how. The rule of thumb: **switch notebooks between
chores, with the doormat empty** — not halfway through posting a message, and
not with unread letters lying on the mat, which would be left behind with the
old notebook.

```
every pass of the track() loop:

  notebook thick enough?   (syncCount ≥ limit  OR  server suggests)
  ├─ no  → wait() as usual
  └─ yes → doormat empty?  (both mailboxes empty)
           ├─ no  → wait() as usual (it handles the letter at once), ask again next pass
           └─ yes → write the note, return ContinueAsNewError
```

#### Counting syncs

The limit, after the `waitResult` constants:

```go
// continueAsNewAfterSyncs is how many sync signals one run may receive before
// it hands over to a fresh run with ContinueAsNew.
//
// It counts syncs rather than time, because syncs are what fill the history:
// every poll sends one to every tracked TFR whether or not anything changed.
// An unchanged sync costs about 4 events (signal received, workflow task
// scheduled, started, completed), or about 6 when an end-time timer has to be
// cancelled and re-armed. So 500 syncs is roughly 2,000-3,000 events: well
// under the server's 10,240-event warning and far from its 51,200 limit. At
// the 5-minute poll floor, that is one hand-over every 1.7 days or so.
//
// It is not the only trigger. The server's own suggestion also counts,
// because the server measures history in bytes, which a count of signals
// cannot see.
const continueAsNewAfterSyncs = 500
```

The counter, in `lifecycleState` directly below `amendments`, so the two sit
side by side:

```go
	// syncCount is how many sync signals THIS RUN has received. It measures
	// the notebook, not the wildfire: it decides when this run's history is
	// long enough to hand over, so every new run must start it at zero.
	//
	// Deliberately NOT carried by ContinueAsNew, unlike amendments just above.
	// Both are ints that only go up. They belong in different buckets because
	// of what they mean, not how they look.
	syncCount int
```

And the increment, as the first line of the `case gotSync:` in `wait()`'s
`switch` — the one after `sel.Select`:

```go
	case gotSync:
		// Count every sync, changed or not. The unchanged ones are the ones
		// that pile up in history, so they must count toward the hand-over.
		s.syncCount++
```

**It must come before the fingerprint check.** That check returns early for
every sync that carries no change, which is nearly all of them. Put the
increment below it and the counter counts only real amendments — a few a month —
while the history quietly fills to its limit.

Counting syncs rather than time has a second benefit: the limit tracks history
size whatever `POLL_INTERVAL` is. At a 15-minute poll the hand-overs come less
often, which is right, because the history fills more slowly.

#### readyToContinue

Below `track()`:

```go
// readyToContinue reports whether this run should hand over to a fresh one
// now. Both questions must be answered yes:
//
//  1. Is the notebook thick enough? Either this run has received
//     continueAsNewAfterSyncs sync signals, or the server suggests it. The
//     server's hint matters because it measures history in bytes, and every
//     sync carries a whole TFR snapshot.
//
//  2. Is the doormat empty? A signal that has arrived but not been read is
//     lost when the run ends: it stays behind in this run's history. So with
//     anything waiting, the answer is "not yet". The caller goes round once
//     more, wait() handles the signal straight away, and we ask again.
//
// Every input is replay-safe. syncCount is rebuilt from the signals in
// history. The server's hint is read from the WorkflowTaskStarted event. The
// mailbox lengths depend only on which signals history says have arrived.
func (s *lifecycleState) readyToContinue() bool {
	// Question 1: is the notebook thick enough?
	reachedLimit := s.syncCount >= continueAsNewAfterSyncs
	serverSuggests := workflow.GetInfo(s.ctx).GetContinueAsNewSuggested()

	if !reachedLimit && !serverSuggests {
		return false
	}

	// Question 2: is the doormat empty?
	waitingSyncs := s.syncCh.Len()
	waitingRemovals := s.removedCh.Len()

	if waitingSyncs > 0 || waitingRemovals > 0 {
		s.log.Info("ready to continue, but signals are waiting; handling them first",
			"notam_id", s.notamID,
			"waiting_syncs", waitingSyncs,
			"waiting_removals", waitingRemovals)
		return false
	}

	return true
}
```

There are two triggers because they see different things. The count is
predictable and easy to test. `GetContinueAsNewSuggested()` is the server's own
view, which includes bytes. And the hint is replay-safe: the SDK reads it from
the `WorkflowTaskStarted` event, so a replay sees exactly the answer the
original run saw.

**Why not empty the mailboxes right here?** With `ReceiveAsync` you could — and
this method would then have to repeat everything `wait()` does with a signal:
the fingerprint check, the region check, the update, the removal. Going round the
loop once more reuses `wait()`, which returns straight away because the signal is
already waiting. Nothing is written twice.

**And a signal that arrives just after the check?** The check and the hand-over
happen in one workflow task — one slice of work that nothing can interrupt. If a
signal reaches the server while that task is completing, the server refuses to
close the run, because there are events the code has not been shown. The worker
gets a fresh task including the signal, the code replays, `Len()` now says 1,
and the gate says not yet. The race is covered on the server's side.

When a run *does* end with signals unread, the SDK only logs a warning —
`"Workflow has unhandled signals"` — and they are gone. That is what the doormat
check is for.

#### The hand-over

Below `readyToContinue`:

```go
// continueAsNew ends this run and starts a fresh one under the same workflow
// id, with the TFR's story so far as the new run's input.
//
// The note is built from the CURRENT state, never from this run's own input:
// the snapshot may have been amended since this run started, and postedSteps
// and amendments have grown. Anything about the notebook rather than the
// wildfire, above all syncCount, is left off so that it resets.
//
// Returning the error is the hand-over. Temporal records it as this run's
// ending, then starts the next run with the note.
func (s *lifecycleState) continueAsNew() error {
	// Step 1: write the note: page one of the new notebook.
	note := activities.LifecycleInput{
		NotamID: s.notamID,

		// The CURRENT snapshot, with every amendment applied. Passing the
		// snapshot this run started with would roll the TFR back.
		Snapshot: s.snapshot,

		// Filled in, so the new run takes the continued-run branch at the
		// top of TFRLifecycleWorkflow and goes straight to track().
		Continued: &activities.ContinuedState{
			RootMessageID: s.rootMessageID,
			PostedSteps:   s.postedSteps,
			Amendments:    s.amendments, // travels WITH PostedSteps
		},
	}

	// Step 2: one line in the log, so a live run shows why it handed over.
	s.log.Info("continuing as new",
		"notam_id", s.notamID,
		"syncs_this_run", s.syncCount,
		"history_length", workflow.GetInfo(s.ctx).GetCurrentHistoryLength(),
		"amendments", s.amendments,
		"posted_steps", len(s.postedSteps))

	// Step 3: hand over. The workflow type is the registered NAME, the same
	// wire-format string the poller starts it with, rather than the Go
	// function, so both kinds of run are unmistakably the same workflow type.
	return workflow.NewContinueAsNewError(s.ctx,
		activities.LifecycleWorkflowType, note)
}
```

And the gate is asked at the top of `track()`'s loop, before the deadline is
computed:

```go
func (s *lifecycleState) track() error {
	for {
		// Step 0: hand over to a fresh run if this one's history is long
		// enough. Asked here, at the top of the loop, because this is the one
		// quiet point (no post in flight, no timer armed), and it is exactly
		// where a continued run picks up.
		if s.readyToContinue() {
			return s.continueAsNew()
		}

		// Recompute from the CURRENT snapshot on every pass. This one line is
		// what makes an amendment take effect: a zero deadline means "arm no
		// timer", a real one means "arm a timer from this moment".
		var deadline time.Time
```

`track()`'s doc comment gains one more return value: *"or a ContinueAsNewError
when this run hands over to a fresh one."*

- **Passing `s.postedSteps` straight in is safe.** `NewContinueAsNewError`
  encodes its arguments the moment it is called, so nothing that happens to the
  map afterwards can change the note. And `encoding/json` writes map keys in
  sorted order, so the note's bytes come out the same every time.
- **The error travels back up unwrapped**, through `track()` and out of
  `TFRLifecycleWorkflow`. The SDK finds it with `errors.As`, so wrapping it with
  `%w` would survive, but there is no reason to.

### Runs already in flight

This is Part 9's trap again, from a different direction. There, the code read
worker-local state. Here, **the code itself changed**.

When the worker restarts with this code, every running lifecycle workflow is
replayed from page one under the new rules. A TFR that had been tracked for a
week before the deploy has some 2,000 syncs in its history. Replay counts along,
reaches 500, and the new checklist says *switch notebooks here* — at a point
where the diary says the assistant carried on waiting. The assistant freezes.

That is a non-determinism error, and with Go's default `WorkflowPanicPolicy`
the workflow does not fail: it gets **stuck**, retrying a workflow task that can
never succeed, posting nothing and never ending.

| Run | Safe? |
|---|---|
| Started **after** the deploy | ✅ always — every input to the gate comes from its own history |
| Started before, fewer than 500 syncs so far | ✅ the limit is never reached at an old point |
| Started before, **500 or more** syncs | ❌ |
| Started before, with the server's hint already `true` somewhere in its history | ❌ the hint is read from old events, and they say "suggested" |

**Raising** the limit later is safe for runs in flight — the higher limit is
never reached at a point where an old run carried on. **Lowering** it is not.

On the in-memory dev server, clear the old runs out before starting the new
worker:

```
temporal workflow terminate \
  --query 'WorkflowType = "TFRLifecycleWorkflow" AND ExecutionStatus = "Running"' \
  --reason "deploying ContinueAsNew"
```

The next poll recreates each one through `SignalWithStart`. As brand-new
workflows they announce again, which under `make dry-run` reaches nobody. In
production it would re-announce every tracked TFR, and the real tool is
**versioning**: `workflow.GetVersion` marks a change in history so that old runs
keep replaying the old path and only new runs take the new one. That is not one
of this tutorial's twelve parts. It is in `TODO.md`, under "Concepts to
revisit", with a way to reproduce the failure first.

Static analysis will not catch this. `workflowcheck` finds code that is
non-deterministic *in itself* — `time.Now()`, a goroutine, a file read — and
there is none here. The new code is only *different* from the code that wrote
the old histories, and the tool that compares the two is the replayer,
`worker.NewWorkflowReplayer`, fed real saved histories. That is Part 12
territory.

### Who still finds it

Anything that reaches a lifecycle workflow by its **workflow id** follows it into
the new run. Anything holding a **run id** would be left talking to the closed
one. It is a desk phone versus someone's mobile: ring the TFR 6/5408 desk and you
reach whoever is on shift; ring last week's person's mobile and you reach someone
who has gone home.

| Caller | Finds it by | After a hand-over |
|---|---|---|
| `EnsureLifecycle` → `SignalWithStartWorkflow` | workflow id | ✅ signals the open run; starts one only when none is open |
| `ReconcileRemovals` → `SignalWorkflow(ctx, wfID, "", …)` | workflow id, empty run id | ✅ the SDK: *"if empty string then it will pick the running execution of that workflow ID"* |
| `runningLifecycleIDs` | workflow type + `Running` | ✅ old runs are `ContinuedAsNew`; the new run has the same type because the hand-over passes it by name |
| the idempotency key, `s.workflowID + ":" + key` | workflow id | ✅ the same in every run |
| `EnsureLifecycleOutput.RunID` | — | ⚠️ goes stale after a hand-over, but nothing reads it |

**No code changes.** Two moments are worth thinking through anyway.

**The hand-over instant.** Could a poll land between "old run closed" and "new
run started", find nothing open under the id, and have `SignalWithStart` start a
fresh *first* run — empty `postedSteps`, so a second announcement? No:
ContinueAsNew is atomic. The outgoing shift hands the receiver straight to the
incoming one, and the phone never rings out. A signal arriving while the
hand-over task completes is refused as above; one arriving just after lands in
the new run's mailbox.

**The list running behind.** `runningLifecycleIDs` reads Temporal's visibility
store, which lags. Just after a hand-over it may still show the old run as
`Running` — the signal goes by workflow id and reaches the new run anyway — or
not yet show the new one, in which case that TFR simply is not reconciled this
round. That is the safe direction.

**Direct calls by workflow id always reach the current run. Lists go through
visibility and can lag. Code that reads a list should be safe when the list is a
little stale** — and this code already is.

### Testing across a run boundary

Every test before this part ran inside a single run, so none of them could see
what the note forgets. `TestWaitSyncRevertedAmendment` exercises exactly the
key logic the counter bug breaks, but never crosses a boundary.

The test environment does not start run 2 for you. When the workflow returns its
`ContinueAsNewError`, the environment stops and reports it as the workflow's
error — wrapped in a `WorkflowExecutionError`, with the note inside it already
encoded as payloads. So the test plays Temporal's part. It is like checking a
relay hand-off by standing in the zone yourself, taking the baton from runner 1
and giving it to runner 2:

1. run 1 in one environment, until it hands over;
2. take the note out of the error;
3. start run 2 in a **fresh** environment, with the note as its input.

#### Reading the note

In the helpers section of `lifecycle_test.go`, with `go.temporal.io/sdk/converter`
and `go.temporal.io/sdk/workflow` added to the imports:

```go
// noteFrom reads the note a run handed over with ContinueAsNew: the input its
// successor would be started with.
//
// The test environment does not start the next run itself. It stops, and
// reports the hand-over as the workflow's error (a ContinueAsNewError inside a
// WorkflowExecutionError) with the note encoded inside it. This digs the note
// out and decodes it, the same way Temporal does before calling the workflow
// function again.
func noteFrom(t *testing.T, err error) activities.LifecycleInput {
	t.Helper()

	// Step 1: the run must actually have handed over. Any other ending (nil,
	// or a real failure) means the gate never opened.
	var canErr *workflow.ContinueAsNewError
	if !errors.As(err, &canErr) {
		t.Fatalf("the run should have continued as new, but ended with: %v", err)
	}

	// Step 2: it must hand over to the same workflow type, by its registered
	// name. Handing over to any other name would start a different workflow.
	if canErr.WorkflowType.Name != activities.LifecycleWorkflowType {
		t.Fatalf("continued as %q, want %q",
			canErr.WorkflowType.Name, activities.LifecycleWorkflowType)
	}

	// Step 3: decode the note from its payloads, with the same converter the
	// test environment uses unless told otherwise.
	var note activities.LifecycleInput
	dc := converter.GetDefaultDataConverter()
	if err := dc.FromPayloads(canErr.Input, &note); err != nil {
		t.Fatalf("decode the note: %v", err)
	}

	return note
}
```

Decoding the note, rather than trusting a Go value, puts it through the same JSON
round trip it gets in production. A struct field with a missing or misspelt tag
shows up here as a missing value.

#### The test

The story, on the wildfire fixture — no end time, starting at 5 NM:

```
run 1:  announce (5 NM)  → amend to 12 → amend to 20 → hand over
run 2:  ............................................ amend to 12 → removed
```

| Check | Catches |
|---|---|
| **3** "TFR updated" messages in total | the counter bug |
| the third reads **"shrank from 20 to 12"** | run 2 starting from the *original* 5 NM snapshot — it would read "grew from 5 to 12" |
| exactly **one** announcement | a continued run re-running step 1 |
| every follow-up replies to **1001** | `rootMessageID` not carried |

Two details. **One recorder is shared by both runs**: it stands in for one
Telegram channel, so message ids carry on across the boundary as they do in real
life. And **the hand-over is triggered with `env.SetContinueAsNewSuggested(true)`**
— pretending the server has said the history is long — rather than by sending
500 syncs. One unchanged sync is sent at the same moment, because the gate is only
asked at the top of the loop, and the loop only goes round when something wakes
`wait()`.

```go
// --- across a run boundary -------------------------------------------------

// A long-lived TFR hands over to a fresh run with ContinueAsNew, carrying its
// story on a note. Every test before this one ran inside a single run, so none
// of them could see what the note forgets.
//
// The story: announced at 5 NM, amended to 12 and then 20, hand-over, then
// amended back to 12 and removed. Across both runs there must be exactly one
// announcement, three updates and one cancellation, all threaded under the
// announcement. The third update must describe 20 -> 12, which proves run 2
// started from the CURRENT snapshot and not the original one.
func TestLifecycleContinueAsNew(t *testing.T) {
	// One recorder for both runs. It stands in for one Telegram channel, so
	// message ids carry on across the boundary as they would in real life.
	rec := newRecorder()

	entry := faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	}

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", entry)

	// A FRESH copy of the fixture per amendment, as in the reverted-amendment
	// test, so Changes() never diffs a TFR against itself.
	withRadius := func(nm float64) *faa.TFR {
		amended := loadTFR(t, "detail_6_5678_wildfire.xml", entry)
		amended.Areas[0].Shapes[0].RadiusNM = nm
		return amended
	}

	snapshotOf := func(amended *faa.TFR) activities.TFRSnapshot {
		return activities.TFRSnapshot{
			TFR:         amended,
			FingerPrint: amended.Fingerprint(),
		}
	}

	// The premise. "Shrank from 20 to 12" only proves the snapshot was
	// carried if the ORIGINAL radius is something other than 20.
	if r := tfr.Areas[0].Shapes[0].RadiusNM; r != 5 {
		t.Fatalf("fixture radius is %v NM; this test assumes it starts at 5", r)
	}

	// ===== Run 1: announce, two amendments, hand over =======================

	var suite1 testsuite.WorkflowTestSuite
	env1 := suite1.NewTestWorkflowEnvironment()
	rec.register(env1)

	// Already burning when first seen, so there is no ACTIVE transition.
	env1.SetStartTime(tfr.Start.Add(7 * 24 * time.Hour))

	// Day 1: the first amendment.
	env1.RegisterDelayedCallback(func() {
		env1.SignalWorkflow(activities.SignalSync, snapshotOf(withRadius(12)))
	}, 1*24*time.Hour)

	// Day 2: the second amendment. 20 NM is the state run 1 hands over in.
	env1.RegisterDelayedCallback(func() {
		env1.SignalWorkflow(activities.SignalSync, snapshotOf(withRadius(20)))
	}, 2*24*time.Hour)

	// Day 3: the server says the history is getting long. The gate is only
	// asked at the top of the loop, so an unchanged sync (still 20 NM) wakes
	// wait() and lets the loop go round to ask it.
	env1.RegisterDelayedCallback(func() {
		env1.SetContinueAsNewSuggested(true)
		env1.SignalWorkflow(activities.SignalSync, snapshotOf(withRadius(20)))
	}, 3*24*time.Hour)

	env1.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	// Fails the test unless run 1 handed over to the lifecycle workflow.
	note := noteFrom(t, env1.GetWorkflowError())

	// --- checkpoint: what run 1 posted, and what it wrote on the note ---------
	//
	// If the final assertions fail, these say which side of the boundary
	// the problem is on.

	if rec.count() != 3 {
		t.Fatalf("run 1 posted %d messages, want 3 (announcement, 2 updates)",
			rec.count())
	}

	if note.Continued == nil {
		t.Fatal("the note has no Continued section, so run 2 would think it " +
			"is a first run and announce again")
	}

	if note.Continued.Amendments != 2 {
		t.Errorf("note carries amendments = %d, want 2",
			note.Continued.Amendments)
	}

	if note.Continued.RootMessageID != 1001 {
		t.Errorf("note carries root message id %d, want the announcement's 1001",
			note.Continued.RootMessageID)
	}

	for _, key := range []string{"new", "updated:1", "updated:2"} {
		if _, ok := note.Continued.PostedSteps[key]; !ok {
			t.Errorf("note's postedSteps is missing %q", key)
		}
	}

	if r := note.Snapshot.TFR.Areas[0].Shapes[0].RadiusNM; r != 20 {
		t.Errorf("note carries a %v NM snapshot, want the current 20 NM", r)
	}

	// ===== Run 2: start from the note, one more amendment, removal ==========

	var suite2 testsuite.WorkflowTestSuite
	env2 := suite2.NewTestWorkflowEnvironment()
	rec.register(env2)

	// Run 2 begins where run 1 left off in time: 7 days, plus 3 days of run 1.
	env2.SetStartTime(tfr.Start.Add(10 * 24 * time.Hour))

	// Day 1 of run 2: the third amendment, back down to 12 NM.
	env2.RegisterDelayedCallback(func() {
		env2.SignalWorkflow(activities.SignalSync, snapshotOf(withRadius(12)))
	}, 1*24*time.Hour)

	// Day 2 of run 2: no end time on this fixture, so a removal is the way out.
	env2.RegisterDelayedCallback(func() {
		env2.SignalWorkflow(activities.SignalRemoved,
			activities.RemovalInfo{Reason: "fire contained"})
	}, 2*24*time.Hour)

	// The note IS the input. This is the step Temporal performs for real.
	env2.ExecuteWorkflow(TFRLifecycleWorkflow, note)

	if err := env2.GetWorkflowError(); err != nil {
		t.Fatalf("run 2 returned an error: %v", err)
	}

	// --- the assertions this test exists for --------------------------------

	// The camera bug: reset amendments, and the third update reuses
	// "updated:1", finds it already posted, and is silently dropped.
	if got := rec.countContaining("TFR updated"); got != 3 {
		t.Errorf("got %d update messages across both runs, want 3. A missing "+
			"third means run 2 reused an old post key: amendments was not "+
			"carried alongside postedSteps", got)
	}

	// The snapshot: run 2 must diff against 20 NM, the state it inherited.
	if rec.countContaining("area shrank from 20 to 12 NM radius") != 1 {
		t.Error("want exactly one update reading 'shrank from 20 to 12'. " +
			"None at all means it was dropped (see the update count above). " +
			"'grew from 5 to 12' instead would mean run 2 started from the " +
			"ORIGINAL snapshot rather than the current one")
	}

	// Steps 1 and 2 must never run again in a continued run.
	if got := rec.countContaining("New TFR"); got != 1 {
		t.Errorf("got %d announcements, want 1: a continued run must not "+
			"announce again", got)
	}

	if rec.count() != 5 {
		t.Fatalf("got %d messages across both runs, want 5 "+
			"(announcement, 3 updates, cancelled)", rec.count())
	}

	// Every follow-up, in both runs, threads under the one announcement.
	for i, p := range rec.posted[1:] {
		if p.ReplyTo != 1001 {
			t.Errorf("follow-up %d replied to %d, want the root id 1001",
				i+1, p.ReplyTo)
		}
	}

	// The post keys, in order. Same workflow id across both runs, so the
	// prefix is the same; only the step part matters here.
	wantKeys := []string{":new", ":updated:1", ":updated:2", ":updated:3", ":cancelled"}
	for i, want := range wantKeys {
		if got := rec.posted[i].IdempotencyKey; !strings.HasSuffix(got, want) {
			t.Errorf("message %d has key %q, want one ending %q", i+1, got, want)
		}
	}

	for i, p := range rec.posted {
		t.Logf("message %d (reply_to %d, key %q):\n%s",
			i+1, p.ReplyTo, p.IdempotencyKey, p.Text)
	}
}
```

The log shows both sides of the boundary:

```
continuing as new             ... syncs_this_run 3 history_length 0 amendments 2 posted_steps 3
continued from a previous run ... root_message_id 1001 amendments 2 posted_steps 3
TFR amended ... changes [area shrank from 20 to 12 NM radius] message_id 1004
```

`history_length 0` is not a bug: the test environment keeps no real history, so
`GetCurrentHistoryLength()` returns 0 unless a test sets it.

#### Break it on purpose

Two habits first. **Save the file** — Go reads what is on disk, not what is in
your editor. And **add `-count=1`** whenever you are deliberately breaking
something. Without it, Go may hand you a cached pass from before your change; the
tell is `(cached)` where a duration should be, and timestamps from an earlier
run.

```
go test ./internal/workflows/ -run TestLifecycleContinueAsNew -v -count=1
```

**Break A: run 2 does not read the counter.** Comment out
`s.amendments = in.Continued.Amendments` in the continued branch:

```
got 2 update messages across both runs, want 3. A missing third means run 2 reused an old post key ...
want exactly one update reading 'shrank from 20 to 12'. None at all means it was dropped ...
got 4 messages across both runs, want 5 (announcement, 3 updates, cancelled)
```

The checkpoint passes — the note was right — so the problem is on run 2's side.
Run 2's log shows the bug happening:

```
continued from a previous run ... amendments 0 posted_steps 3
step already posted; skipping ... key updated:1 message_id 1002
TFR amended ... changes [area shrank from 20 to 12 NM radius] message_id 1002
```

The workflow logs a successful amendment, with the message id of run 1's *first*
update. That is the silent failure from [The counter bug](#the-counter-bug), made
visible.

**Break B: run 1 does not write it.** Put Break A back, and comment out
`Amendments: s.amendments,` in `continueAsNew` instead. The same three failures,
plus one more from the checkpoint, printed before run 2 has even started:

```
note carries amendments = 0, want 2
```

Same symptom, different first line, and the first line says which side broke.
Notice, too, the two log lines either side of the hand-over: `continuing as new
... amendments 2`, then `continued from a previous run ... amendments 0`. Each is
true about its own run. On their own they show that something was lost, not
where. Only the checkpoint, which decodes the note itself, says the value was
lost *in the note*.

Put both lines back, and run everything:

```
go test ./... -count=1
```

### Run it for real

Two temporary edits, so that a hand-over happens in minutes rather than 1.7
days, and on a day with something to track:

```go
// internal/workflows/lifecycle.go
const continueAsNewAfterSyncs = 3 // TEMP for the Part 11 live run: put back to 500

// internal/filter/filter.go: only if Colorado has no TFRs today (see below)
const TargetState = "TX" // TEMP for the Part 11 live run: put back to "CO"
```

Then three terminals:

```
temporal server start-dev                 # fresh: no old runs to replay
make dry-run FILTER_MODE=state            # the variable goes AFTER the target
make schedule
make schedule-trigger; sleep 3
make schedule-trigger; sleep 3
make schedule-trigger
```

A fresh in-memory server also settles [Runs already in flight](#runs-already-in-flight):
there is nothing for the new code to replay.

| Poll | What reaches the lifecycle workflow | `syncCount` |
|---|---|---|
| 1 | `SignalWithStart` starts it **and** delivers a sync | 1 |
| 2 | a sync | 2 |
| 3 | a sync, then the gate opens at the top of the loop | 3 → hand-over |

The schedule's own five-minute firing counts as a poll too, so the hand-over may
come one trigger early.

#### What it looks like

Six Texas TFRs on 2026-11-24. For one of them, trimmed to the lines that matter:

```
announced TFR ... tfr-6_7165 ... before_start false
waiting for the TFR to end ... duration 100h24m59s
sync carries no change ...
sync carries no change ...
sync carries no change ...
continuing as new ... syncs_this_run 3 history_length 23 amendments 0 posted_steps 1
continued from a previous run ... RunID 2ee3ebec-… root_message_id 1002 amendments 0 posted_steps 1
waiting for the TFR to end ... duration 100h24m54s
```

```
temporal workflow list --query 'WorkflowType = "TFRLifecycleWorkflow"'
```

```
      Status      WorkflowId          Type            StartTime
  Running         tfr-5_6914  TFRLifecycleWorkflow  5 minutes ago
  Running         tfr-5_3678  TFRLifecycleWorkflow  5 minutes ago
  Running         tfr-5_3679  TFRLifecycleWorkflow  5 minutes ago
  Running         tfr-6_2478  TFRLifecycleWorkflow  5 minutes ago
  Running         tfr-6_7165  TFRLifecycleWorkflow  5 minutes ago
  Running         tfr-6_8989  TFRLifecycleWorkflow  5 minutes ago
  ContinuedAsNew  tfr-5_6914  TFRLifecycleWorkflow  5 minutes ago
  ContinuedAsNew  tfr-5_3678  TFRLifecycleWorkflow  5 minutes ago
  ContinuedAsNew  tfr-5_3679  TFRLifecycleWorkflow  5 minutes ago
  ContinuedAsNew  tfr-6_2478  TFRLifecycleWorkflow  5 minutes ago
  ContinuedAsNew  tfr-6_7165  TFRLifecycleWorkflow  5 minutes ago
```

| You see | It proves |
|---|---|
| `ContinuedAsNew` and `Running` rows under one workflow id | the hand-over happened, and the id survived it |
| `root_message_id 1002` for `6_7165`, `1003` for `6_2478`, … | each TFR carried its **own** thread root |
| no `announced TFR` after any hand-over | continued runs skip steps 1 and 2 |
| `duration 100h24m54s`, seconds shorter than before | the current snapshot, end time included, was carried |
| the next poll's syncs landing on the new run ids | the poller follows the workflow id, not the run id |
| the new runs going straight to waiting | **`syncCount` reset.** Carried at 3, each new run would have handed over again the instant it started |
| `TimerID 5` in a new run, after `TimerID 20` in the old one | a new history numbers everything from scratch |
| `history_length 23`, but `18` for `5_6914`, which has no end time | the timer cancel-and-re-arm events from [Counting syncs](#counting-syncs) |

The new run's **Input**, in the web UI at http://localhost:8233, shows the note
itself, `"continued"` section and all. The old run's history ends in a
`WorkflowExecutionContinuedAsNew` event that links to it.

**`tfr-6_8989` has only a `Running` row.** It does not start until Thursday, so
it is still in the start-wait — which never reads `syncCh`. Its syncs are sitting
unread in the mailbox, and it never reaches the gate. That is the WAIT 1 entry in
`TODO.md`, seen live.

#### Three things that went wrong the first time

All three are silent: nothing errors, things just do not happen.

1. **`FILTER_MODE=state make dry-run` was ignored.** The worker's very first line
   said `"filter_mode":"front_range"`. `.env` sets `FILTER_MODE` (`env.example`
   does), and an `include`d file's assignments beat the environment — the same
   trap as `POLL_INTERVAL` in Part 10. Put the variable after the target, and
   always read the `worker starting` line.
2. **Three triggers in one second made one poll.** Scheduled workflows are named
   `tfr-poll-<time>`, to the second. Three triggers within the same second
   share one workflow id, and only the first starts. Part 10 is right that a
   manual run cannot collide with a scheduled one; two manual ones can. Hence
   the `sleep 3`.
3. **Colorado had no TFRs.** `list_size 57 matches 0`. State mode compares
   against one constant, `TargetState`, hence the second temporary edit.
   `go run ./cmd/tfrcheck -mode state` previews what would match. Prefer a TFR
   whose announcement says *"Status: In effect now"* over one that says
   *"Starts: …"* — one that has not started yet will not hand over.

#### Put it back

Undo both temporary edits, then:

```
git grep -n "TEMP for the Part 11"        # should print nothing
go test ./... -count=1
```

Stop the worker, then the dev server. The in-memory server takes every run and
the schedule with it.

### Check your work

1. `TestLifecycleContinueAsNew` passes with `-count=1`, and its log shows
   `continuing as new`, then `continued from a previous run ... amendments 2`.
2. Comment out `s.amendments = in.Continued.Amendments`: the test reports **2**
   updates, not 3. If it still passes, you are looking at a cached result, or an
   unsaved file.
3. Comment out `Amendments:` on the note instead: `note carries amendments = 0`
   is the **first** failure.
4. Live: a `ContinuedAsNew` row and a `Running` row under one workflow id, and no
   second `announced TFR` for it.
5. A new run does not hand over again on its first pass. If it does, `syncCount`
   is being carried.
6. After the live run, `continueAsNewAfterSyncs` reads `500` and `TargetState`
   reads `"CO"`.

---

## Part 12 — Testing, and time travel

`testsuite` runs workflows with a **simulated clock**: a five-day wait takes
microseconds. You have used it since Part 2, so this part is not an
introduction. It is the last pass over the tests: find what they still miss, use
a test to fix a real bug, close the gaps Part 11 left, and meet the other kind of
time travel — replaying yesterday's histories against today's code.

### What you already have

The original sketch of this part ended with a list of tests worth writing. All
but one already exist:

| Worth writing | Your test |
|---|---|
| new → active → ended, order **and** simulated times | `TestLifecycleFullHappyPath` — checks a minute either side of kickoff |
| already-active TFR: no separate ACTIVE | asserted (`"TFR now ACTIVE"` count 0) in three wildfire tests |
| removal before the start: cancelled, never active | `TestLifecycleRemovedBeforeStart` |
| "it stays open forever" | `TestLifecyclePermanentTFRWaitsForRemoval` |
| a modification, threaded under the root | `TestWaitSyncChangedFingerprint`, `TestWaitSyncRevertedAmendment` |
| a resumed workflow with `postedSteps` already filled in | `TestLifecycleContinueAsNew` (Part 11) |
| three identical polls: no updates | `TestWaitSyncIdenticalFingerprint` — one sync, which already proves the guard |
| removal after the end: ended, not cancelled | not a real case. Once ENDED is posted the workflow has finished, so a later removal has nothing to reach — and `ReconcileRemovals` only lists running workflows |
| **a postponed start: not active at the original time** | **missing — and it fails today** |

Two habits the existing tests already follow are worth naming, because they are
why the list was easy to fill:

- **Stub activities as real functions, not mocks.** The `recorder` registers
  ordinary Go functions under the activity names. The compiler checks their
  signatures, and every call goes through the same serialisation as production.
  A mock-by-name defers both to runtime.
- **Prove liveness instead of asserting a negative.** "It never completes on its
  own" is not something a test can wait for. `TestLifecyclePermanentTFRWaitsForRemoval`
  checks on day 14 that nothing has been posted, then sends a removal on day 21
  — and the workflow answers it. If it answers, it was alive.

### Test first: a postponed start

**The story.** The game is postponed a day. Two days after the announcement the
FAA amends the TFR: start and end both move 24 hours later.

```
day 0     announced                     (the start is 5 days away)
day 2     the amendment: start and end both 24 hours later
day 5     the ORIGINAL kickoff
day 6     the NEW kickoff
```

It should go NEW, UPDATED on day 2, ACTIVE on day 6, ENDED. Until this part, the
code did something else:

| When | Before the fix | Should be |
|---|---|---|
| day 2 | nothing — the letter sits on the doormat | **UPDATED** |
| day 5, the original kickoff | **ACTIVE**, a day early | nothing |
| day 5, a moment later | UPDATED, three days late | — |
| day 6, the new kickoff | nothing | **ACTIVE** |

The start-wait listened for its timer and for a removal, but never `syncCh`. The
letter saying "kickoff moved to Sunday" arrives on Thursday, and nobody at the
stadium opens the post until the game has started.

**Counting messages cannot catch this.** Both columns post four messages. What
is wrong is the order and the timing, so the test checks at chosen moments, with
`RegisterDelayedCallback`:

```go
// --- a postponed start ------------------------------------------------------

// The game is postponed a day. Two days after the announcement the FAA amends
// the TFR: start and end both move 24 hours later. The workflow must say so
// when the amendment arrives, and must NOT announce the TFR as active at the
// original kickoff, only at the new one.
//
// Counting messages cannot catch this. The broken order (ACTIVE early, then a
// late UPDATED) has the same four messages as the right one, so the checks are
// timed.
func TestLifecyclePostponedStart(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	rec := newRecorder()
	rec.register(env)

	entry := faa.ListEntry{
		NotamID: "6/1234", Type: "SECURITY", Facility: "ZDV", State: "CO",
		Description: "Folsom Field Stadium, Boulder, CO, Saturday, October 3, 2026 UTC",
	}

	tfr := loadTFR(t, "detail_6_1234_football.xml", entry)

	// The postponed TFR: a FRESH copy of the fixture, so Changes() compares two
	// different values, with start and end both moved 24 hours later.
	const postponedBy = 24 * time.Hour

	postponed := loadTFR(t, "detail_6_1234_football.xml", entry)
	postponed.Start = tfr.Start.Add(postponedBy)
	newEnd := tfr.End.Add(postponedBy)
	postponed.End = &newEnd

	// The premise. If the fingerprints matched, the sync guard would discard
	// the amendment as "no change" and the test would prove nothing.
	if postponed.Fingerprint() == tfr.Fingerprint() {
		t.Fatal("moving the start and end must change the fingerprint")
	}

	// The clock starts five days before the ORIGINAL kickoff.
	startClock := tfr.Start.Add(-5 * 24 * time.Hour)
	env.SetStartTime(startClock)

	// Every moment this test cares about, as an offset from startClock.
	amendedAt := 2 * 24 * time.Hour
	originalKickoff := tfr.Start.Sub(startClock)
	newKickoff := postponed.Start.Sub(startClock)

	// Day 2: the amendment arrives.
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(activities.SignalSync, activities.TFRSnapshot{
			TFR:         postponed,
			FingerPrint: postponed.Fingerprint(),
		})
	}, amendedAt)

	// Check 1, a minute after the amendment: it has been acknowledged.
	env.RegisterDelayedCallback(func() {
		if got := rec.countContaining("TFR updated"); got != 1 {
			t.Errorf("a minute after the amendment: %d UPDATED messages, want 1. "+
				"Zero means the start-wait never read the sync", got)
		}
	}, amendedAt+time.Minute)

	// Check 2, a minute after the ORIGINAL kickoff: NOT active. This is the
	// assertion the test exists for.
	env.RegisterDelayedCallback(func() {
		if got := rec.countContaining("TFR now ACTIVE"); got != 0 {
			t.Errorf("a minute after the ORIGINAL kickoff: ACTIVE count = %d, want 0. "+
				"The start had been moved a day later", got)
		}
	}, originalKickoff+time.Minute)

	// Check 3, a minute after the NEW kickoff: active, not yet ended.
	env.RegisterDelayedCallback(func() {
		if got := rec.countContaining("TFR now ACTIVE"); got != 1 {
			t.Errorf("a minute after the NEW kickoff: ACTIVE count = %d, want 1", got)
		}
		if rec.countContaining("TFR ended") != 0 {
			t.Error("a minute after the NEW kickoff: it is far too early for ENDED")
		}
	}, newKickoff+time.Minute)

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	// Check 4: the whole story, in order.
	want := []string{"New TFR", "TFR updated", "TFR now ACTIVE", "TFR ended"}

	if rec.count() != len(want) {
		t.Fatalf("got %d messages, want %d (%s)",
			rec.count(), len(want), strings.Join(want, ", "))
	}

	for i, w := range want {
		if !strings.Contains(rec.posted[i].Text, w) {
			t.Errorf("message %d should be %q:\n%s", i+1, w, rec.posted[i].Text)
		}
	}

	// The update names what changed.
	if rec.countContaining("start time changed") != 1 {
		t.Error("the update should say the start time changed")
	}

	// Every follow-up threads under the announcement.
	for i, p := range rec.posted[1:] {
		if p.ReplyTo != 1001 {
			t.Errorf("follow-up %d replied to %d, want the root id 1001",
				i+1, p.ReplyTo)
		}
	}

	for i, p := range rec.posted {
		t.Logf("message %d (reply_to %d):\n%s", i+1, p.ReplyTo, p.Text)
	}
}
```

- **The three moments are computed from the fixture**, not typed in, so the
  test survives a change to the fixture.
- **The premise check matters.** If moving the times did not change the
  fingerprint, the amendment would be discarded as "no change", and check 1
  would fail for a reason that has nothing to do with the start-wait.

On the old code it failed in exactly the four predicted places: no UPDATED on
day 2, an ACTIVE a minute after the original kickoff, and messages 2 and 3
swapped. The count of four passed. So did check 3 — for the wrong reason: there
was one ACTIVE a minute after the new kickoff, posted the day before. Check 2 is
the one that tells the two cases apart.

The log showed the letter finally being opened, on day 5:

```
TFR became active ... message_id 1002
waiting for the TFR to end ... duration 6h30m0s           ← armed for the OLD end
RequestCancelTimer TimerID 8                               ← and dropped at once
TFR amended ... changes [start time changed end time changed]
waiting for the TFR to end ... duration 30h30m0s          ← re-armed for the NEW end
```

Leaving the start-wait for `track()` builds a selector that *does* listen to
`syncCh`, so the letter waiting since day 2 is read at once. Meanwhile a
subscriber has read *"🟢 TFR now ACTIVE … Expected to end: Sat Oct 3, 5:30 PM"*
— active, with an end time that is no longer true, on a day the game is not
being played.

**Commit the failing test on its own, then the fix.** `git log` then shows the
bug and its cure as two steps, and anyone can check out the first one and watch
it fail.

### Fixing the start-wait

The fix replaces the start-wait's own two-branch selector with the same `wait()`
loop phase 3 uses — the fix `TODO.md` had written out since Part 6:

```go
	// --- 2. Wait for the start time, then say it is active -----------------

	if announcedBeforeStart {
		// Go round until the start time arrives. The condition is re-read on
		// every pass from the CURRENT snapshot: an amendment may have moved the
		// start later, earlier, or into the past, and this handles all three
		// without a special case.
		for s.snapshot.TFR.Start.After(workflow.Now(ctx)) {
			// Step 1: wait for the start, a removal, or a sync. The same wait()
			// step 3 uses, so the start-wait now hears amendments too.
			result, err := s.wait(s.snapshot.TFR.Start, "start")
			if err != nil {
				return err
			}

			// Step 2: what the wait's outcome means here.
			if result == waitDone {
				// Removed (CANCELLED) or amended out of the region (OUT OF
				// AREA). wait() has already posted the last word.
				// Ex: Football game cancelled
				return nil
			}
			if result == waitTimer {
				// The start time arrived.
				break
			}

			// waitContinue: a sync was handled. If it moved the start, the
			// loop condition re-reads the new one.
		}

		// Step 3: the TFR has started.
		// Ex: Football game TFR announced 2 days before. Now it is active.
		activeID, err := s.post(telegram.StepActive,
			telegram.FormatActive(s.snapshot.TFR))
		if err != nil {
			return err
		}

		s.log.Info("TFR became active",
			"notam_id", s.notamID,
			"message_id", activeID,
			"reply_to", s.rootMessageID)
	}
```

- **The condition is re-read on every pass.** After an amendment the start may
  have moved later, earlier, or into the past. Re-testing "is the start still in
  the future?" handles all three; if it moved into the past, the loop simply
  ends and ACTIVE goes out at once.
- **`if`, not `switch`, around the `break`.** `track()` handles the same
  `waitResult`s with a `switch`, so it is tempting to copy it. But `break` inside
  a `switch` leaves the switch, not the loop. Here it would still work by
  accident — once the start has passed, the loop condition is false — and code
  should not depend on an accident.
- **`wait()` brings everything the old block did, plus the branch it lacked:**
  removal → CANCELLED, amendment → region check → UPDATED or OUT OF AREA, every
  sync counted.
- **`var removed activities.RemovalInfo`**, near the top of the function, existed
  only for the old block and goes with it. Left behind, Go refuses to compile an
  unused local.

`wait()` gains one parameter, so its log line can say what it is waiting for:

```go
func (s *lifecycleState) wait(deadline time.Time, waitingFor string) (waitResult, error) {
```

```go
		s.log.Info("waiting for the TFR to "+waitingFor,
			"notam_id", s.notamID,
			"duration", untilDeadline)
```

The start-wait passes `"start"`, `track()` passes `"end"`. A parameter, rather
than a neutral message, keeps both lines reading exactly as before —
`waiting for the TFR to start`, `waiting for the TFR to end` — so the logs quoted
in earlier parts stay true.

**One existing test starts meaning something.** `TestWaitSyncIdenticalFingerprint`
sends an unchanged sync on day 2, before kickoff. Before the fix it sat unread
until day 5, so its "no update" check passed without testing anything. Now it is
read on day 2, and the fingerprint guard genuinely discards it.

**Two things this fix does not settle.**

- **Runs already in flight.** Any TFR still waiting to start at deploy time has
  syncs in its history that the old code ignored and the new code acts on — the
  same trap as Part 11's [Runs already in flight](#runs-already-in-flight). On the
  in-memory dev server, restart it. In production, that is versioning, in
  `TODO.md`.
- **The start-wait has no hand-over.** Part 11's gate lives only in `track()`.
  Every pre-start sync now costs about 6 events — the start timer is cancelled and
  re-armed — so a TFR announced about 30 days ahead would reach the 51,200-event
  cap before it started. (About 44 days before the fix: the signals were always
  written to history, just never read.) It is left deliberately. Giving the
  start-wait its own gate means the continued-run branch would have to go back
  into the start-wait instead of straight to `track()`, reopening Part 11's resume
  logic. It is in `TODO.md`, with the test to write first.

### The doormat

Part 11's gate asks two questions — *is the notebook thick enough?* and *is the
doormat empty?* — but no test had ever reached it with anything on the mat. Two
tests close that.

**Signals that pile up.** Normally `env.SignalWorkflow` wakes the workflow at
once, so two signals never queue. The test environment has a method for exactly
this, documented in the SDK as:

> `SignalWorkflowSkippingWorkflowTask` sends signal to the currently running
> test workflow without invoking workflow code. Used to test processing of
> multiple buffered signals before completing workflow.

One letter through the door quietly, then ring the bell with the second. From
`TestLifecycleContinueAsNewHandlesWaitingSignalsFirst`:

```go
	// Day 1: the server suggests a hand-over, and two syncs arrive together.
	env.RegisterDelayedCallback(func() {
		env.SetContinueAsNewSuggested(true)

		// Step 1: the unchanged sync goes into the mailbox WITHOUT waking
		// the workflow...
		env.SignalWorkflowSkippingWorkflowTask(activities.SignalSync, unchanged)

		// Step 2: ...and the amendment goes in behind it, and wakes it. Both
		// are now waiting, in this order.
		env.SignalWorkflow(activities.SignalSync, amended)
	}, 24*time.Hour)
```

```
mailbox:  [unchanged sync] [amendment to 12 NM]
1. wait() reads the unchanged sync          → no change, go round
2. gate: thick enough? yes (server suggests) → doormat empty? NO, 1 waiting → not yet
3. wait() reads the amendment               → UPDATED posted, snapshot now 12 NM
4. gate: thick enough? yes                  → doormat empty? yes → hand over
```

The test checks that the amendment was posted *before* the hand-over and
reached the note: one UPDATED, `amendments` 1, `updated:1` in `postedSteps`, a
12 NM snapshot. Its log carries a line no earlier test had produced:

```
ready to continue, but signals are waiting; handling them first ... waiting_syncs 1 waiting_removals 0
```

**Two signals are enough.** `wait()` takes exactly one signal per call, and the
gate is asked on every pass, so twenty waiting signals are twenty passes through
the same code. The test needs one read and one still waiting — and it puts the
amendment last, which is the one that would be stranded.

**A waiting removal needs a different setup.** The SDK's selector checks its
branches in the order they were added and takes the first one ready
(`internal/internal_workflow.go:1401` in the SDK), and `wait()` adds `removedCh`
before `syncCh`. So with a removal and a sync both waiting, the removal is read
first and the workflow ends without ever reaching the gate. A test built that way
would pass with the doormat check deleted.

The removal has to arrive *after* `wait()` has picked up a sync. The recorder
gained a hook for that:

```go
	// onRegionCheck, when set, runs inside the stubbed CheckRegion before it
	// answers. It lets a test make something happen WHILE the workflow is busy
	// handling an amendment, such as a signal arriving part-way through.
	onRegionCheck func()
```

called from inside the CheckRegion stub, just after it records the call.
`TestLifecycleContinueAsNewEndsOnWaitingRemoval` uses it to drop the removal
through the door mid-amendment:

```go
	rec.onRegionCheck = func() {
		env.SignalWorkflowSkippingWorkflowTask(activities.SignalRemoved,
			activities.RemovalInfo{Reason: "fire contained"})
	}
```

That works because the test environment runs each activity in its own goroutine
and queues its result as a callback once the stub returns; a signal posted from
inside the stub joins the same queue ahead of it. The test asserts the workflow
*finished* — NEW, UPDATED, CANCELLED — rather than returning a
`ContinueAsNewError`. It also sets `SetContinueAsNewSuggested(true)` first:
without it the gate's first question is no, and the removal would be handled
whether or not the doormat check existed.

| Waiting at the gate | What happens | Test |
|---|---|---|
| nothing | hand over | `TestLifecycleContinueAsNew` |
| syncs, any number | each handled, one per pass, then hand over | `…HandlesWaitingSignalsFirst` |
| a removal | CANCELLED — the workflow ends, no hand-over | `…EndsOnWaitingRemoval` |

**Break it on purpose.** Make the doormat always look empty in `readyToContinue`:

```go
	waitingSyncs := 0    // BROKEN ON PURPOSE: was s.syncCh.Len()
	waitingRemovals := 0 // BROKEN ON PURPOSE: was s.removedCh.Len()
```

Both tests fail, and each log shows the only trace production would ever have
left behind:

```
WARN  Workflow has unhandled signals SignalNames [tfr-sync]
WARN  Workflow has unhandled signals SignalNames [tfr-removed]
```

### The count

Every hand-over test so far opened the gate with the server's hint, so the count
had never been what opened it. `TestLifecycleContinueAsNewAfterSyncLimit` sends
`continueAsNewAfterSyncs` unchanged syncs, five minutes apart, and nothing else.
It uses the real constant — the test file is in the same package — so the test
follows the limit if it ever changes.

The interesting part is checking *exactly*. The first version of this test
checked, a minute after the 499th sync, that the workflow was still running.
**That check could never fail.** The test environment's main loop stops the
moment the workflow ends:

```go
	for !env.shouldStopEventLoop() { // returns env.isWorkflowCompleted
```

so a callback scheduled for after an early hand-over is simply never run. You
leave a note to check the oven at 6:01, but the house is locked up when the cook
leaves at 5:55.

The same fact gives a better check. Count each sync as it is sent; callbacks stop
when the workflow ends, so the counter finishes as exactly the number it took:

```go
	delivered := 0

	for i := 1; i <= continueAsNewAfterSyncs; i++ {
		env.RegisterDelayedCallback(func() {
			delivered++
			env.SignalWorkflow(activities.SignalSync, unchanged)
		}, time.Duration(i)*pollEvery)
	}
```

and, after `ExecuteWorkflow` has returned:

```go
	// Exactly the limit: not one early, and not one late (a late hand-over
	// never happens at all; the test environment times out instead).
	if delivered != continueAsNewAfterSyncs {
		t.Errorf("handed over after %d syncs, want exactly %d",
			delivered, continueAsNewAfterSyncs)
	}
```

Reading `delivered` there is safe: delayed callbacks run on the test's own
goroutine, inside `ExecuteWorkflow`, so they have all finished by the time it
returns.

| The gate | Result |
|---|---|
| `>= continueAsNewAfterSyncs` | pass, `syncs_this_run 500` |
| `>= continueAsNewAfterSyncs-1` | `handed over after 499 syncs, want exactly 500` |
| `> continueAsNewAfterSyncs` | the 501st sync never comes; after 3 seconds the test environment stops with a `test timeout` panic |

**In a workflow test, an assertion scheduled for later only runs if the workflow
is still alive to reach it.** Check outcomes after `ExecuteWorkflow` returns
wherever you can.

500 syncs make a long log, so filter it:

```
go test ./internal/workflows/ -run TestLifecycleContinueAsNewAfterSyncLimit -v -count=1 \
  | grep -E "continuing as new|--- (PASS|FAIL)|lifecycle_test.go"
```

### Time travel: the replayer

Every test so far starts a workflow from nothing and runs today's code. None of
them asks the question a deploy asks of every running workflow: *would today's
code agree with a history written by yesterday's?* That is Part 9's assistant
with amnesia — today's checklist, last week's diary. The replayer is a rehearsal
of the restart, in a test, with real diaries.

It does not run activities: their results come from the history. No server, no
Telegram, no FAA.

#### Capturing histories

A short live run like Part 11's, then `temporal workflow show` for the workflows
worth keeping:

```
mkdir -p internal/workflows/testdata/replay

temporal workflow show --workflow-id tfr-6_7165 --output json \
  > internal/workflows/testdata/replay/active-with-end.json

temporal workflow show --workflow-id tfr-6_8989 --output json \
  > internal/workflows/testdata/replay/waiting-for-start.json

temporal workflow show --workflow-id tfr-5_6914 --output json \
  > internal/workflows/testdata/replay/no-end-time.json
```

| File | What it holds |
|---|---|
| `active-with-end.json` | the announcement, 3 syncs, the end timer cancelled and re-armed after each |
| `waiting-for-start.json` | the same pattern with the *start* timer — the new start-wait, recorded on a real server |
| `no-end-time.json` | the announcement and 3 syncs, no timers at all |

Named for the kind of history, not the NOTAM: in a year the NOTAM number will
mean nothing. Two rules:

- **No temporary limit.** A history recorded with `continueAsNewAfterSyncs = 3`
  contains a hand-over at sync 3. Replayed against the real code, the code would
  carry on waiting there, and replay would fail. A history is evidence only about
  the code that wrote it. A temporary `TargetState` is fine: it is read only
  inside activities, and replay does not re-run activities.
- **Scrub the hostname.** A history records the worker's identity
  (`pid@hostname@`) and its sticky task queue (`hostname:uuid`).
  `client.Options.Identity` can change the first, but the second always calls
  `os.Hostname()` (`internal/internal_utils.go:168-170` in the SDK). In a public
  repo, scrub every capture:

  ```
  sed -i 's/<your-hostname>/dev-worker/g' internal/workflows/testdata/replay/*.json
  ```

  Both fields are bookkeeping about *which* worker did the work, not *what* the
  workflow did, so replay ignores them and scrubbing cannot break anything.

#### The test

`internal/workflows/replay_test.go`, a file of its own, because it tests
something different: not what the workflow does, but whether today's code still
agrees with what it did before.

```go
package workflows

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/chithihuynh/tfrNotification/internal/activities"
)

// Replay tests check today's workflow code against histories that real runs
// wrote. Every other test starts a workflow from nothing; none of them asks
// whether today's code would agree with a history written by yesterday's.
// That is exactly the question a deploy asks of every workflow still running.
//
// Each file in testdata/replay is a history saved from the dev server with
//
//	temporal workflow show --workflow-id <id> --output json > testdata/replay/<name>.json
//	sed -i 's/<your-hostname>/dev-worker/g' testdata/replay/<name>.json
//
// The second line matters because this repo is public: a history records the
// worker's hostname, and the test below refuses any that still contain it.
//
// Activities are not run: their results come from the history. So this needs
// no server, no Telegram and no FAA, and is safe to run anywhere.

// replayDir is where saved histories live. Go ignores testdata directories
// when building, so these are fixtures, not code.
const replayDir = "testdata/replay"

func TestReplayHistories(t *testing.T) {
	// Step 1: find every saved history.
	files, err := filepath.Glob(filepath.Join(replayDir, "*.json"))
	if err != nil {
		t.Fatalf("list %s: %v", replayDir, err)
	}

	// An empty folder would pass without checking anything.
	if len(files) == 0 {
		t.Fatalf("no histories in %s, so nothing would be checked", replayDir)
	}

	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")

		// Step 2: one subtest per history, so a failure names its file.
		t.Run(name, func(t *testing.T) {
			// Step 2b (public repo): a saved history records the worker's
			// hostname, in its identity and its sticky task queue name.
			// Refuse any that still contain this machine's, so one is never
			// committed by accident. Replay ignores both fields, so scrubbing
			// them is safe.
			host, _ := os.Hostname()

			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("read %s: %v", file, err)
			}

			if host != "" && strings.Contains(string(data), host) {
				t.Fatalf("%s still contains this machine's hostname %q. Scrub it:\n"+
					"  sed -i 's/%s/dev-worker/g' %s", file, host, host, file)
			}

			// Step 3: a fresh replayer, with both workflows registered under
			// the NAMES histories record. Replay matches on the name, exactly
			// as a worker does. The poller is registered too, so a saved
			// poller history would work without touching this test.
			replayer := worker.NewWorkflowReplayer()

			replayer.RegisterWorkflowWithOptions(TFRLifecycleWorkflow,
				workflow.RegisterOptions{Name: activities.LifecycleWorkflowType})

			replayer.RegisterWorkflowWithOptions(TFRPollerWorkflow,
				workflow.RegisterOptions{Name: activities.PollerWorkflowType})

			// Step 4: replay. Any difference between the commands today's
			// code produces and the events in the file is an error. A nil
			// logger means the SDK's default one.
			if err := replayer.ReplayWorkflowHistoryFromJSONFile(nil, file); err != nil {
				t.Errorf("today's code does not agree with the history in %s:\n%v",
					file, err)
			}
		})
	}
}
```

- **The empty-folder check** stops a renamed or deleted directory from turning
  this into a test that always passes.
- **The hostname guard** makes a forgotten `sed` fail on the machine that made
  the capture — before it can be committed. Anywhere else the hostname is
  different and the check passes.
- **Registration is by name.** Histories store `TFRLifecycleWorkflow` as a
  string, which is why Part 8 treated the names as wire format: change the
  registered name and every saved history, and every running workflow, stops
  matching.

#### What replay compares

When the replayer matches the commands today's code produces against the events
in a history, it compares (`internal/internal_task_handlers.go:1573-1610` in SDK
v1.29.1):

- **activities:** their position and their **type name** — not their input, not
  their timeouts;
- **timers:** their position only — **not their duration**.

The diary records "sent a letter" and "set an alarm", not what the letter said or
when the alarm was for.

| A change to workflow code | Replay |
|---|---|
| add or remove a log line | ✅ passes — a log line is not a command |
| change a message's text, or any activity's input | ✅ passes |
| change a timer's duration | ✅ passes |
| add, remove or reorder an activity or a timer | ❌ fails |
| rename an activity's registered name | ❌ fails |

**Passing replay does not mean a change is harmless.** It means running workflows
will not get stuck on it. Whether the new behaviour is *right* is still what the
other tests are for.

Two experiments make the line visible. Add a log line before the announcement,
`s.log.Info("about to announce", "notam_id", in.NotamID)`, and all three
histories still pass. Add an activity there instead:

```go
	// BROKEN ON PURPOSE: a new activity before the announcement.
	if _, err := s.stillInRegion(s.snapshot.TFR); err != nil {
		return err
	}
```

and all three fail, roughly: *history event is ActivityTaskScheduled …
PostMessage, replay command is ScheduleActivityTask … CheckRegion.* The diary
says a letter was sent first; today's checklist says to check the map first. That
is the error a deploy would have produced for every running lifecycle workflow —
caught on your laptop instead.

What replay cannot tell you is how to ship such a change safely. That is
versioning, in `TODO.md` under "Concepts to revisit", and this test is where that
exercise starts: save a history written by the old code into `testdata/replay`,
and watch it fail.

### Check your work

1. `TestLifecyclePostponedStart` fails on the old start-wait — check out the
   commit that added it — and passes on the new one.
2. After the fix the log reads `waiting for the TFR to start` before kickoff and
   `waiting for the TFR to end` after it.
3. Make the doormat look empty: both doormat tests fail, and the log shows
   `Workflow has unhandled signals`.
4. Change the gate to `>= continueAsNewAfterSyncs-1`: the count test reports
   `handed over after 499 syncs, want exactly 500`. If it passes, an assertion has
   been scheduled for after the workflow ends again.
5. `TestReplayHistories` passes; it fails for an activity added before the
   announcement, but not for a log line.
6. No file in `testdata/replay` contains your machine's hostname — the replay
   test refuses one that does.
7. `go test ./... -count=1` is green, with 21 top-level workflow tests.

---

## What to do when it breaks

**`[TMPRL1101] Potential deadlock detected: workflow goroutine "root" didn't
yield for over a second`** — while debugging. Not your bug. The SDK fails any
workflow goroutine that has not yielded within a second, because one that blocks
ties up a worker slot; sitting at a breakpoint looks identical to that. Set
`TEMPORAL_DEBUG=true` to disable the detector:

```bash
TEMPORAL_DEBUG=true go test -v ./internal/workflows/
```

In VS Code it needs to be in two places, because the codelens and F5 read
different config. `.vscode/settings.json`:

```json
{ "go.testEnvVars": { "TEMPORAL_DEBUG": "true" } }
```

and an `"env"` block in each `launch.json` test configuration. Reload the window
afterwards. Leave it on locally; never set it in a deployed worker, where the
detector is a useful guard.

**Non-determinism error.** You changed workflow code while an execution was in
flight, or you read something that varies. Open the history in the UI and
compare what it recorded against what your code now decides.

**Workflow stuck.** Check the UI for a pending activity. Usually a missing
`StartToCloseTimeout`, or a worker not polling the right task queue.

**Activity retrying forever.** Your retry policy has unlimited attempts and the
error is permanent. Classify it:

```go
return temporal.NewNonRetryableApplicationError(msg, "TelegramPermanentError", err)
```

and list that type in `NonRetryableErrorTypes`. A bad token will never succeed;
retrying it into the ground just hides the problem.

**Signal seems lost.** Signals go to a *running* execution. If the workflow
completed first, the signal is dropped. Check whether it was still running.

---

## Stretch work

1. **A query handler.** `workflow.SetQueryHandler` lets you inspect live state
   without touching history — `temporal workflow query --type tfr-state`.
2. **Heartbeats** on the fetch activity, so a hung HTTP call is detected early
   rather than at `StartToCloseTimeout`.
3. **A replay test.** `worker.WorkflowReplayer` runs a real exported history
   against your current code — the sharpest way to catch a determinism
   regression in CI.
4. **Child workflows.** Ask why the poller does *not* use them. (Hint: the
   lifecycle outlives the poll. You would need `ParentClosePolicy: ABANDON`, and
   then dedupe across poll runs gets harder — `SignalWithStart` avoids all of it.)
5. **Rate limiting.** `worker.Options.TaskQueueActivitiesPerSecond` if the FAA
   ever objects to your traffic.

---

## The short version

- Workflows decide; activities act. All I/O in activities.
- Determinism is the constraint everything else follows from. The test is not
  "is this pure?" but "could a replay get a different answer?"
- `workflow.Sleep` for five days is free and survives restarts.
- Derive workflow ids from domain ids and let uniqueness do your dedupe.
- `SignalWithStart` gives dedupe, change detection and delivery in one atomic call.
- Record what you have already done in workflow state; activities are at-least-once.
- Distinguish run-scoped state from workflow-scoped state before ContinueAsNew.
- Test with a simulated clock. Assert liveness, not timeouts.

The reference implementation is on the `tfrBase` branch if you get stuck —
though the bugs in Parts 4, 6, 9 and 11 are all ones I actually shipped into
that branch and had to fix, so reaching them yourself is the point.
