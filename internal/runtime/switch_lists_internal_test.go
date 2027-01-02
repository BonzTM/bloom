package runtime

import (
	"context"
	"testing"

	"github.com/BonzTM/bloom/internal/core"
)

// countedBlocks blocks everything, and counts the questions.
type countedBlocks struct {
	core.BlockedReleases

	questions int
}

func (c *countedBlocks) BlockedFingerprints(_ context.Context, fingerprints []string) ([]string, error) {
	c.questions++
	return fingerprints, nil
}

type fixedSwitch bool

func (f fixedSwitch) ModuleState(context.Context, string) (core.ModuleState, error) {
	return core.ModuleState{On: bool(f)}, nil
}

// While the module downloaders is off, nobody asks which results are blocked.
func TestMarksAskNothingWhileTheModuleIsOff(t *testing.T) {
	t.Parallel()
	for on, want := range map[bool]int{false: 0, true: 1} {
		blocks := &countedBlocks{}
		marks, err := gatedMarks{gate: trialGate(fixedSwitch(on)), blocks: blocks}.BlockedFingerprints(t.Context(), []string{"print"})
		if err != nil || blocks.questions != want || len(marks) != want {
			t.Errorf("the module is on: %t, %d questions, %d marks, %v, want %d", on, blocks.questions, len(marks), err, want)
		}
	}
}
