
package authlimit

import (
	"context"
	"encoding/json"
	"net/http"

	"sprint1/domain"
)

type apiKeyContextKey struct{}

func APIKeyFromContext(ctx context.Context) (domain.APIKey, bool) {
	key, ok := ctx.Value(apiKeyContextKey{}).(domain.APIKey)
	return key, ok
}

func writeUnauthorized(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)

	_ = json.NewEncoder(w).Encode(map[string]string{
		"error": message,
	})
}

func AuthMiddleware(
	authenticate func(context.Context, string) (*domain.APIKey, error),
) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			header := r.Header.Get("Authorization")

			key, err := authenticate(r.Context(), header)
			if err != nil || key == nil || key.UserID <= 0 {
				writeUnauthorized(w, "invalid or missing api key")
				return
			}

			ctx := context.WithValue(
				r.Context(),
				apiKeyContextKey{},
				*key,
			)

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
