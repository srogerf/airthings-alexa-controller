// schedule.go selects due rules and schedules their next run without catch-up bursts.

package application

import (
	"github.com/srogerf/airthings-alexa-controller/src/controller"
	"time"
)

type schedule struct {
	rules     []controller.Interaction
	intervals map[string]time.Duration
	next      map[string]time.Time
}

func newSchedule(rules []controller.Interaction) *schedule {
	s := &schedule{intervals: map[string]time.Duration{}, next: map[string]time.Time{}}
	for _, rule := range rules {
		if rule.Enabled {
			s.rules = append(s.rules, rule)
			s.intervals[rule.Name], _ = time.ParseDuration(rule.Interval)
		}
	}
	return s
}
func (s *schedule) due(now time.Time) ([]controller.Interaction, time.Duration) {
	due := []controller.Interaction{}
	var earliest time.Time
	for _, rule := range s.rules {
		when := s.next[rule.Name]
		if !now.Before(when) {
			due = append(due, rule)
			continue
		}
		if earliest.IsZero() || when.Before(earliest) {
			earliest = when
		}
	}
	if len(due) > 0 || earliest.IsZero() {
		return due, 0
	}
	return due, earliest.Sub(now)
}
func (s *schedule) completed(now time.Time, rules []controller.Interaction) {
	for _, rule := range rules {
		s.next[rule.Name] = now.Add(s.intervals[rule.Name])
	}
}
