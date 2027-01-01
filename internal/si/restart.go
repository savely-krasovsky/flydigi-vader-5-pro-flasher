package si

import (
	"errors"
	"fmt"
)

// restartInterrupted is a failure of the restart request itself, after the
// loader was identified. The chip may leave USB before it answers the
// request, so this failure does not say whether the firmware started.
type restartInterrupted struct {
	err error
}

func (e *restartInterrupted) Error() string { return e.err.Error() }

func (e *restartInterrupted) Unwrap() error { return e.err }

// restartOutcome reports an interrupted restart request instead of failing on
// it. Any other failure means that no restart was requested.
func restartOutcome(err error) error {
	var interrupted *restartInterrupted
	if !errors.As(err, &interrupted) {
		return err
	}

	fmt.Fprintf(messages, "The loader did not answer the restart request (%v). "+
		"It usually leaves USB first. Run inspect to see the controller.\n", err)

	return nil
}
