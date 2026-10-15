// Command nilmap is a scratch program for understanding why maps need make()
// and what a nil map can and cannot do.
//
// Run it with:
//
//	go run ./cmd/scratch
//
// It is not part of the service. Delete it when it has served its purpose.
package main

import "fmt"

func main() {
	demoNilMapReadsAreFine()
	demoNilMapWritesPanic()
	demoMakeFixesIt()
	demoNewDoesNotFixIt()
	demoHashabilityIsSeparate()
	demoSliceContrast()
	demoWhatPostedStepsDoes()
}

// --- 1 -----------------------------------------------------------------------

// A nil map supports every READ operation. None of this panics, because
// "an empty map contains nothing" is a perfectly answerable question.
func demoNilMapReadsAreFine() {
	header("1. a nil map answers every read")

	var m map[string]int64

	fmt.Printf("m == nil      -> %v\n", m == nil)
	fmt.Printf("len(m)        -> %d\n", len(m))

	// The two-value form of a map index. ok reports whether the key was there.
	id, ok := m["ended"]
	fmt.Printf("m[\"ended\"]     -> %d, ok=%v\n", id, ok)

	// The one-value form gives the zero value of the VALUE type, which for
	// int64 is 0. That is why a plain lookup cannot distinguish "absent" from
	// "present and zero", and why post() uses the two-value form.
	fmt.Printf("m[\"missing\"]   -> %d\n", m["missing"])

	// Ranging over nil runs zero iterations.
	count := 0
	for range m {
		count++
	}
	fmt.Printf("iterations    -> %d\n", count)

	// Deleting from nil is defined as a no-op. Not a panic.
	delete(m, "ended")
	fmt.Println("delete(m, \"ended\") -> no panic, no effect")
}

// --- 2 -----------------------------------------------------------------------

// A WRITE is the one thing a nil map cannot do.
//
// The reason is mechanical. `m[k] = v` compiles to a runtime call that receives
// the VALUE of m, which is a nil pointer. To succeed it would have to allocate
// a hash table and store that table's address back into your variable m — but
// it was handed the pointer, not the address of the variable holding it. It has
// no way to reach back and fix m. So it panics instead of silently losing data.
func demoNilMapWritesPanic() {
	header("2. a nil map cannot be written to")

	var m map[string]int64

	mustPanic("m[\"ended\"] = 1003", func() {
		m["ended"] = 1003
	})
}

// --- 3 -----------------------------------------------------------------------

// make allocates the hash table and returns a map value pointing at it.
func demoMakeFixesIt() {
	header("3. make allocates the table")

	m := make(map[string]int64)

	fmt.Printf("m == nil      -> %v   (an EMPTY map, not a nil one)\n", m == nil)

	m["new"] = 1001
	m["active"] = 1002
	m["ended"] = 1003

	fmt.Printf("len(m)        -> %d\n", len(m))

	id, ok := m["active"]
	fmt.Printf("m[\"active\"]    -> %d, ok=%v\n", id, ok)

	// A nil map and an empty map behave identically for every read. The only
	// way to tell them apart is == nil. This is why a missing make() is such a
	// quiet bug: everything looks right until the first write.
	var nilMap map[string]int64
	emptyMap := make(map[string]int64)

	fmt.Printf("\nnil vs empty, as far as reads can tell:\n")
	fmt.Printf("  len:        nil=%d  empty=%d\n", len(nilMap), len(emptyMap))
	fmt.Printf("  lookup ok:  nil=%v  empty=%v\n",
		lookupOK(nilMap, "zzz"), lookupOK(emptyMap, "zzz"))
	fmt.Printf("  == nil:     nil=%v  empty=%v   <- the only difference\n",
		nilMap == nil, emptyMap == nil)
}

func lookupOK(m map[string]int64, k string) bool {
	_, ok := m[k]
	return ok
}

// --- 4 -----------------------------------------------------------------------

// new is the wrong tool. It allocates storage for the map HEADER and leaves
// that header at its zero value, which is nil. You end up with a pointer to a
// nil map: one more level of indirection, same panic.
func demoNewDoesNotFixIt() {
	header("4. new allocates the wrong thing")

	m := new(map[string]int64) // type is *map[string]int64

	fmt.Printf("m             -> %T\n", m)
	fmt.Printf("*m == nil     -> %v   (the map itself is still nil)\n", *m == nil)

	mustPanic("(*m)[\"ended\"] = 1003", func() {
		(*m)["ended"] = 1003
	})

	// To make it usable you would have to make() through the pointer, at which
	// point the pointer was pointless.
	*m = make(map[string]int64)
	(*m)["ended"] = 1003
	fmt.Printf("after *m = make(...): (*m)[\"ended\"] = %d\n", (*m)["ended"])
}

// --- 5 -----------------------------------------------------------------------

// Hashability is about the KEY TYPE and is checked at compile time. It has
// nothing to do with nil. These two questions are easy to conflate:
//
//	"is map[string]int64 a legal type?"   <- hashability. yes, string is comparable.
//	"does this map variable have a table?" <- nil-ness. only make() answers yes.
//
// A nil map[string]int64 is a legal, fully-typed map whose key type hashes
// fine. It just has nowhere to put anything.
func demoHashabilityIsSeparate() {
	header("5. hashability is a compile-time property of the KEY type")

	// Legal key types: anything comparable with ==.
	_ = map[string]int{}         // string
	_ = map[int]bool{}           // int
	_ = map[[2]int]string{}      // array of comparable
	_ = map[struct{ A, B int }]bool{} // struct of comparable fields

	fmt.Println("legal key types:    string, int, bool, pointers, channels,")
	fmt.Println("                    interfaces, arrays and structs whose")
	fmt.Println("                    fields are all comparable")
	fmt.Println()
	fmt.Println("ILLEGAL key types:  slices, maps, functions")
	fmt.Println("                    -- these do not support ==")
	fmt.Println()
	fmt.Println("Uncomment the line below to see the compile error:")
	fmt.Println("   invalid map key type []string")

	// _ = map[[]string]int{}
	//     ^ does not compile: invalid map key type []string
	//
	// Note this is a COMPILE error, not a panic. A nil map is the opposite:
	// it compiles perfectly and fails at run time.

	var legalButNil map[string]int64
	fmt.Printf("\nvar legalButNil map[string]int64\n")
	fmt.Printf("  type is valid, key type hashes fine, and yet: nil=%v\n",
		legalButNil == nil)
}

// --- 6 -----------------------------------------------------------------------

// Slices are the instructive contrast. A nil slice CAN be appended to, because
// append returns a new slice and YOU do the storing. The assignment back into s
// is what the map case has no equivalent of.
func demoSliceContrast() {
	header("6. why a nil slice works but a nil map does not")

	var s []string
	fmt.Printf("var s []string     -> nil=%v len=%d\n", s == nil, len(s))

	s = append(s, "first") // works: append allocates and RETURNS the new slice
	fmt.Printf("s = append(s, ...) -> %v len=%d\n", s, len(s))

	fmt.Println()
	fmt.Println("append can allocate because the caller assigns the result:")
	fmt.Println("    s = append(s, x)      <- you store it")
	fmt.Println("A map write has no result to assign:")
	fmt.Println("    m[k] = v              <- nothing comes back")
	fmt.Println("so the runtime cannot hand you a freshly allocated table.")

	// Indexing a nil slice still fails, for the same reason as a map write:
	// there is no backing array.
	var empty []string
	mustPanic("empty[0] = \"x\"", func() {
		empty[0] = "x"
	})
}

// --- 7 -----------------------------------------------------------------------

// What all this means for lifecycleState.postedSteps.
func demoWhatPostedStepsDoes() {
	header("7. postedSteps, with and without make")

	fmt.Println("WITHOUT make:")
	var broken map[string]int64

	// The lookup in post() works. It reports a miss, so post proceeds to call
	// the activity. Telegram receives the message.
	if _, ok := broken["new"]; !ok {
		fmt.Println("  lookup: miss -> post calls the activity -> Telegram gets it")
	}
	// And then recording the result blows up, AFTER the side effect landed.
	mustPanic("  broken[\"new\"] = 1001", func() {
		broken["new"] = 1001
	})
	fmt.Println("  the message was sent and the record was lost.")
	fmt.Println("  in a workflow that panic is a task failure, which Temporal")
	fmt.Println("  retries -- so it announces again, and again.")

	fmt.Println("\nWITH make:")
	working := make(map[string]int64)

	if _, ok := working["new"]; !ok {
		fmt.Println("  lookup: miss -> post calls the activity")
		working["new"] = 1001
		fmt.Printf("  recorded: working[\"new\"] = %d\n", working["new"])
	}
	if id, ok := working["new"]; ok {
		fmt.Printf("  second call: hit -> return %d without calling the activity\n", id)
	}
}

// --- helpers -----------------------------------------------------------------

func header(title string) {
	fmt.Printf("\n=== %s ===\n", title)
}

// mustPanic runs f, expecting it to panic, and prints what happened. recover
// only works inside a deferred function, so the defer must be set up before f
// is called.
func mustPanic(label string, f func()) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Printf("%s -> PANIC: %v\n", label, r)
			return
		}
		fmt.Printf("%s -> no panic (unexpected)\n", label)
	}()
	f()
}
