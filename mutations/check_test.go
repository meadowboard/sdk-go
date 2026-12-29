package mutations

import (
	"errors"
	"testing"
)

func TestCheck(t *testing.T) {
	failed := errors.New("network")
	if err := Check(nil, failed); !errors.Is(err, failed) {
		t.Errorf("err = %v, want the request's error", err)
	}
	for _, s := range []Result{{Status: Applied}, {Status: Proposed}} {
		if err := Check(&s, nil); err != nil {
			t.Errorf("%s: %v", s.Status, err)
		}
	}
	reason := "agent.paused"
	var re *ResultError
	if err := Check(&Result{Status: Rejected, ReasonKey: &reason}, nil); !errors.As(err, &re) || re.ReasonKey != reason || re.Status != Rejected {
		t.Errorf("rejected: %v", err)
	}
	if err := Check(&Result{Status: Conflict}, nil); !errors.As(err, &re) || re.Status != Conflict {
		t.Errorf("conflict: %v", err)
	}
}
