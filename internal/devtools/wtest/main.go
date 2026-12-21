package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"time"

	"github.com/Malzu22/flick/third_party/wormhole/rendezvous/rendezvousservertest"
	"github.com/Malzu22/flick/third_party/wormhole/wormhole"
)

func main() {
	ts := rendezvousservertest.NewServer()
	defer ts.Close()
	mk := func() *wormhole.Client {
		return &wormhole.Client{RendezvousURL: ts.WebSocketURL(), TransitRelayAddress: "127.0.0.1:1", PassPhraseComponentLength: 2}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	data := bytes.Repeat([]byte("flick"), 2_000_000)
	code, res, err := mk().SendFile(ctx, "x.bin", bytes.NewReader(data))
	fmt.Println("code", code, err)
	go func() { r := <-res; fmt.Println("send result:", r.OK, r.Error) }()
	msg, err := mk().Receive(ctx, code)
	fmt.Println("recv", err)
	if err == nil {
		b, err := io.ReadAll(msg)
		fmt.Println("read", len(b), err, bytes.Equal(b, data))
	}
	time.Sleep(2 * time.Second)
}
