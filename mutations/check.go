package mutations

import (
	"fmt"

	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// ResultError is a mutation the server answered but didn't make: it was
// rejected, or it conflicts with a newer change.
type ResultError struct {
	Status gen.MutationResultStatus
	// ReasonKey says why. It may be empty for a conflict.
	ReasonKey string
}

func (e *ResultError) Error() string {
	return fmt.Sprintf("mutation %s: %s", e.Status, e.ReasonKey)
}

// Check turns a mutation's answer into an error unless it was applied or
// proposed. It takes the results of Submit and the typed helpers:
//
//	res, err := mutations.SetStatus(ctx, c, args)
//	if err := mutations.Check(res, err); err != nil { ... }
func Check(res *Result, err error) error {
	if err != nil {
		return err
	}
	if res.Status == Applied || res.Status == Proposed {
		return nil
	}
	e := &ResultError{Status: res.Status}
	if res.ReasonKey != nil {
		e.ReasonKey = *res.ReasonKey
	}
	return e
}
