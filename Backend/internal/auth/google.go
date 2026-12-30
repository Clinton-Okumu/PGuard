package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"google.golang.org/api/idtoken"
	"google.golang.org/api/option"
)

const defaultGoogleCertsURL = "https://www.googleapis.com/oauth2/v3/certs"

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
	configErr        error
}

type certDiagnosticsTransport struct {
	base     http.RoundTripper
	certsURL *url.URL
}

func parseGoogleCertsURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid GOOGLE_CERTS_URL: %w", err)
	}
	if parsed.Scheme != "https" || parsed.Host == "" {
		return nil, fmt.Errorf("invalid GOOGLE_CERTS_URL: must be an https URL with a host")
	}
	return parsed, nil
}

func extractHTMLTitle(body string) string {
	lower := strings.ToLower(body)
	start := strings.Index(lower, "<title>")
	end := strings.Index(lower, "</title>")
	if start == -1 || end == -1 || end <= start+7 {
		return ""
	}
	title := strings.Join(strings.Fields(body[start+7:end]), " ")
	if len(title) > 120 {
		title = title[:120] + "..."
	}
	return title
}

func (t *certDiagnosticsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	if t.certsURL != nil && cloned.URL.String() == defaultGoogleCertsURL {
		target := *t.certsURL
		cloned.URL = &target
		cloned.Host = target.Host
	}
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

	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	_ = resp.Body.Close()

	contentType := resp.Header.Get("Content-Type")
	rawBody := string(bodyBytes)
	isHTML := strings.Contains(strings.ToLower(contentType), "text/html") || strings.Contains(strings.ToLower(rawBody), "<html")

	var detail string
	if isHTML {
		if title := extractHTMLTitle(rawBody); title != "" {
			detail = fmt.Sprintf("html title=%q", title)
		} else {
			detail = "html response omitted"
		}
	} else {
		detail = strings.Join(strings.Fields(rawBody), " ")
		if len(detail) > 200 {
			detail = detail[:200] + "..."
		}
	}

	log.Printf(
		"WARN: google certs fetch failed: url=%s status=%d server=%q via=%q content-type=%q detail=%q",
		cloned.URL.String(),
		resp.StatusCode,
		resp.Header.Get("Server"),
		resp.Header.Get("Via"),
		contentType,
		detail,
	)

	return nil, fmt.Errorf("unable to retrieve google certs (status %d)", resp.StatusCode)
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
	certsURL, configErr := parseGoogleCertsURL(cleanEnvValue(os.Getenv("GOOGLE_CERTS_URL")))
	if configErr != nil {
		log.Printf("ERROR: %v", configErr)
	}

	certClient := &http.Client{
		Timeout:   10 * time.Second,
		Transport: &certDiagnosticsTransport{base: http.DefaultTransport, certsURL: certsURL},
	}
	validator, _ := idtoken.NewValidator(context.Background(), option.WithHTTPClient(certClient))

	return &GoogleVerifier{
		allowedClientIDs: clientIDs,
		devMockAuth:      devMockAuth,
		validator:        validator,
		configErr:        configErr,
	}
}

// ValidateConfiguration fails fast at startup when Google token verification is
// impossible (bad config or no allowed client IDs in non-dev mode).
func (v *GoogleVerifier) ValidateConfiguration() error {
	if v.configErr != nil {
		return v.configErr
	}
	if len(v.allowedClientIDs) == 0 && !v.devMockAuth {
		return fmt.Errorf("%w: GOOGLE_CLIENT_IDS is not configured", ErrInvalidGoogleToken)
	}
	return nil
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

	if v.configErr != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidGoogleToken, v.configErr)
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
