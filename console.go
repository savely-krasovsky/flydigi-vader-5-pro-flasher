package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"
)

func confirm(img *image) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("flash requires an interactive console")
	}

	challenge := fmt.Sprintf("FLASH %s %x", img.target, img.digest[:4])
	fmt.Printf("Experimental firmware update. A failed update may leave the device unusable.\nClose games and controller apps. Keep the USB connection and power stable.\nType %q to write: ", challenge)

	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil || strings.TrimRight(line, "\r\n") != challenge {
		return errors.New("cancelled before update mode")
	}

	return nil
}
