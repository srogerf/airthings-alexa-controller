// health.go records per-rule failures and two-hour outage and recovery transitions.

package application

import (
	"errors"
	"time"

	"github.com/srogerf/airthings-alexa-controller/src/controller"
)

const failureAlertAfter = 2 * time.Hour

type healthKey struct {
	rule    string
	monitor bool
}

type ruleHealth struct {
	CheckedAt           time.Time  `json:"checked_at"`
	LastSuccessfulCycle *time.Time `json:"last_successful_cycle"`
	FirstFailureAt      *time.Time `json:"first_failure_at"`
	ConsecutiveFailures uint64     `json:"consecutive_failures"`
	Alerted             bool       `json:"alerted"`
}

// A failed batch marks every scheduled participant as unsuccessful, including
// rules whose execution was aborted. Other schedules cannot reset that outage.
func (a *Application) recordHealth(rules []controller.Interaction, monitor bool, err error, now time.Time) {
	if a.health == nil {
		a.health = map[healthKey]ruleHealth{}
	}
	for _, rule := range rules {
		if !rule.Enabled && !monitor {
			continue
		}
		key := healthKey{rule.Name, monitor}
		state := a.health[key]
		wasAlerted := state.Alerted
		if err == nil {
			state = ruleHealth{LastSuccessfulCycle: &now}
		} else {
			if state.FirstFailureAt == nil {
				state.FirstFailureAt = &now
			}
			state.ConsecutiveFailures++
			state.Alerted = now.Sub(*state.FirstFailureAt) >= failureAlertAfter
		}
		state.CheckedAt = now
		a.health[key] = state
		fields := []any{"rule", rule.Name, "monitor_only", monitor,
			"last_successful_cycle", state.LastSuccessfulCycle, "first_failure_at", state.FirstFailureAt,
			"consecutive_failures", state.ConsecutiveFailures, "alerted", state.Alerted}
		a.log.Info("cycle_health", fields...)
		if state.Alerted && !wasAlerted {
			a.log.Error("controller_unhealthy", fields...)
		} else if wasAlerted && !state.Alerted {
			a.log.Info("controller_recovered", fields...)
		}
	}
}

func (a *Application) recordBatchHealth(rules []controller.Interaction, monitor bool, err error, now time.Time) {
	for _, rule := range rules {
		ruleErr := err
		if !monitor {
			target := writeTarget{rule.Write.Plugin, rule.Write.Destination}
			pending, expired, changed := a.commands.checkDeadline(target, now)
			if expired {
				ruleErr = errors.New("accepted command did not reach its expected reported state before the confirmation deadline")
				if changed {
					a.telemetry.recordOverdue(target, pending)
				}
			}
		}
		a.recordHealth([]controller.Interaction{rule}, monitor, ruleErr, now)
	}
}
