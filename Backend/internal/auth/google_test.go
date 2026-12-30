package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func makeTestJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	headerJSON, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": "test-kid"})
	require.NoError(t, err)
	payloadJSON, err := json.Marshal(claims)
	require.NoError(t, err)

	enc := base64.RawURLEncoding.EncodeToString
	return enc(headerJSON) + "." + enc(payloadJSON) + "." + enc([]byte("signature"))
}

func TestGoogleVerifier_VerifyToken(t *testing.T) {
	ctx := context.Background()

	t.Run("rejects empty token", func(t *testing.T) {
		v := &GoogleVerifier{allowedClientIDs: []string{"client-123"}, devMockAuth: true}
		payload, err := v.VerifyToken(ctx, "")
		assert.Nil(t, payload)
		assert.Error(t, err)
	})

	t.Run("rejects mock token when DEV_MOCK_AUTH is false", func(t *testing.T) {
		t.Setenv("DEV_MOCK_AUTH", "false")
		t.Setenv("GOOGLE_CLIENT_IDS", "client-123")
		v := NewGoogleVerifier()

		payload, err := v.VerifyToken(ctx, "mock:user@pguard.local")
		assert.Nil(t, payload)
		assert.ErrorIs(t, err, ErrInvalidGoogleToken)
	})

	t.Run("accepts mock token when DEV_MOCK_AUTH is true", func(t *testing.T) {
		t.Setenv("DEV_MOCK_AUTH", "true")
		t.Setenv("GOOGLE_CLIENT_IDS", "")
		v := NewGoogleVerifier()

		payload, err := v.VerifyToken(ctx, "mock:Alice:alice@pguard.local")
		require.NoError(t, err)
		assert.Equal(t, "mock_google_alice@pguard.local", payload.GoogleID)
		assert.Equal(t, "alice@pguard.local", payload.Email)
		assert.Equal(t, "Alice", payload.Name)
	})

	t.Run("strips quotes, backslashes, and whitespace from GOOGLE_CLIENT_IDS", func(t *testing.T) {
		t.Setenv("DEV_MOCK_AUTH", `"true"`)
		t.Setenv("GOOGLE_CLIENT_IDS", ` \"client-a\", 'client-b' `)
		v := NewGoogleVerifier()

		assert.Equal(t, []string{"client-a", "client-b"}, v.allowedClientIDs)
		assert.True(t, v.devMockAuth)
	})

	t.Run("ValidateConfiguration fails when GOOGLE_CLIENT_IDS is empty and DEV_MOCK_AUTH is false", func(t *testing.T) {
		t.Setenv("DEV_MOCK_AUTH", "false")
		t.Setenv("GOOGLE_CLIENT_IDS", "")
		v := NewGoogleVerifier()
		assert.Error(t, v.ValidateConfiguration())
	})

	t.Run("ValidateConfiguration succeeds with client IDs or dev mock auth", func(t *testing.T) {
		t.Setenv("DEV_MOCK_AUTH", "false")
		t.Setenv("GOOGLE_CLIENT_IDS", "client-a,client-b")
		assert.NoError(t, NewGoogleVerifier().ValidateConfiguration())

		t.Setenv("DEV_MOCK_AUTH", "true")
		t.Setenv("GOOGLE_CLIENT_IDS", "")
		assert.NoError(t, NewGoogleVerifier().ValidateConfiguration())
	})

	t.Run("fails closed when GOOGLE_CLIENT_IDS is empty and DEV_MOCK_AUTH is false", func(t *testing.T) {
		t.Setenv("DEV_MOCK_AUTH", "false")
		t.Setenv("GOOGLE_CLIENT_IDS", "")
		v := NewGoogleVerifier()

		payload, err := v.VerifyToken(ctx, "some.jwt.token")
		assert.Nil(t, payload)
		assert.ErrorIs(t, err, ErrInvalidGoogleToken)
		assert.Contains(t, err.Error(), "GOOGLE_CLIENT_IDS")
	})

	t.Run("preserves underlying validation error when audience matches first client ID", func(t *testing.T) {
		v := &GoogleVerifier{
			allowedClientIDs: []string{"client-a", "client-b"},
			devMockAuth:      false,
		}
		expiredToken := makeTestJWT(t, map[string]any{
			"aud": "client-a",
			"exp": time.Now().Add(-10 * time.Minute).Unix(),
		})

		payload, err := v.VerifyToken(ctx, expiredToken)
		assert.Nil(t, payload)
		assert.ErrorIs(t, err, ErrInvalidGoogleToken)
		assert.Contains(t, err.Error(), "token expired")
		assert.NotContains(t, err.Error(), "does not match allowed client IDs")
	})

	t.Run("rejects token when audience does not match any allowed client ID", func(t *testing.T) {
		v := &GoogleVerifier{
			allowedClientIDs: []string{"client-a", "client-b"},
			devMockAuth:      false,
		}
		token := makeTestJWT(t, map[string]any{
			"aud": "client-other",
			"exp": time.Now().Add(10 * time.Minute).Unix(),
		})

		payload, err := v.VerifyToken(ctx, token)
		assert.Nil(t, payload)
		assert.ErrorIs(t, err, ErrInvalidGoogleToken)
		assert.Contains(t, err.Error(), `token audience "client-other" does not match allowed client IDs`)
	})

	t.Run("returns parse error for malformed token", func(t *testing.T) {
		v := &GoogleVerifier{
			allowedClientIDs: []string{"client-a"},
			devMockAuth:      false,
		}

		payload, err := v.VerifyToken(ctx, "not-a-jwt")
		assert.Nil(t, payload)
		assert.ErrorIs(t, err, ErrInvalidGoogleToken)
		assert.Contains(t, err.Error(), "token must have three segments")
		assert.NotContains(t, err.Error(), "does not match allowed client IDs")
	})
}

func TestGoogleVerifier_CertsURLConfig(t *testing.T) {
	ctx := context.Background()

	t.Run("rejects insecure http GOOGLE_CERTS_URL", func(t *testing.T) {
		t.Setenv("DEV_MOCK_AUTH", "false")
		t.Setenv("GOOGLE_CLIENT_IDS", "client-a")
		t.Setenv("GOOGLE_CERTS_URL", "http://example.com/certs")
		v := NewGoogleVerifier()

		payload, err := v.VerifyToken(ctx, "some.jwt.token")
		assert.Nil(t, payload)
		assert.ErrorIs(t, err, ErrInvalidGoogleToken)
		assert.Contains(t, err.Error(), "GOOGLE_CERTS_URL")
	})

	t.Run("parses valid https GOOGLE_CERTS_URL", func(t *testing.T) {
		parsed, err := parseGoogleCertsURL("https://my-proxy.workers.dev")
		require.NoError(t, err)
		require.NotNil(t, parsed)
		assert.Equal(t, "my-proxy.workers.dev", parsed.Host)
	})
}

func TestCertDiagnosticsTransport(t *testing.T) {
	t.Run("sets default headers and omits raw HTML from error", func(t *testing.T) {
		var seenUA, seenAccept string
		tr := &certDiagnosticsTransport{
			base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				seenUA = req.Header.Get("User-Agent")
				seenAccept = req.Header.Get("Accept")
				return &http.Response{
					StatusCode: http.StatusForbidden,
					Header: http.Header{
						"Server":       []string{"ESF"},
						"Content-Type": []string{"text/html; charset=UTF-8"},
					},
					Body: io.NopCloser(strings.NewReader("<!DOCTYPE html><html><head><title>Error 403 (Forbidden)!!1</title></head><body>blocked</body></html>")),
				}, nil
			}),
		}

		req, err := http.NewRequest(http.MethodGet, defaultGoogleCertsURL, nil)
		require.NoError(t, err)

		resp, err := tr.RoundTrip(req)
		assert.Nil(t, resp)
		require.Error(t, err)
		assert.Equal(t, "PGuard-Backend/1.0", seenUA)
		assert.Equal(t, "application/json", seenAccept)
		assert.Equal(t, "unable to retrieve google certs (status 403)", err.Error())
		assert.NotContains(t, err.Error(), "<!DOCTYPE")
		assert.NotContains(t, err.Error(), "<html")
	})

	t.Run("rewrites google certs URL when custom proxy URL is configured", func(t *testing.T) {
		proxyURL, err := url.Parse("https://pguard-certs.example.workers.dev/certs")
		require.NoError(t, err)

		var seenURL, seenHost string
		tr := &certDiagnosticsTransport{
			certsURL: proxyURL,
			base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				seenURL = req.URL.String()
				seenHost = req.Host
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"keys":[]}`)),
				}, nil
			}),
		}

		req, err := http.NewRequest(http.MethodGet, defaultGoogleCertsURL, nil)
		require.NoError(t, err)

		resp, err := tr.RoundTrip(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, "https://pguard-certs.example.workers.dev/certs", seenURL)
		assert.Equal(t, "pguard-certs.example.workers.dev", seenHost)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("passes through 200 responses untouched", func(t *testing.T) {
		tr := &certDiagnosticsTransport{
			base: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"keys":[]}`)),
				}, nil
			}),
		}

		req, err := http.NewRequest(http.MethodGet, defaultGoogleCertsURL, nil)
		require.NoError(t, err)

		resp, err := tr.RoundTrip(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})
}
