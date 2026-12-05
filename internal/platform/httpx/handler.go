package httpx

import "net/http"

// HandlerFunc is an HTTP handler that returns its error instead of writing it.
// The error goes to the client through Error, like every other error. Only
// return one before writing anything to w.
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

func (f HandlerFunc) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := f(w, r); err != nil {
		Error(w, r, err)
	}
}
