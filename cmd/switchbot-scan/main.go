// Command switchbot-scan samples nearby SwitchBot advertisements via BlueZ.
package main

import (
	"echonet-list/internal/switchbot"
	"flag"
	"fmt"
	"net"
	"os"
	"time"
)

func main() {
	duration := flag.Duration("duration", 30*time.Second, "scan time")
	addresses := flag.Bool("addresses", false, "include Bluetooth addresses in output")
	meter := flag.String("meter", "", "confirmed meter address for manufacturer-only advertisements")
	flag.Parse()
	var confirmed net.HardwareAddr
	if *meter != "" {
		addr, err := net.ParseMAC(*meter)
		if err != nil || len(addr) != 6 {
			fmt.Fprintln(os.Stderr, "expected a six-byte meter address")
			os.Exit(2)
		}
		confirmed = addr
	}
	if *duration <= 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := switchbot.Scan(*duration, *addresses, confirmed); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
