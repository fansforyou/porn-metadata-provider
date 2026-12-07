package porndb

import (
	"fmt"
	"time"

	pmpht "github.com/fansforyou/porn-metadata-provider/internal/http"
	pmpoht "github.com/fansforyou/porn-metadata-provider/internal/ogen/http"
	"github.com/fansforyou/porn-metadata-provider/internal/provider/porndb/openapi"
)

// BuildOAPIClient builds an OpenAPI client used to access the PornDB API,
// rate-limited to RateLimitMaxRequests per RateLimitWindow, delegating to the
// generated OpenAPI client.
func BuildOAPIClient(httpClient pmpht.Doer, httpTimeout time.Duration, baseURL string, token string, ogenOptions ...openapi.ClientOption) (Client, error) {
	ogenOpts := make([]openapi.ClientOption, 0, len(ogenOptions)+1)
	ogenOpts = append(ogenOpts, ogenOptions...)
	ogenOpts = append(ogenOpts, openapi.WithClient(pmpoht.GuardedHTTPClient(httpClient, httpTimeout)))

	oapiClient, err := openapi.NewClient(baseURL, pmpoht.NewBearerSource(token), ogenOpts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create PornDB OAPI client: %w", err)
	}

	return NewRateLimitingClient(oapiClient), nil
}
