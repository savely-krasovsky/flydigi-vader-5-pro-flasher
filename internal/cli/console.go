package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/firmware"
	"github.com/savely-krasovsky/flydigi-vader-5-pro-flasher/internal/out"
)

// confirm asks the user to type a phrase that names the image. An interrupt
// of ctx ends the wait.
func confirm(ctx context.Context, img *firmware.Image) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("flash asks for a confirmation and needs a console to type it in")
	}

	challenge := fmt.Sprintf("FLASH %s %x", img.Target, img.Digest[:4])
	fmt.Fprintf(out.Stdout, "Experimental firmware update. A failed update may leave the device unusable.\nClose games and controller apps. Keep the USB connection and power stable.\nType %q to write: ", challenge)

	answer := make(chan string, 1)

	go func() {
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		answer <- strings.TrimRight(line, "\r\n")
	}()

	select {
	case <-ctx.Done():
		return errors.New("cancelled; nothing was written")
	case line := <-answer:
		if line == challenge {
			return nil
		}

		return errors.New("the phrase did not match; nothing was written")
	}
}
