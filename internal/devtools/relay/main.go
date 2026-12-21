// Command relay runs a local test rendezvous server (development only).
package main

import (
	"fmt"
	"os"
	"os/signal"

	"github.com/Malzu22/flick/third_party/wormhole/rendezvous/rendezvousservertest"
)

func main() {
	ts := rendezvousservertest.NewServer()
	fmt.Println(ts.WebSocketURL())
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt)
	<-c
}
