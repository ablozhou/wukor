package main

import (
	"context"
	"fmt"
	"github.com/ablozhou/wukor"
	"github.com/ablozhou/wukor/examples/redact"
	"log"
)

func main() {
	opts, err := redact.Options(".", false)
	if err != nil {
		log.Fatal(err)
	}
	h, err := wukor.New(opts)
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	defer h.Close(ctx)
	plan, err := h.Preview(ctx, []byte(`{"revision":0,"instances":[{"scope":"/app","name":"log","plugin":"example.mask-go","release":"1.0.0"}],"bindings":[{"scope":"/app","consumer":"logger","capability":"text.redact.v1"}]}`))
	if err != nil {
		log.Fatal(err)
	}
	if _, err = h.Apply(ctx, plan.ID); err != nil {
		log.Fatal(err)
	}
	r := h.Caller("/app", "logger").Call(ctx, redact.Cap, []byte(`{"text":"order 123 and 456"}`))
	if r.Code != "OK" {
		log.Fatal(r.Code)
	}
	fmt.Println(string(r.Output))
}
