package http

import (
	"errors"
	"net/http"
	"strings"
	"time"

	oaerrors "github.com/go-openapi/errors"
	"github.com/go-openapi/runtime"
	"github.com/go-openapi/runtime/middleware"

	"microservice-template/internal/http/middlewares"
	"microservice-template/internal/http/models"
)

// rateLimitAuthorizer wraps the API authorizer with a per-user rate limit.
//
// The IP rate limit runs in the middleware chain, before go-swagger
// authenticates the request, so the user is not known there. The go-openapi
// runtime calls the authorizer right after successful authentication with the
// principal, only for routes that require auth (public routes such as health
// are never seen here). Errors keep their HTTP code: 429 (with Retry-After,
// see serveErrorWithRetryAfter) when the user is over the limit, 503 when the
// backend fails and fail_open is false.
func rateLimitAuthorizer(next runtime.Authorizer, rl *middlewares.RateLimiter) runtime.Authorizer {
	return runtime.AuthorizerFunc(func(r *http.Request, principal any) error {
		if next != nil {
			if err := next.Authorize(r, principal); err != nil {
				return err
			}
		}

		err := rl.AllowUser(r, principalID(principal))
		var limited *middlewares.LimitedError
		switch {
		case err == nil:
			return nil
		case errors.As(err, &limited):
			return &retryAfterError{retryAfter: limited.RetryAfter}
		default:
			return oaerrors.New(http.StatusServiceUnavailable, "rate limit backend unavailable")
		}
	})
}

// retryAfterError is a go-openapi 429 error (oaerrors.Error) that also
// carries the Retry-After delay for serveErrorWithRetryAfter.
type retryAfterError struct {
	retryAfter time.Duration
}

// Error implements error.
func (e *retryAfterError) Error() string { return "rate limit exceeded" }

// Code implements oaerrors.Error.
func (e *retryAfterError) Code() int32 { return http.StatusTooManyRequests }

// serveErrorWithRetryAfter sets the Retry-After header for rate limit errors
// and then serves the error with next.
func serveErrorWithRetryAfter(next func(http.ResponseWriter, *http.Request, error)) func(
	http.ResponseWriter, *http.Request, error,
) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		var rae *retryAfterError
		if errors.As(err, &rae) {
			middlewares.SetRetryAfter(w.Header(), rae.retryAfter)
		}
		next(w, r, err)
	}
}

// routeResolver maps a request to its swagger route (operationId, method and
// path template) for per-route limits. The router is built by api.Serve, so
// the resolver may only be called while serving.
func routeResolver(ctx *middleware.Context) middlewares.RouteResolver {
	return func(r *http.Request) (middlewares.Route, bool) {
		route := middleware.MatchedRouteFrom(r)
		if route == nil {
			var ok bool
			if route, ok = ctx.LookupRoute(r); !ok {
				return middlewares.Route{}, false
			}
		}
		// PathPattern includes the basePath; limits match the path as
		// written under "paths:" in swagger.yaml.
		tmpl := route.PathPattern
		if route.BasePath != "" && route.BasePath != "/" {
			tmpl = strings.TrimPrefix(tmpl, route.BasePath)
		}
		rt := middlewares.Route{Method: r.Method, Path: tmpl}
		if route.Operation != nil {
			rt.ID = route.Operation.ID
		}
		return rt, true
	}
}

// principalID returns the user ID of an authenticated principal ("" if unknown).
func principalID(principal any) string {
	if user, ok := principal.(*models.User); ok && user != nil {
		return user.UUID.String()
	}
	return ""
}
