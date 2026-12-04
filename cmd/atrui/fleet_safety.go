package main

import (
	"context"

	"github.com/koryei/atrui/internal/web"
)

// RollbackGoal and ShipGoal make the fleet a web.Safety: the dashboard's
// one-tap controls reach the project that owns the goal.

func (sw *fleet) RollbackGoal(ctx context.Context, goalID, by string) (string, error) {
	run, ok := sw.runOfGoal(goalID)
	if !ok {
		return "", web.ErrNotFound
	}
	return run.orch.rollbackGoal(ctx, goalID, by)
}

func (sw *fleet) ShipGoal(ctx context.Context, goalID, by string) (string, error) {
	run, ok := sw.runOfGoal(goalID)
	if !ok {
		return "", web.ErrNotFound
	}
	return run.orch.shipGoal(ctx, goalID, by)
}

// runOfGoal finds the project a goal belongs to.
func (sw *fleet) runOfGoal(goalID string) (*projectRun, bool) {
	for _, r := range sw.runs {
		if _, ok := newGoalLog(r.dir).find(goalID); ok {
			return r, true
		}
	}
	return nil, false
}
