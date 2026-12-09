package gateway

import (
	"net/http"

	"github.com/prajat/go-payments-backend/internal/platform/httpx"
	"google.golang.org/grpc/codes"
)

// Errors the gateway answers with itself.
var (
	errRateLimited = httpx.NewError(http.StatusTooManyRequests, "rate_limited",
		"too many requests, try again after Retry-After seconds")
	errUpstreamTimeout = httpx.NewError(http.StatusGatewayTimeout, "upstream_timeout",
		"the service took too long to answer")
	errUpstreamDown = httpx.NewError(http.StatusBadGateway, "upstream_unavailable",
		"the service is unavailable, try again later")
)

// fromCode maps the gRPC codes our services send. Others are a 500.
var fromCode = map[codes.Code]struct {
	status int
	code   string
}{
	codes.InvalidArgument:    {http.StatusUnprocessableEntity, "invalid_input"},
	codes.FailedPrecondition: {http.StatusUnprocessableEntity, "failed_precondition"},
	codes.NotFound:           {http.StatusNotFound, "not_found"},
	codes.AlreadyExists:      {http.StatusConflict, "conflict"},
	codes.Aborted:            {http.StatusConflict, "request_in_progress"},
	codes.Unauthenticated:    {http.StatusUnauthorized, "unauthenticated"},
	codes.PermissionDenied:   {http.StatusForbidden, "forbidden"},
}
