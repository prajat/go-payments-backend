// Command webhook-receiver is the other side of our webhooks: a small server,
// like a merchant would run, that verifies every delivery, and handles each
// event once.
package main

import (
	"log"
	"os"
)

func main() {
	secret := os.Getenv("WEBHOOK_SECRET")
	if secret == "" {
		log.Fatal("WEBHOOK_SECRET is required: the secret you got with your endpoint.")
	}
	// The events we handled, ny ID. In memory, for an example: a real
	// receiver keeps them in its database, with a unique key.

}
