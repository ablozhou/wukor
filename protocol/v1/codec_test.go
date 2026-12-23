package v1

import (
	"bufio"
	"strings"
	"testing"
)

func TestRead(t *testing.T) {
	var v struct{ Type string }
	for _, data := range []string{`{"type":"x","type":"y"}` + "\n", `{"type":"a"}`, strings.Repeat(" ", MaxFrame) + "\n", `{"extra":1}` + "\n"} {
		if err := Read(bufio.NewReaderSize(strings.NewReader(data), MaxFrame), &v); err != ErrFrame {
			t.Fatal(err)
		}
	}
	if err := Read(bufio.NewReader(strings.NewReader(`{"type":"x"}`+"\r\n")), &v); err != nil || v.Type != "x" {
		t.Fatal(err)
	}
}
