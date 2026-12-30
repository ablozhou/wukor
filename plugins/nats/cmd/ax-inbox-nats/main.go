// Command ax-inbox-nats converts ax kb inbox --watch snapshots to durable events.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"regexp"
	"time"

	"github.com/ablozhou/wukor/contract"
	"github.com/ablozhou/wukor/internal/strict"
	plugin "github.com/ablozhou/wukor/plugins/nats"
)

const eventType = "astarex.kb.source.pending.v1"

var collectionName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var captureID = regexp.MustCompile(`^[a-f0-9]{64}$`)

func main() {
	if len(os.Args) != 3 || !collectionName.MatchString(os.Args[1]) {
		log.Fatal("usage: ax-inbox-nats COLLECTION publisher.json")
	}
	collection := os.Args[1]
	subject := "astarex.kb." + collection + ".source.pending.v1"
	data, err := os.ReadFile(os.Args[2])
	var cfg plugin.Config
	if err != nil || strict.Decode(data, &cfg) != nil {
		log.Fatal("invalid publisher configuration")
	}
	grant := cfg.Subjects[subject]
	if !grant.Publish || grant.Stream == "" {
		log.Fatalf("missing JetStream publish grant for %s", subject)
	}
	ctx := context.Background()
	bus, err := plugin.Start(ctx, cfg)
	if err != nil {
		log.Fatal(err)
	}
	err = relay(os.Stdin, collection, func(id string) error {
		key := collection + "." + id
		body, err := json.Marshal(map[string]any{
			"subject": subject, "message_id": key,
			"data": map[string]string{"type": eventType, "event_id": key, "collection": collection, "source_id": id},
		})
		if err != nil {
			return err
		}
		call, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		res := bus.Invoke(call, contract.Request{Capability: plugin.Publish, Input: body})
		if res.Code != "OK" || res.Outcome != contract.Completed {
			return fmt.Errorf("publish %s: %s (%s)", key, res.Code, res.Outcome)
		}
		return nil
	})
	bus.Stop(ctx)
	if err != nil {
		log.Fatal(err)
	}
}

// Each line replaces the pending set. A reconnect replays outstanding captures;
// stable IDs allow JetStream and downstream handlers to deduplicate them.
func relay(src io.Reader, collection string, publish func(string) error) error {
	scanner := bufio.NewScanner(src)
	scanner.Buffer(nil, 16<<20)
	seen := map[string]bool{}
	for scanner.Scan() {
		var snapshot struct {
			Collection string   `json:"collection"`
			Pending    []string `json:"pending"`
		}
		if strict.Decode(scanner.Bytes(), &snapshot) != nil || snapshot.Collection != collection || snapshot.Pending == nil {
			return errors.New("invalid inbox snapshot")
		}
		next := make(map[string]bool, len(snapshot.Pending))
		for _, id := range snapshot.Pending {
			if !captureID.MatchString(id) {
				return errors.New("invalid capture ID")
			}
			next[id] = true
		}
		for _, id := range snapshot.Pending {
			if !seen[id] {
				if err := publish(id); err != nil {
					return err
				}
				seen[id] = true
			}
		}
		seen = next
	}
	return scanner.Err()
}
