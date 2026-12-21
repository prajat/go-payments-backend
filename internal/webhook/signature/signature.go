// Package signature signs webhooks, and verifies them on the recieving side.
// The scheme is Standard Webhooks': an HMAC-SHA256 of the message's ID, its
// timestamp and its body, sent in three headers.
package signature
