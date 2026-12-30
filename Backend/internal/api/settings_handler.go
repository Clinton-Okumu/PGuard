package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"Backend/internal/middleware"
	"Backend/internal/store"
	"Backend/internal/utils"
)

type SettingsHandler struct {
	settingsStore store.SettingsStore
	logger        *log.Logger
}

func NewSettingsHandler(settingsStore store.SettingsStore, logger *log.Logger) *SettingsHandler {
	return &SettingsHandler{
		settingsStore: settingsStore,
		logger:        logger,
	}
}

type updateSettingsRequest struct {
	BlockAdultContent        *bool   `json:"block_adult_content"`
	BlockShorts              *bool   `json:"block_shorts"`
	BlockWhatsAppChannels    *bool   `json:"block_whatsapp_channels"`
	BlockInstagramReels      *bool   `json:"block_instagram_reels"`
	BlockTikTok              *bool   `json:"block_tiktok"`
	UninstallProtection      *bool   `json:"uninstall_protection"`
	BlockUnsupportedBrowsers *bool   `json:"block_unsupported_browsers"`
	BlockNewlyInstalledApps  *bool   `json:"block_newly_installed_apps"`
	BlockedScreenMessage     *string `json:"blocked_screen_message"`
	BlockedScreenCountdown   *int    `json:"blocked_screen_countdown"`
	RedirectURL              *string `json:"redirect_url"`
	AccountabilityMode       *string `json:"accountability_mode"`
}

func (h *SettingsHandler) HandleGetSettings(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	if user == nil || user.IsAnonymous() {
		_ = utils.WriteJSON(w, http.StatusUnauthorized, utils.Envelope{"error": "Unauthorized"})
		return
	}

	settings, err := h.settingsStore.GetByUserID(user.ID)
	if err != nil {
		h.logger.Printf("ERROR: get user settings: %v", err)
		_ = utils.WriteJSON(w, http.StatusInternalServerError, utils.Envelope{"error": "Failed to fetch settings"})
		return
	}

	_ = utils.WriteJSON(w, http.StatusOK, utils.Envelope{"settings": settings})
}

type settingsValidationError struct {
	message string
}

func (e settingsValidationError) Error() string { return e.message }

func (h *SettingsHandler) HandleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	user := middleware.GetUser(r)
	if user == nil || user.IsAnonymous() {
		_ = utils.WriteJSON(w, http.StatusUnauthorized, utils.Envelope{"error": "Unauthorized"})
		return
	}

	var req updateSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.logger.Printf("ERROR: decode update settings body: %v", err)
		_ = utils.WriteJSON(w, http.StatusBadRequest, utils.Envelope{"error": "Invalid request body"})
		return
	}

	updated, err := h.settingsStore.UpdateAtomic(user.ID, func(current *store.UserSettings) error {
		if req.BlockAdultContent != nil {
			current.BlockAdultContent = *req.BlockAdultContent
		}
		if req.BlockShorts != nil {
			current.BlockShorts = *req.BlockShorts
		}
		if req.BlockWhatsAppChannels != nil {
			current.BlockWhatsAppChannels = *req.BlockWhatsAppChannels
		}
		if req.BlockInstagramReels != nil {
			current.BlockInstagramReels = *req.BlockInstagramReels
		}
		if req.BlockTikTok != nil {
			current.BlockTikTok = *req.BlockTikTok
		}
		if req.UninstallProtection != nil {
			current.UninstallProtection = *req.UninstallProtection
		}
		if req.BlockUnsupportedBrowsers != nil {
			current.BlockUnsupportedBrowsers = *req.BlockUnsupportedBrowsers
		}
		if req.BlockNewlyInstalledApps != nil {
			current.BlockNewlyInstalledApps = *req.BlockNewlyInstalledApps
		}
		if req.BlockedScreenMessage != nil {
			msg := strings.TrimSpace(*req.BlockedScreenMessage)
			if msg == "" {
				return settingsValidationError{message: "Blocked screen message cannot be empty"}
			}
			if utf8.RuneCountInString(msg) > 300 {
				return settingsValidationError{message: "Blocked screen message must be 300 characters or fewer"}
			}
			current.BlockedScreenMessage = msg
		}
		if req.BlockedScreenCountdown != nil {
			if *req.BlockedScreenCountdown < 0 || *req.BlockedScreenCountdown > 300 {
				return settingsValidationError{message: "Countdown must be between 0 and 300 seconds"}
			}
			current.BlockedScreenCountdown = *req.BlockedScreenCountdown
		}
		if req.RedirectURL != nil {
			rawURL := strings.TrimSpace(*req.RedirectURL)
			if rawURL != "" {
				if strings.ContainsAny(rawURL, " \t\r\n") {
					return settingsValidationError{message: "Redirect URL contains invalid whitespace"}
				}
				toValidate := rawURL
				if !strings.Contains(toValidate, "://") {
					if strings.Contains(toValidate, ":") {
						return settingsValidationError{message: "Redirect URL must use http or https"}
					}
					toValidate = "https://" + toValidate
				}
				parsed, parseErr := url.Parse(toValidate)
				if parseErr != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
					return settingsValidationError{message: "Redirect URL must be a valid http or https URL"}
				}
			}
			current.RedirectURL = rawURL
		}
		if req.AccountabilityMode != nil {
			mode := strings.ToLower(strings.TrimSpace(*req.AccountabilityMode))
			switch mode {
			case "none", "friend", "self", "time_delay":
				current.AccountabilityMode = mode
			default:
				return settingsValidationError{message: "accountability_mode must be 'none', 'friend', 'self', or 'time_delay'"}
			}
		}
		return nil
	})
	if err != nil {
		var validationErr settingsValidationError
		if errors.As(err, &validationErr) {
			_ = utils.WriteJSON(w, http.StatusBadRequest, utils.Envelope{"error": validationErr.message})
			return
		}
		h.logger.Printf("ERROR: save settings: %v", err)
		_ = utils.WriteJSON(w, http.StatusInternalServerError, utils.Envelope{"error": "Failed to update settings"})
		return
	}

	_ = utils.WriteJSON(w, http.StatusOK, utils.Envelope{
		"message":  "Settings updated successfully",
		"settings": updated,
	})
}
