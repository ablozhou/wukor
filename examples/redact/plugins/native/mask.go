package mask

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/runtime/native"
	"regexp"
)

var digits = regexp.MustCompile("[0-9]+")

func Start(context.Context, contract.Spec, contract.Caller) (contract.Instance, error) {
	return native.Handler(func(_ context.Context, r contract.Request) (json.RawMessage, error) {
		var payload map[string]any
		if err := json.Unmarshal(r.Input, &payload); err != nil {
			return nil, err
		}
		value, ok := payload["text"].(string)
		if !ok {
			return nil, errors.New("missing text")
		}
		return json.Marshal(map[string]string{"text": digits.ReplaceAllString(value, "[MASK]")})
	}), nil
}
