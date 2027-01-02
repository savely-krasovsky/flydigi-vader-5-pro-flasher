package si

import (
	"io"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
)

// messages receives everything the package tells the user.
var messages io.Writer = out.Stdout
