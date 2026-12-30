// Command wukor-nats serves the plugin over Wukor v1 stdio.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/internal/strict"
	plugin "github.com/ablozhou/wukor/plugins/nats"
	v1 "github.com/ablozhou/wukor/protocol/v1"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: wukor-nats config.json")
		os.Exit(2)
	}
	data, err := os.ReadFile(os.Args[1])
	var cfg plugin.Config
	if err != nil || strict.Decode(data, &cfg) != nil {
		fmt.Fprintln(os.Stderr, "invalid NATS configuration")
		os.Exit(1)
	}
	if err := serve(cfg, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type frame struct {
	Type, Session, Instance, ID string
	Wire                        int
	Generation                  uint64
	Settings                    json.RawMessage
	Capability                  contract.Capability
	Input                       json.RawMessage
	Timeout                     int64 `json:"timeout_ms"`
}

func serve(cfg plugin.Config, src io.Reader, dst io.Writer) error {
	send := func(v any) error {
		b, err := v1.Encode(v)
		if err != nil {
			return err
		}
		_, err = dst.Write(b)
		return err
	}
	reader := bufio.NewReaderSize(src, v1.MaxFrame)
	var hello, config frame
	if v1.Read(reader, &hello) != nil || hello.Type != "hello" || hello.Wire != 1 || hello.Session == "" {
		return v1.ErrFrame
	}
	if err := send(map[string]any{"type": "ready", "wire": 1, "plugin": plugin.ID, "release": plugin.Release,
		"session": hello.Session, "generation": hello.Generation, "provides": plugin.Capabilities()}); err != nil {
		return err
	}
	var settings struct{}
	if v1.Read(reader, &config) != nil || config.Type != "configure" || strict.Decode(config.Settings, &settings) != nil {
		return v1.ErrFrame
	}
	inst, err := plugin.Start(context.Background(), cfg)
	if err != nil {
		return err
	}
	defer inst.Stop(context.Background())
	if err := send(map[string]string{"type": "configured"}); err != nil {
		return err
	}

	// Keep reading control frames during a blocking receive or request.
	frames := make(chan frame)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(frames)
		for {
			var f frame
			if v1.Read(reader, &f) != nil {
				return
			}
			select {
			case frames <- f:
			case <-done:
				return
			}
			if f.Type == "stop" {
				return
			}
		}
	}()
	replies := make(chan contract.Result, 1)
	var active string
	var abort context.CancelFunc
	for {
		select {
		case f, ok := <-frames:
			if !ok {
				if abort != nil {
					abort()
				}
				return io.ErrUnexpectedEOF
			}
			switch f.Type {
			case "call":
				if active != "" || f.ID == "" || f.Timeout <= 0 || f.Timeout > int64((1<<63-1)/time.Millisecond) {
					return v1.ErrFrame
				}
				active = f.ID
				ctx, stop := context.WithTimeout(context.Background(), time.Duration(f.Timeout)*time.Millisecond)
				abort = stop
				go func() {
					replies <- inst.Invoke(ctx, contract.Request{ID: f.ID, Capability: f.Capability, Input: f.Input})
				}()
			case "cancel":
				if abort != nil && active == f.ID {
					abort()
				}
			case "stop":
				if abort != nil {
					abort()
				}
				return send(map[string]string{"type": "stopped"})
			default:
				return errors.New("unexpected control frame")
			}
		case r := <-replies:
			abort()
			abort = nil
			reply := map[string]any{"type": "result", "id": active, "code": r.Code}
			if r.Code == "OK" {
				reply["output"] = r.Output
			}
			if err := send(reply); err != nil {
				return err
			}
			active = ""
		}
	}
}
