package websocket

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gorilla/websocket"

	"microservice-template/internal/auth"
	"microservice-template/pkg/logger"
)

// BearerSubprotocol is the WebSocket subprotocol marker for browser clients,
// which cannot set an Authorization header: new WebSocket(url, ["bearer", token]).
// The server selects (echoes) only "bearer", never the token.
const BearerSubprotocol = "bearer"

// upgradeAuthenticator checks the token of an upgrade request
// (websocket.auth.enabled) through the shared auth.Validator.
type upgradeAuthenticator struct {
	validator       auth.Validator
	allowQueryToken bool
}

// authenticate returns the principal, or the HTTP status and message to
// reject the upgrade with: 401 without a valid token, 503 when the auth
// service is unavailable, 500 otherwise.
func (a *upgradeAuthenticator) authenticate(r *http.Request) (*auth.Principal, int, string) {
	token := a.token(r)
	if token == "" {
		return nil, http.StatusUnauthorized, "missing bearer token"
	}

	p, err := a.validator.Validate(r.Context(), token)
	switch {
	case err == nil:
		return p, http.StatusOK, ""
	case errors.Is(err, auth.ErrUnauthenticated):
		return nil, http.StatusUnauthorized, "unauthorized access or invalid credentials"
	case errors.Is(err, auth.ErrUnavailable):
		logger.Log().Warnf("websocket: token validation unavailable: %v", err)
		return nil, http.StatusServiceUnavailable, "authentication service unavailable"
	default:
		logger.Log().Errorf("websocket: token validation: %v", err)
		return nil, http.StatusInternalServerError, ErrMsgInternalError
	}
}

// token extracts the token, in order of preference:
//  1. Authorization: Bearer <token> (non-browser clients),
//  2. Sec-WebSocket-Protocol: bearer, <token> (browsers),
//  3. ?token=<token>, only with websocket.auth.allow_query_token (leaks into logs).
func (a *upgradeAuthenticator) token(r *http.Request) string {
	if h := r.Header.Get("Authorization"); h != "" {
		scheme, token, ok := strings.Cut(h, " ")
		if ok && strings.EqualFold(scheme, "Bearer") {
			return strings.TrimSpace(token)
		}
		return ""
	}

	protocols := websocket.Subprotocols(r)
	for i, p := range protocols {
		if strings.EqualFold(p, BearerSubprotocol) && i+1 < len(protocols) {
			return protocols[i+1]
		}
	}

	if a.allowQueryToken {
		return r.URL.Query().Get("token")
	}
	return ""
}

// rejectUpgrade answers a failed upgrade with a JSON error.
func rejectUpgrade(w http.ResponseWriter, code int, msg string) {
	if code == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="websocket"`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(struct {
		Message string `json:"message"`
		Code    int    `json:"code"`
	}{Code: code, Message: msg})
}
