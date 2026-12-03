// application.go assembles plugins and runs control or monitoring cycles.

// Package application assembles configured plugins and runs controller cycles.
package application

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/srogerf/airthings-alexa-controller/api"
	"github.com/srogerf/airthings-alexa-controller/src/config"
	"github.com/srogerf/airthings-alexa-controller/src/controller"
)

type Application struct {
	Controller controller.Controller
	Rules      []controller.Interaction
	timeout    time.Duration
	log        *slog.Logger
	telemetry  *telemetry
	commands   *commandLifecycle
	health     map[healthKey]ruleHealth
	statePath  string
	lockPath   string
	activeMu   sync.Mutex
}

func Load(path string, log *slog.Logger) (*Application, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	loaded, err := LoadPlugins(cfg)
	if err != nil {
		return nil, err
	}
	app, err := New(cfg, loaded, log)
	if err != nil {
		return nil, err
	}
	app.lockPath, err = configurationLockPath(path)
	if err != nil {
		return nil, err
	}
	return app, nil
}
func New(cfg config.File, loaded map[string]api.Plugin, log *slog.Logger) (*Application, error) {
	timeout, age, err := cfg.Durations()
	if err != nil {
		return nil, err
	}
	c := controller.Controller{Plugins: loaded, MaxReadingAge: age}
	if err := c.ValidateInteractions(cfg.Interactions); err != nil {
		return nil, err
	}
	confirmation, err := cfg.ConfirmationDuration()
	if err != nil {
		return nil, err
	}
	for _, rule := range cfg.Interactions {
		if !rule.Enabled {
			continue
		}
		if inspector, ok := loaded[rule.Write.Plugin].(api.CommandInspector); ok {
			if _, err := inspector.DescribeCommand(api.Command{Destination: rule.Write.Destination, Action: rule.Write.Action}); err != nil {
				return nil, err
			}
		}
	}
	if log == nil {
		log = slog.Default()
	}
	t := newTelemetry(log)
	commands := newCommandLifecycle(confirmation)
	return &Application{Controller: c, Rules: cfg.Interactions, timeout: timeout, log: log, telemetry: t, commands: commands}, nil
}
func (a *Application) Evaluate(ctx context.Context) ([]controller.Decision, error) {
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	return a.Controller.EvaluateInteractions(ctx, a.Rules)
}
func (a *Application) Once(ctx context.Context) error {
	return a.withActiveLock(func() error { return a.cycle(ctx, a.Rules) })
}
func (a *Application) cycle(ctx context.Context, rules []controller.Interaction) error {
	return a.observedCycle(ctx, rules, false)
}
func (a *Application) observedCycle(ctx context.Context, rules []controller.Interaction, monitor bool) error {
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	batch := a.newBatch(rules, monitor)
	var err error
	if monitor {
		var decisions []controller.Decision
		decisions, err = batch.controller.EvaluateInteractions(ctx, rules)
		if err == nil {
			batch.telemetry.logDecisions(decisions)
		}
	} else {
		err = batch.controller.RunInteractions(ctx, rules)
	}
	if err == nil {
		batch.observeRemaining(ctx)
	}
	if parent.Err() == nil {
		a.recordBatchHealth(rules, monitor, err, time.Now())
	}
	if a.statePath != "" {
		if saveErr := a.saveState(a.statePath); saveErr != nil {
			a.log.Error("state_save_failed", "error", saveErr)
			return saveErr
		}
	}
	if err != nil {
		a.log.Error("cycle_failed", "error", err)
		return err
	}
	enabled := 0
	for _, rule := range rules {
		if rule.Enabled {
			enabled++
		}
	}
	a.log.Info("cycle_complete", "enabled_interactions", enabled)
	if enabled == 0 && !monitor {
		a.log.Warn("no_enabled_interactions", "monitor_only", false)
	}
	return nil
}

// Run serializes cycles, reuses loaded plugin sessions, and never catches up
// missed intervals with bursts. Failures wait until the next configured cadence.
func (a *Application) Run(ctx context.Context) error {
	return a.withActiveLock(func() error { return a.run(ctx, false) })
}

// Monitor evaluates all rules on their configured intervals, without writes or
// changing their enabled flags. It uses the same evaluator and freshness checks.
func (a *Application) Monitor(ctx context.Context) error {
	return a.run(ctx, true)
}
func (a *Application) run(ctx context.Context, monitor bool) error {
	rules := append([]controller.Interaction(nil), a.Rules...)
	if monitor {
		for i := range rules {
			rules[i].Enabled = true // Only selects the monitoring schedule, never execution.
		}
	}
	schedule := newSchedule(rules)
	a.log.Info("controller_started", "scheduled_interactions", len(schedule.rules), "monitor_only", monitor)
	if len(schedule.rules) == 0 {
		a.log.Warn("no_enabled_interactions", "monitor_only", monitor)
	}
	defer a.log.Info("controller_stopped")
	for {
		if ctx.Err() != nil {
			return nil
		}
		due, delay := schedule.due(time.Now())
		if len(due) == 0 {
			if len(schedule.rules) == 0 {
				<-ctx.Done()
				return nil
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			continue
		}
		// Failures are logged by cycle; no same-cycle retry is performed.
		_ = a.observedCycle(ctx, due, monitor)
		schedule.completed(time.Now(), due)
	}
}
