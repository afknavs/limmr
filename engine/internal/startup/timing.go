// Package startup keeps readiness independent of stores and their backfills.
package startup

import (
	"context"
	"time"
)

// Observer receives fixed stage names and durations, never database values/errors.
// A zero duration announces stage entry; completion always has a positive duration.
type Observer func(stage string, elapsed time.Duration)

type Stepper func(stage string, work func() error) error

// Stop between stages, after the previous stage has returned its resources to its caller.
func (step Stepper) WithContext(ctx context.Context) Stepper {
	return func(stage string, work func() error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return step(stage, work)
	}
}

func (observer Observer) Step(stage string, work func() error) error {
	return Measure(observer, stage, work)
}

func Measure(observer Observer, stage string, work func() error) error {
	if observer != nil {
		observer(stage, 0)
	}
	start := time.Now()
	err := work()
	if observer != nil {
		observer(stage, time.Since(start))
	}
	return err
}
