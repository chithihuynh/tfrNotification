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
