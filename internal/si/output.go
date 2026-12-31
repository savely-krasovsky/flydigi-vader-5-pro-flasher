package si

import (
	"io"
	"os"
)

// messages receives the progress messages and the result markers of the package.
var messages io.Writer = os.Stdout
