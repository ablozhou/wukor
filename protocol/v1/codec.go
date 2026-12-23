// Package v1 implements bounded UTF-8 JSON frames over local pipes.
package v1

import (
	"bufio"
	"encoding/json"
	"errors"
	"github.com/ablozhou/wukor/internal/strict"
	"io"
)

const MaxFrame = 1 << 20

var ErrFrame = errors.New("invalid protocol frame")

func Encode(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil || len(b) >= MaxFrame {
		return nil, ErrFrame
	}
	return append(b, '\n'), nil
}
func Read(r *bufio.Reader, out any) error {
	line, err := r.ReadSlice('\n')
	if err == io.EOF && len(line) == 0 {
		return io.EOF
	}
	if err != nil || len(line) > MaxFrame || strict.Decode(line, out) != nil {
		return ErrFrame
	}
	return nil
}
