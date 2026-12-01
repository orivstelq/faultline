package execute

import (
	"math/rand/v2"
	"time"

	"github.com/orivstelq/faultline/internal/scenario"
)

const PlannerVersion = 1

// BuildPlan validates the scenario and computes its schedule without I/O.
func BuildPlan(s scenario.Scenario) (Plan, error) {
	if err := s.Validate(); err != nil {
		return Plan{}, err
	}
	return makePlan(s.Execution), nil
}

// Plan contains scheduling metadata only. Each ID is the original, one-based
// body-list position or repetition number, even after a shuffle.
type Plan struct {
	Entries        []PlanEntry
	Seed           *uint64
	Concurrency    int
	InitialDelay   time.Duration
	BetweenBatches time.Duration
}

type PlanEntry struct {
	ID, Sequence, Batch int
	Delay               time.Duration
}

func makePlan(e scenario.Execution) Plan {
	plan := Plan{
		Entries:        make([]PlanEntry, int(e.RequestCount)),
		Concurrency:    int(e.Concurrency),
		InitialDelay:   time.Duration(e.InitialDelay),
		BetweenBatches: time.Duration(e.BetweenRequests),
	}
	for i := range plan.Entries {
		plan.Entries[i].ID = i + 1
	}

	var random *rand.Rand
	if e.Schedule.Seed != nil {
		seed := uint64(*e.Schedule.Seed)
		plan.Seed = &seed
		random = rand.New(rand.NewPCG(seed, 0))
	}
	if e.Schedule.Order == "shuffle" {
		random.Shuffle(len(plan.Entries), func(i, j int) {
			plan.Entries[i], plan.Entries[j] = plan.Entries[j], plan.Entries[i]
		})
	}
	for i := range plan.Entries {
		entry := &plan.Entries[i]
		entry.Sequence = i + 1
		entry.Batch = i/plan.Concurrency + 1
		switch {
		case e.Schedule.Delays != nil:
			entry.Delay = time.Duration(e.Schedule.Delays[i])
		case e.Schedule.MaxJitter != nil:
			entry.Delay = time.Duration(random.Int64N(int64(*e.Schedule.MaxJitter) + 1))
		}
	}
	return plan
}
