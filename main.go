// Command bc-aeps-agent-till-commission is the till for a Banking
// Correspondent / AePS counter: the shop that pays out cash against a
// customer's Aadhaar-authenticated fingerprint, takes deposits, sends money and
// pays bills on BBPS.
//
// It tracks the two balances that move in opposite directions all day — the
// e-value float at the switch and the cash in the drawer — as figures DERIVED
// by replaying an append-only log, warns before the float runs out, snapshots
// the commission on every transaction at the rate in force when it was
// recorded, and closes the day with a cash-versus-wallet tally that refuses to
// call an uncounted day balanced.
//
// It is one binary with no dependencies outside the Go standard library. It
// serves a small web interface on the loopback address and stores everything in
// a plain JSON file on the same machine. IT MAKES NO OUTBOUND NETWORK
// CONNECTION OF ANY KIND: it cannot reach the switch, the BC portal, NPCI or
// any bank, so it can never confirm that a transaction succeeded. Everything in
// it is the agent's own record.
//
// It stores no Aadhaar number, no masked Aadhaar and no biometric data, and it
// refuses to accept anything that looks like an Aadhaar number.
package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

//go:embed web
var webFiles embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on; loopback only unless you deliberately change it")
	data := flag.String("data", "./bc-aeps-agent-till-commission-data.json", "path to the local data file")
	flag.Parse()

	if err := run(*addr, *data); err != nil {
		log.Fatalf("bc-aeps-agent-till-commission: %v", err)
	}
}

func run(addr, data string) error {
	store, err := OpenStore(data)
	if err != nil {
		return err
	}

	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		return fmt.Errorf("could not open the embedded interface: %w", err)
	}

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("could not listen on %s: %w", addr, err)
	}

	server := &http.Server{
		Handler:           NewServer(store, ui),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	out := log.New(os.Stdout, "", 0)
	out.Printf("BC / AePS agent till and commission")
	out.Printf("  open      http://%s", listener.Addr().String())
	out.Printf("  data file %s", store.Path())
	out.Printf("  offline   nothing is sent anywhere and nothing can be confirmed at the switch; stop with Ctrl-C")

	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
