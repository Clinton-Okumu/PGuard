package middleware

import (
	"context"
	"net/http"
	"strings"

	"Backend/internal/store"
	"Backend/internal/tokens"
	"Backend/internal/utils"
)

type UserMiddleware struct {
	UserStore    store.UserStore
	TokenService *tokens.TokenService
}

type contextKey string

const userContextKey = contextKey("user")

func SetUser(r *http.Request, user *store.User) *http.Request {
	ctx := context.WithValue(r.Context(), userContextKey, user)
	return r.WithContext(ctx)
}

func GetUser(r *http.Request) *store.User {
	user, ok := r.Context().Value(userContextKey).(*store.User)
	if !ok || user == nil {
		return store.AnonymousUser
	}
	return user
}

func (um *UserMiddleware) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Authorization")
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			r = SetUser(r, store.AnonymousUser)
			next.ServeHTTP(w, r)
			return
		}

		parts := strings.Split(authHeader, " ")
		if len(parts) != 2 || parts[0] != "Bearer" {
			_ = utils.WriteJSON(w, http.StatusUnauthorized, utils.Envelope{"error": "invalid authorization header"})
			return
		}

		claims, err := um.TokenService.ValidateAccessToken(parts[1])
		if err != nil {
			_ = utils.WriteJSON(w, http.StatusUnauthorized, utils.Envelope{"error": "invalid or expired token"})
			return
		}

		user, err := um.UserStore.GetUserByID(claims.UserID)
		if err != nil || user == nil {
			_ = utils.WriteJSON(w, http.StatusUnauthorized, utils.Envelope{"error": "user not found"})
			return
		}
		if claims.TokenVersion != user.TokenVersion {
			_ = utils.WriteJSON(w, http.StatusUnauthorized, utils.Envelope{"error": "invalid or expired token"})
			return
		}

		r = SetUser(r, user)
		next.ServeHTTP(w, r)
	})
}

func (um *UserMiddleware) RequireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := GetUser(r)
		if user.IsAnonymous() {
			_ = utils.WriteJSON(w, http.StatusUnauthorized, utils.Envelope{"error": "You must be logged in to access this route"})
			return
		}

		next.ServeHTTP(w, r)
	}
}
