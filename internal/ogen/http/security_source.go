package http

import (
	"context"
	"strings"

	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
)

// bearerSource supplies the "sanctum" security scheme.
type BearerSource struct {
	token string
}

// NewBearerSource builds a new instance of BearerSource.
func NewBearerSource(token string) BearerSource {
	return BearerSource{
		token: token,
	}
}

// Sanctum implements SecuritySource.
func (b BearerSource) Sanctum(_ context.Context, _ openapi.OperationName) (openapi.Sanctum, error) {
	token := strings.TrimSpace(b.token)
	auth := token
	if token != "" && !strings.HasPrefix(strings.ToLower(token), "bearer ") {
		auth = "Bearer " + token
	}

	return openapi.Sanctum{APIKey: auth}, nil
}
