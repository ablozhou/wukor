package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestSnapshots(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	snapshots := fmt.Sprintf(`{"collection":"study","pending":["%s","%s"]}
{"collection":"study","pending":["%s","%s"]}
{"collection":"study","pending":["%s"]}
{"collection":"study","pending":[]}`, a, a, a, b, b)
	var sent []string
	publish := func(id string) error { sent = append(sent, id); return nil }
	if err := relay(strings.NewReader(snapshots), "study", publish); err != nil || strings.Join(sent, "") != a+b {
		t.Fatal(err, sent)
	}
	for _, bad := range []string{
		`{"collection":"wrong","pending":[]}`,
		`{"collection":"study","pending":null}`,
		`{"collection":"study","pending":["invalid"]}`,
		`{"collection":"study","pending":[],"text":"private"}`,
	} {
		if relay(strings.NewReader(bad), "study", publish) == nil {
			t.Fatal(bad)
		}
	}
}
