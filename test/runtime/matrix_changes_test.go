//go:build runtime

package runtime_test

import (
	"testing"

	"github.com/BonzTM/bloom/test/runtime/records"
)

// TestOnlyTheAlertAboutStuckSendsPasses: a call that changes another alert must still show.
func TestOnlyTheAlertAboutStuckSendsPasses(t *testing.T) {
	for kind, passes := range map[string]bool{"sends_stuck": true, "service_fails": false, "backup_fails": false, "of_a_later_version": false} {
		row := records.Row{"kind": "'" + kind + "'", "counted_ms": "0"}
		for _, change := range []records.Difference{
			{Table: "alerts", What: records.NewRow, After: row},
			{Table: "alerts", What: records.LostRow, Before: row},
			{Table: "alerts", What: records.Changed, Column: "counted_ms", Before: row, After: row},
		} {
			if unrelated(change) != passes {
				t.Errorf("%s, %s: passes = %t", kind, change.What, !passes)
			}
		}
	}
	if row := (records.Row{"kind": "'sends_stuck'"}); unrelated(records.Difference{Table: "downloads", What: records.NewRow, After: row}) {
		t.Error("another table passes")
	}
}
