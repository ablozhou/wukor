package main

import (
	"flag"
	"github.com/ablozhou/wukor/examples/redact"
	"log"
)

func main() {
	goOnly := flag.Bool("native-only", false, "skip Python")
	flag.Parse()
	if err := redact.Demo(!*goOnly); err != nil {
		log.Fatal(err)
	}
}
