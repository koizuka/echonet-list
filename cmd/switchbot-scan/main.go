// Command switchbot-scan samples nearby SwitchBot advertisements via BlueZ.
package main

import (
	"echonet-list/internal/switchbot"
	"flag"
	"fmt"
	"os"
	"time"
)

func main() {
	duration := flag.Duration("duration", 30*time.Second, "scan time")
	addresses := flag.Bool("addresses", false, "include Bluetooth addresses in output")
	flag.Parse()
	if *duration <= 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := switchbot.Scan(*duration, *addresses); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
