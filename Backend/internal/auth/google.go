package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"google.golang.org/api/idtoken"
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

	return &GoogleVerifier{
		allowedClientIDs: clientIDs,
		devMockAuth:      devMockAuth,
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
		payload, err = idtoken.Validate(ctx, rawToken, "")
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

		payload, err = idtoken.Validate(ctx, rawToken, matchedClientID)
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
