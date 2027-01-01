package si

import (
	"errors"
	"fmt"
	"testing"
)

func TestRestartOutcome(t *testing.T) {
	refused := errors.New("not the expected SI loader")
	if err := restartOutcome(refused); !errors.Is(err, refused) {
		t.Fatalf("a refusal before the request was lost: %v", err)
	}

	sent := fmt.Errorf("locked: %w", &restartInterrupted{errors.New("semaphore timeout")})
	if err := restartOutcome(sent); err != nil {
		t.Fatalf("an interrupted request failed the command: %v", err)
	}

	if err := restartOutcome(nil); err != nil {
		t.Fatal(err)
	}
}
