package http

import (
	"errors"
	"net/http"

	oaerrors "github.com/go-openapi/errors"
	"github.com/go-openapi/runtime"

	"microservice-template/internal/http/middlewares"
	"microservice-template/internal/http/models"
)

// rateLimitAuthorizer wraps the API authorizer with a per-user rate limit.
//
// The IP rate limit runs in the middleware chain, before go-swagger
// authenticates the request, so the user is not known there. The go-openapi
// runtime calls the authorizer right after successful authentication with the
// principal, only for routes that require auth (public routes such as health
// are never seen here). Errors keep their HTTP code: 429 when the user is over
// the limit, 503 when the backend fails and fail_open is false.
func rateLimitAuthorizer(next runtime.Authorizer, rl *middlewares.RateLimiter) runtime.Authorizer {
	return runtime.AuthorizerFunc(func(r *http.Request, principal any) error {
		if next != nil {
			if err := next.Authorize(r, principal); err != nil {
				return err
			}
		}

		switch err := rl.AllowUser(r.Context(), principalID(principal)); {
		case err == nil:
			return nil
		case errors.Is(err, middlewares.ErrRateLimited):
			return oaerrors.New(http.StatusTooManyRequests, "rate limit exceeded")
		default:
			return oaerrors.New(http.StatusServiceUnavailable, "rate limit backend unavailable")
		}
	})
}

// principalID returns the user ID of an authenticated principal ("" if unknown).
func principalID(principal any) string {
	if user, ok := principal.(*models.User); ok && user != nil {
		return user.UUID.String()
	}
	return ""
}
