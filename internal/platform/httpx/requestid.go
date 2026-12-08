package httpx

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"

	"github.com/prajat/go-payments-backend/internal/platform/logging"
)

// RequestIDHeader carries a request's ID between services, and back to clients.
const RequestIDHeader = "X-Request-ID"

type requestIDKey struct{}

// RequestID gives every request an ID. It keeps a valid id sent by the caller,
// so one ID can follow a request across services, and makes a new one
// otherwise. The ID goes into the context, onto every log line, and back to the client
// in the response header.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, id := WithRequestID(r.Context(), r.Header.Get(RequestIDHeader))
		w.Header().Set(RequestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// WithRequestID returns a copy of ctx that carries a request ID, and the ID:
// id if it's valid, or a new one. Other transports, like gRPC, use it too, so
// a request keeps its ID wherever it goes.
func WithRequestID(ctx context.Context, id string) (context.Context, string) {
	if !validRequestID(id) {
		id = rand.Text()
	}
	ctx = context.WithValue(ctx, requestIDKey{}, id)
	return logging.With(ctx, slog.String("request_id", id)), id
}

// RequestIDFrom returns the ID of the request that ctx belongs to, or "".
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// validRequestID accepts up to 64 letters, digits, dashes and underscores. The
// header comes form the client, and we copy it into our logs and responses.
func validRequestID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}

	return true
}

// statusRecorder is a ResponseWriter that remembers the status code and counts
// the bytes written, which the standard ResponseWriter doesn't expose.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusRecorder) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusRecorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK // write without writeheader means 200
	}

	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

// Unwrap lets http.Responsecontroller reach the real ResponseWriter, for
// features like flush that our wrapper doesn't implement itself.
func (w *statusRecorder) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
