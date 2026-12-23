package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"google.golang.org/api/idtoken"
	"google.golang.org/api/option"
)

var (
	ErrInvalidGoogleToken = errors.New("invalid google token")
)

type GooglePayload struct {
	GoogleID string
	Email    string
	Name     string
	Picture  string
}

type GoogleVerifier struct {
	allowedClientIDs []string
	devMockAuth      bool
	validator        *idtoken.Validator
}

type certDiagnosticsTransport struct {
	base http.RoundTripper
}

func (t *certDiagnosticsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	if cloned.Header.Get("User-Agent") == "" {
		cloned.Header.Set("User-Agent", "PGuard-Backend/1.0")
	}
	if cloned.Header.Get("Accept") == "" {
		cloned.Header.Set("Accept", "application/json")
	}

	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(cloned)
	if err != nil {
		return nil, fmt.Errorf("cert request to %s failed: %w", cloned.URL.String(), err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	_ = resp.Body.Close()

	snippet := strings.Join(strings.Fields(string(bodyBytes)), " ")
	if len(snippet) > 300 {
		snippet = snippet[:300] + "..."
	}

	return nil, fmt.Errorf(
		"unable to retrieve google certs from %s: status=%d server=%q via=%q content-type=%q body=%q",
		cloned.URL.String(),
		resp.StatusCode,
		resp.Header.Get("Server"),
		resp.Header.Get("Via"),
		resp.Header.Get("Content-Type"),
		snippet,
	)
}

func (v *GoogleVerifier) validateIDToken(ctx context.Context, rawToken, audience string) (*idtoken.Payload, error) {
	if v.validator != nil {
		return v.validator.Validate(ctx, rawToken, audience)
	}
	return idtoken.Validate(ctx, rawToken, audience)
}

func cleanEnvValue(val string) string {
	return strings.Trim(strings.TrimSpace(val), "\"'\\")
}

func NewGoogleVerifier() *GoogleVerifier {
	rawClientIDs := cleanEnvValue(os.Getenv("GOOGLE_CLIENT_IDS"))
	var clientIDs []string
	if rawClientIDs != "" {
		for _, id := range strings.Split(rawClientIDs, ",") {
			trimmed := cleanEnvValue(id)
			if trimmed != "" {
				clientIDs = append(clientIDs, trimmed)
			}
		}
	}

	devMockAuth := strings.EqualFold(cleanEnvValue(os.Getenv("DEV_MOCK_AUTH")), "true")

	certClient := &http.Client{
		Timeout:   10 * time.Second,
		Transport: &certDiagnosticsTransport{base: http.DefaultTransport},
	}
	validator, _ := idtoken.NewValidator(context.Background(), option.WithHTTPClient(certClient))

	return &GoogleVerifier{
		allowedClientIDs: clientIDs,
		devMockAuth:      devMockAuth,
		validator:        validator,
	}
}

func (v *GoogleVerifier) VerifyToken(ctx context.Context, rawToken string) (*GooglePayload, error) {
	if rawToken == "" {
		return nil, errors.New("token cannot be empty")
	}

	// Development bypass: allow mock tokens when DEV_MOCK_AUTH=true
	if v.devMockAuth && strings.HasPrefix(rawToken, "mock") {
		email := "dev.user@pguard.local"
		name := "Dev Tester"

		parts := strings.Split(rawToken, ":")
		if len(parts) == 2 && parts[1] != "" {
			email = parts[1]
			name = strings.Split(email, "@")[0]
		} else if len(parts) >= 3 {
			name = parts[1]
			email = parts[2]
		}

		googleID := "mock_google_" + email

		return &GooglePayload{
			GoogleID: googleID,
			Email:    email,
			Name:     name,
			Picture:  "https://ui-avatars.com/api/?name=" + name,
		}, nil
	}

	var payload *idtoken.Payload
	var err error

	if len(v.allowedClientIDs) == 0 {
		if !v.devMockAuth {
			return nil, fmt.Errorf("%w: GOOGLE_CLIENT_IDS is not configured", ErrInvalidGoogleToken)
		}
		payload, err = v.validateIDToken(ctx, rawToken, "")
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidGoogleToken, err)
		}
	} else {
		parsed, parseErr := idtoken.ParsePayload(rawToken)
		if parseErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidGoogleToken, parseErr)
		}

		var matchedClientID string
		for _, clientID := range v.allowedClientIDs {
			if clientID != "" && parsed.Audience == clientID {
				matchedClientID = clientID
				break
			}
		}
		if matchedClientID == "" {
			return nil, fmt.Errorf("%w: token audience %q does not match allowed client IDs %q", ErrInvalidGoogleToken, parsed.Audience, v.allowedClientIDs)
		}

		payload, err = v.validateIDToken(ctx, rawToken, matchedClientID)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidGoogleToken, err)
		}
	}

	emailVerified, _ := payload.Claims["email_verified"].(bool)
	if !emailVerified {
		return nil, fmt.Errorf("%w: google email is not verified", ErrInvalidGoogleToken)
	}

	email, _ := payload.Claims["email"].(string)
	name, _ := payload.Claims["name"].(string)
	picture, _ := payload.Claims["picture"].(string)

	if payload.Subject == "" || email == "" {
		return nil, errors.New("google token missing subject or email")
	}

	return &GooglePayload{
		GoogleID: payload.Subject,
		Email:    email,
		Name:     name,
		Picture:  picture,
	}, nil
}
