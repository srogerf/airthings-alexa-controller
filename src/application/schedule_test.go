package application

import (
	"github.com/srogerf/airthings-alexa-controller/src/controller"
	"testing"
	"time"
)

func TestScheduleCadenceAndNoCatchupBurst(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s := newSchedule([]controller.Interaction{{Name: "first", Enabled: true, Interval: "5m"}, {Name: "second", Enabled: true, Interval: "10m"}, {Name: "disabled", Enabled: false, Interval: "1s"}})
	due, _ := s.due(now)
	if len(due) != 2 {
		t.Fatal("only enabled rules must be initially due together")
	}
	s.completed(now, due)
	if due, delay := s.due(now.Add(4 * time.Minute)); len(due) != 0 || delay != time.Minute {
		t.Error("scheduler must wait for the next configured rule cadence")
	}
	due, _ = s.due(now.Add(5 * time.Minute))
	if len(due) != 1 || due[0].Name != "first" {
		t.Fatal("different interaction intervals must be respected")
	}
	s.completed(now.Add(5*time.Minute), due)
	due, _ = s.due(now.Add(30 * time.Minute))
	if len(due) != 2 {
		t.Fatal("overdue rules must form one batch, not a replay queue")
	}
	s.completed(now.Add(30*time.Minute), due)
	if due, delay := s.due(now.Add(30 * time.Minute)); len(due) != 0 || delay != 5*time.Minute {
		t.Error("completed work must schedule from completion and avoid catchup bursts")
	}
}
