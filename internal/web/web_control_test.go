package web

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// stubController is a Controller that records what it was asked, so the
// boundary can be pinned before any route exists.
type stubController struct {
	said      []string
	answered  []string
	steered   []string
	recovered []string
}

func (c *stubController) Say(_ context.Context, project, text, by string) (SayResult, error) {
	c.said = append(c.said, project+"|"+text+"|"+by)
	return SayResult{Answer: "ok", Handled: true}, nil
}

func (c *stubController) Answer(_ context.Context, goalID, choice, by string) (string, error) {
	c.answered = append(c.answered, goalID+"|"+choice+"|"+by)
	return "answered", nil
}

func (c *stubController) Steer(_ context.Context, project, action, task, by string) (string, error) {
	c.steered = append(c.steered, project+"|"+action+"|"+task+"|"+by)
	return "steered", nil
}

func (c *stubController) Recover(_ context.Context, goalID, choice, by string) (string, error) {
	c.recovered = append(c.recovered, goalID+"|"+choice+"|"+by)
	return "recovered", nil
}

type stubFeed struct{}

func (stubFeed) Watch() (<-chan struct{}, func()) { return make(chan struct{}), func() {} }

// The boundary types must be usable exactly as later tasks and the daemon
// declare them, so this file fails to compile if one drifts.
var (
	_ Controller = (*stubController)(nil)
	_ StatusFeed = stubFeed{}
)

func TestOptionsCarryTheControllerAndTheStream(t *testing.T) {
	c := &stubController{}
	opts := Options{Controller: c, Stream: stubFeed{}}
	if opts.Controller == nil || opts.Stream == nil {
		t.Fatal("Options dropped the controller or the stream")
	}
	if _, err := opts.Controller.Say(context.Background(), "shop", "add a cart", "Owner"); err != nil {
		t.Fatal(err)
	}
	if len(c.said) != 1 || c.said[0] != "shop|add a cart|Owner" {
		t.Errorf("Say got %v", c.said)
	}
}

func TestSayResultOmitsAnEmptyGoalID(t *testing.T) {
	plain, _ := json.Marshal(SayResult{Answer: "nothing started", Handled: true})
	if strings.Contains(string(plain), "goal_id") {
		t.Errorf("a question's answer carries a goal id: %s", plain)
	}
	started, _ := json.Marshal(SayResult{Answer: "planning", GoalID: "g-1"})
	if !strings.Contains(string(started), `"goal_id":"g-1"`) {
		t.Errorf("a started goal lost its id: %s", started)
	}
}
